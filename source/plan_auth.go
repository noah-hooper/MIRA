package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"
)

const issuer = "https://auth.openai.com"
const resource = "https://api.openai.com/v1"
const planScope = "chatgpt.tokens.use.direct"
const service = "ProofLens ChatGPT"

type grant struct {
	Access       string `json:"access_token"`
	Refresh      string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	scopePresent bool
	ExpiresIn    int `json:"expires_in"`
}
type account struct {
	Tokens                 grant
	Expires                time.Time
	Client, Subject, Email string
}

func (a account) canUsePlan() bool {
	return a.Client != "" && a.Subject != "" && a.Tokens.Access != "" && slices.Contains(strings.Fields(a.Tokens.Scope), planScope)
}

type planClient struct {
	mu                     sync.Mutex
	dir                    string
	lock                   *flock.Flock
	initialized, transient bool
	vault                  cipher.AEAD
	account                account
	host                   string
	http                   *http.Client
	openAuth               func(string) error
	keys                   oidc.KeySet
	models                 []planModel
	meters                 usage
	limit                  bool
}

func newPlanClient(dir string) *planClient {
	c := &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	p := &planClient{dir: dir, openAuth: openBrowser, http: c, lock: flock.New(filepath.Join(dir, "session.lock"))}
	p.keys = oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), c), issuer+"/.well-known/jwks.json")
	return p
}
func (p *planClient) close() {
	if p.lock != nil {
		_ = p.lock.Unlock()
	}
}
func atomicPrivate(name string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".private-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	return err
}
func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
func randomURL() string { return base64.RawURLEncoding.EncodeToString(randomBytes(32)) }
func (p *planClient) initLocked() error {
	if p.initialized {
		return nil
	}
	ok, err := p.lock.TryLock()
	if err != nil || !ok {
		return errors.New("Close the other MIRA window to use this ChatGPT connection.")
	}
	hostFile := filepath.Join(p.dir, "host")
	raw, err := os.ReadFile(hostFile)
	if errors.Is(err, os.ErrNotExist) {
		b := randomBytes(16)
		b[6] = (b[6] & 15) | 64
		b[8] = (b[8] & 63) | 128
		raw = []byte(fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]))
		err = atomicPrivate(hostFile, raw)
	}
	if err != nil {
		return errors.New("Could not prepare the private ChatGPT profile.")
	}
	p.host = string(raw)
	// Store only a small wrapping key in the OS vault. Token sets can exceed Windows credential size limits.
	secret, e := keyring.Get(service, p.host)
	encrypted, readErr := os.ReadFile(filepath.Join(p.dir, "session.bin"))
	if e != nil && len(encrypted) == 0 {
		secret = base64.RawStdEncoding.EncodeToString(randomBytes(32))
		e = keyring.Set(service, p.host, secret)
	}
	if e != nil && len(encrypted) > 0 {
		return errors.New("Unlock your computer’s credential store to use the saved ChatGPT connection.")
	}
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return errors.New("Could not read the saved ChatGPT connection.")
	}
	if e == nil {
		key, e := base64.RawStdEncoding.DecodeString(secret)
		if e != nil || len(key) != 32 {
			return errors.New("The saved credential could not be opened.")
		}
		block, _ := aes.NewCipher(key)
		p.vault, _ = cipher.NewGCM(block)
	} else {
		p.transient = true
	}
	if len(encrypted) > 0 {
		if len(encrypted) < p.vault.NonceSize() {
			return errors.New("Invalid saved connection.")
		}
		n := p.vault.NonceSize()
		plain, e := p.vault.Open(nil, encrypted[:n], encrypted[n:], []byte(p.host))
		if e != nil || json.Unmarshal(plain, &p.account) != nil {
			return errors.New("The saved connection could not be verified.")
		}
	}
	p.initialized = true
	return nil
}
func (p *planClient) saveLocked(ac account) error {
	if p.vault != nil {
		raw, err := json.Marshal(ac)
		if err != nil {
			return err
		}
		nonce := randomBytes(p.vault.NonceSize())
		data := p.vault.Seal(nonce, nonce, raw, []byte(p.host))
		if err = atomicPrivate(filepath.Join(p.dir, "session.bin"), data); err != nil {
			return errors.New("Could not save the protected ChatGPT connection.")
		}
	}
	p.account = ac
	return nil
}
func (p *planClient) exchange(ctx context.Context, v url.Values) (grant, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/api/accounts/oauth/token", strings.NewReader(v.Encode()))
	if err != nil {
		return grant{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, err := p.http.Do(req)
	if err != nil {
		return grant{}, errors.New("Could not reach ChatGPT for sign-in.")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return grant{}, errors.New("ChatGPT could not renew this connection. Continue with ChatGPT to sign in again.")
	}
	var g grant
	var raw json.RawMessage
	if json.NewDecoder(io.LimitReader(r.Body, 1<<18)).Decode(&raw) != nil {
		return grant{}, errors.New("Could not read the ChatGPT connection.")
	}
	var scopes struct{ Scope *string }
	if json.Unmarshal(raw, &scopes) != nil {
		return grant{}, errors.New("Could not verify the granted permissions.")
	}
	g.scopePresent = scopes.Scope != nil
	if json.Unmarshal(raw, &g) != nil || !strings.EqualFold(g.TokenType, "Bearer") || g.Access == "" || g.ExpiresIn <= 0 {
		return grant{}, errors.New("ChatGPT returned an incomplete connection. Sign in again.")
	}
	return g, nil
}
func (p *planClient) verify(ctx context.Context, client, token, nonce, sub string) (string, string, error) {
	v := oidc.NewVerifier(issuer, p.keys, &oidc.Config{ClientID: client, SupportedSigningAlgs: []string{"RS256"}})
	id, err := v.Verify(ctx, token)
	if err != nil || id.Subject == "" || (nonce != "" && subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1) || (sub != "" && sub != id.Subject) {
		return "", "", errors.New("Could not verify the identity returned by ChatGPT.")
	}
	var claims struct {
		Email string
		Party string `json:"azp"`
	}
	if id.Claims(&claims) != nil || ((len(id.Audience) > 1 || claims.Party != "") && claims.Party != client) {
		return "", "", errors.New("The identity was issued for another client.")
	}
	return id.Subject, claims.Email, nil
}

var issuedID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,180}$`)

func authURL(old account, host, redirect, state, nonce, challenge string) string {
	q := url.Values{"ext_agent_host_id": {host}, "response_type": {"code"}, "redirect_uri": {redirect}, "scope": {"openid profile email offline_access resource.invoke " + planScope}, "resource": {resource}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"}, "code_challenge": {challenge}}
	if old.Client != "" {
		q.Set("client_id", old.Client)
		if !old.canUsePlan() {
			q.Set("prompt", "consent")
		}
	} else {
		q.Set("client_id", "dynamic_agent_client")
		q.Set("agent_name_hint", "MIRA")
	}
	return issuer + "/api/accounts/authorize?" + q.Encode()
}

type callback struct {
	Code, Client string
	Failed       bool
}

func oauthCallback(host, state, client string, out chan<- callback) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.Host != host || r.Method != "GET" || r.URL.Path != "/auth/callback" {
			http.NotFound(w, r)
			return
		}
		vals := r.URL.Query()
		if len(vals["state"]) != 1 || subtle.ConstantTimeCompare([]byte(vals.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Sign-in state did not match.", 400)
			return
		}
		id := vals.Get("client_id")
		if id == "" && client != "" {
			id = client
		}
		fail := vals.Get("error") != "" || (id == "dynamic_agent_client" || !issuedID.MatchString(id)) || (client != "" && id != client) || vals.Get("code") == "" || len(vals["code"]) != 1 || len(vals["client_id"]) > 1
		select {
		case out <- callback{vals.Get("code"), id, fail}:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "Return to MIRA to see your connection status. You can close this tab.")
	}
}
func (p *planClient) login(ctx context.Context, fresh bool) error {
	p.mu.Lock()
	err := p.initLocked()
	old, host := p.account, p.host
	if fresh {
		old = account{}
	}
	p.mu.Unlock()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("Could not open the local sign-in callback.")
	}
	defer ln.Close()
	redirect := "http://" + ln.Addr().String() + "/auth/callback"
	verifier, nonce, state := randomURL(), randomURL(), randomURL()
	challenge := sha256.Sum256([]byte(verifier))
	cb := make(chan callback, 1)
	srv := &http.Server{Handler: oauthCallback(ln.Addr().String(), state, old.Client, cb), ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 16384}
	go srv.Serve(ln)
	defer srv.Close()
	if err = p.openAuth(authURL(old, host, redirect, state, nonce, base64.RawURLEncoding.EncodeToString(challenge[:]))); err != nil {
		return errors.New("Could not open the system browser for ChatGPT sign-in.")
	}
	select {
	case <-ctx.Done():
		return errors.New("Sign-in was cancelled or timed out.")
	case result := <-cb:
		if result.Failed {
			return errors.New("ChatGPT sign-in was cancelled or could not be verified.")
		}
		g, err := p.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "client_id": {result.Client}, "code": {result.Code}, "code_verifier": {verifier}, "redirect_uri": {redirect}, "resource": {resource}})
		if err != nil {
			return err
		}
		sub, email, err := p.verify(ctx, result.Client, g.IDToken, nonce, old.Subject)
		if err != nil {
			return err
		}
		ac := account{Tokens: g, Client: result.Client, Subject: sub, Email: email, Expires: time.Now().Add(time.Duration(g.ExpiresIn) * time.Second)}
		p.mu.Lock()
		defer p.mu.Unlock()
		if err = p.saveLocked(ac); err != nil {
			return err
		}
		p.models = nil
		p.limit = false
		p.meters = usage{}
		return nil
	}
}
func (p *planClient) accessLocked(ctx context.Context) (string, error) {
	if err := p.initLocked(); err != nil {
		return "", err
	}
	ac := p.account
	if !ac.canUsePlan() {
		return "", errors.New("Continue with ChatGPT and allow MIRA to use your plan.")
	}
	if time.Until(ac.Expires) > time.Minute {
		return ac.Tokens.Access, nil
	}
	if ac.Tokens.Refresh == "" {
		return "", errors.New("Sign in again to renew your ChatGPT connection.")
	}
	g, err := p.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {ac.Tokens.Refresh}, "client_id": {ac.Client}, "resource": {resource}})
	if err != nil {
		return "", err
	}
	if g.IDToken != "" {
		if _, _, err = p.verify(ctx, ac.Client, g.IDToken, "", ac.Subject); err != nil {
			return "", err
		}
	} else {
		g.IDToken = ac.Tokens.IDToken
	}
	if g.Refresh == "" {
		g.Refresh = ac.Tokens.Refresh
	}
	if !g.scopePresent {
		g.Scope = ac.Tokens.Scope
	}
	ac.Tokens = g
	ac.Expires = time.Now().Add(time.Duration(g.ExpiresIn) * time.Second)
	if err = p.saveLocked(ac); err != nil {
		return "", err
	}
	if !ac.canUsePlan() {
		return "", errors.New("ChatGPT plan permission is no longer enabled.")
	}
	return g.Access, nil
}
func (p *planClient) logout(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.initLocked(); err != nil {
		return err
	}
	ac := p.account
	var revoked = true
	if ac.Tokens.Refresh != "" {
		vals := url.Values{"token": {ac.Tokens.Refresh}, "token_type_hint": {"refresh_token"}, "client_id": {ac.Client}}
		req, _ := http.NewRequestWithContext(ctx, "POST", issuer+"/api/accounts/oauth/revoke", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r, err := p.http.Do(req)
		revoked = err == nil && r.StatusCode == 200
		if r != nil {
			r.Body.Close()
		}
	}
	if err := p.saveLocked(account{Client: ac.Client, Subject: ac.Subject, Email: ac.Email}); err != nil {
		return err
	}
	p.models = nil
	p.meters = usage{}
	p.limit = false
	if !revoked {
		return errors.New("Signed out on this computer. Use ChatGPT Settings → Usage to revoke the remote connection.")
	}
	return nil
}
