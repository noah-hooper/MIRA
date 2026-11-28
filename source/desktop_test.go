package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(body string, status int) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func testPlan(t *testing.T) *planClient {
	t.Helper()
	p := newPlanClient(t.TempDir())
	p.host = "urn:uuid:3b1fc87f-66d2-498a-9146-f0cb330b684a"
	p.initialized = true
	b, _ := aes.NewCipher(randomBytes(32))
	p.vault, _ = cipher.NewGCM(b)
	return p
}
func testID(t *testing.T, key *rsa.PrivateKey, client, nonce string) string {
	t.Helper()
	enc := base64.RawURLEncoding.EncodeToString
	header := enc([]byte(`{"alg":"RS256","typ":"JWT"}`))
	body, _ := json.Marshal(map[string]any{"iss": issuer, "aud": client, "nonce": nonce, "sub": "sample-subject", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "email": "scientist@example.invalid"})
	unsigned := header + "." + enc(body)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + enc(sig)
}
func TestPlanConsentDiscoveryAndTutor(t *testing.T) {
	// A local test identity signs tokens. No real sign-in or provider traffic.
	ctx := context.Background()
	p := testPlan(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p.keys = &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	var nonce, challenge, redirect string
	p.openAuth = func(address string) error {
		u, e := url.Parse(address)
		if e != nil {
			return e
		}
		v := u.Query()
		if u.Host != "auth.openai.com" || v.Get("client_id") != "dynamic_agent_client" || v.Get("code_challenge_method") != "S256" || v.Get("agent_name_hint") != "MIRA" {
			t.Fatal("unexpected registration")
		}
		nonce, challenge, redirect = v.Get("nonce"), v.Get("code_challenge"), v.Get("redirect_uri")
		cb, e := url.Parse(redirect)
		if e != nil {
			return e
		}
		if cb.Hostname() != "127.0.0.1" || cb.Path != "/auth/callback" {
			t.Fatal("unexpected callback")
		}
		cb.RawQuery = url.Values{"state": {v.Get("state")}, "code": {"test-auth-code"}, "client_id": {"oaiapp_demo"}}.Encode()
		r, e := http.Get(cb.String())
		if e != nil {
			return e
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatal(r.StatusCode)
		}
		return nil
	}
	sent := 0
	p.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/accounts/oauth/token":
			r.ParseForm()
			digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("client_id") != "oaiapp_demo" || r.Form.Get("redirect_uri") != redirect || r.Form.Get("resource") != resource || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge {
				t.Fatal("code exchange mismatch")
			}
			g := grant{Access: "example-access", Refresh: "example-refresh", Scope: planScope + " resource.invoke", IDToken: testID(t, key, "oaiapp_demo", nonce), TokenType: "Bearer", ExpiresIn: 3600}
			b, _ := json.Marshal(g)
			return response(string(b), 200), nil
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer example-access" {
				t.Fatal("wrong credential")
			}
			return response(`{"models":[{"slug":"hidden","visibility":"hidden"},{"slug":"math-tutor","display_name":"General reasoning","visibility":"list","supported_reasoning_levels":[{"effort":"medium"},{"effort":"high"}],"default_reasoning_level":"medium","context_window":9000}]}`, 200), nil
		case "/v1/responses":
			sent++
			var payload map[string]any
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["model"] != "math-tutor" || payload["reasoning"].(map[string]any)["effort"] != "high" || payload["store"] != false || payload["stream"] != true || payload["tools"] != nil {
				t.Fatal("wrong tutor request")
			}
			return response("data: "+`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":120,"output_tokens":30},"output":[{"type":"message","content":[{"type":"output_text","text":"The result follows from the hypothesis."}]}]}}`+"\n\n", 200), nil
		case "/api/accounts/oauth/revoke":
			return response("", 200), nil
		default:
			t.Fatal("unrecognized route")
			return nil, nil
		}
	})
	if err = p.login(ctx, false); err != nil {
		t.Fatal(err)
	}
	status, err := p.status(ctx, true)
	if err != nil || !status.Sharing || len(status.Models) != 1 || status.Models[0].Default != "medium" {
		t.Fatal(status, err)
	}
	at, err := os.ReadFile(filepath.Join(p.dir, "session.bin"))
	if err != nil || bytes.Contains(at, []byte("example-access")) || bytes.Contains(at, []byte("example-refresh")) {
		t.Fatal("unprotected credential record")
	}
	q := askRequest{Model: "math-tutor", Effort: "high", Question: "Why does this follow?", Context: excerpt{Selection: "exact h"}}
	if _, err = p.answer(ctx, q); err != nil || p.meters.Input != 120 || p.meters.Output != 30 || p.meters.Replies != 1 {
		t.Fatal(err)
	}
	q.Effort = "unlisted"
	if _, err = p.answer(ctx, q); err == nil {
		t.Fatal("unlisted effort accepted")
	}
	q.Model = "hidden"
	q.Effort = ""
	if _, err = p.answer(ctx, q); err == nil {
		t.Fatal("hidden model accepted")
	}
	if sent != 1 {
		t.Fatal(sent)
	}
	if _, _, err = p.verify(ctx, "oaiapp_demo", p.account.Tokens.IDToken, "different", ""); err == nil {
		t.Fatal("nonce mismatch accepted")
	}
	if err = p.logout(ctx); err != nil || p.account.canUsePlan() || p.account.Tokens.Refresh != "" {
		t.Fatal("sign out", err)
	}
}
func TestNoGrantNoFallbackAndTerminalStatus(t *testing.T) {
	p := testPlan(t)
	t.Setenv("OPENAI_API_KEY", "example-ignored")
	p.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) { t.Fatal("unexpected provider request"); return nil, nil })
	p.account = account{Client: "oaiapp_demo", Subject: "user", Tokens: grant{Access: "identity-only", Scope: "openid email"}}
	if _, err := p.answer(context.Background(), askRequest{Question: "Explain"}); err == nil {
		t.Fatal("identity-only grant")
	}
	partial := "data: " + `{"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	if _, _, _, err := readAnswer(strings.NewReader(partial)); err == nil {
		t.Fatal("incomplete stream accepted")
	}
	failed := partial + "data: " + `{"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}}` + "\n\n"
	if _, _, code, err := readAnswer(strings.NewReader(failed)); err == nil || code != "subscription_sharing_usage_limit_exceeded" {
		t.Fatal(code, err)
	}
}
func TestSafeDocumentAndNativeChecks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Example.lean")
	original := "example (p : Prop) (h : p) : p := by\n  exact h\n"
	os.WriteFile(path, []byte(original), 0600)
	d, err := loadDocument(path, false)
	if err != nil || d.lean != nil {
		t.Fatal("opening a file must only read text", err)
	}
	a := &app{doc: d, draftDir: dir}
	defer func() { a.preview.close() }()
	result, err := a.checkDraft(context.Background(), d.id, original, false)
	if err != nil || result.Status != "trust" || a.preview != nil {
		t.Fatal(result, err)
	}
	if _, e := leanTool("lean"); e != nil {
		t.Skip("requires Lean")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i, v := range []struct{ Source, Status string }{{original, "accepted"}, {strings.Replace(original, "exact h", "exact True.intro", 1), "errors"}, {strings.Replace(original, "exact h", "sorry", 1), "incomplete"}} {
		result, err = a.checkDraft(ctx, d.id, v.Source, i == 0)
		if err != nil || result.Status != v.Status || result.Preview == "" {
			t.Fatal(result, err)
		}
	}
	unchanged, _ := os.ReadFile(path)
	if string(unchanged) != original {
		t.Fatal("modified source file")
	}
}
func TestLoopbackAndOllama(t *testing.T) {
	d := newDocument("test.lean", "exact h", "exact h", false)
	a := &app{doc: d, draftDir: t.TempDir(), local: newLocalModels()}
	host := "127.0.0.1:43434"
	handler := a.handler(host, "session")
	for _, v := range []struct {
		origin, token string
		want          int
	}{{"http://" + host, "session", 200}, {"http://" + host, "", 403}, {"https://example.invalid", "session", 403}} {
		req := httptest.NewRequest("POST", "http://"+host+"/api/document", nil)
		req.Header.Set("Origin", v.origin)
		req.Header.Set("X-MIRA-Session", v.token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != v.want {
			t.Fatal(w.Code)
		}
	}
	calls := 0
	a.local.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "127.0.0.1:11434" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected local transport")
		}
		switch r.URL.Path {
		case "/api/tags":
			return response(`{"models":[{"name":"tutor","size":800},{"name":"remote-alias","size":300,"remote_host":"external"},{"name":"cloud:cloud","size":180}]}`, 200), nil
		case "/api/show":
			return response(`{"capabilities":["completion"],"model_info":{"general.architecture":"llama"},"thinking":{"values":["medium","high"],"default":"medium"}}`, 200), nil
		case "/api/ps":
			return response(`{"models":[{"name":"tutor","context_length":2048}]}`, 200), nil
		case "/api/chat":
			calls++
			var v map[string]any
			json.NewDecoder(r.Body).Decode(&v)
			if v["think"] != "high" {
				t.Fatal(v)
			}
			return response(`{"done":true,"message":{"content":"A local answer."},"prompt_eval_count":31,"eval_count":6}`, 200), nil
		}
		t.Fatal("unexpected local route")
		return nil, nil
	})
	v, err := a.localRequest(httptest.NewRequest("POST", "/api/local/models", nil))
	if err != nil || len(v.(connection).Models) != 1 {
		t.Fatal(v, err)
	}
	for i, m := range []string{"tutor", "remote-alias"} {
		raw, _ := json.Marshal(askRequest{Doc: d.id, Question: "Explain", Model: m, Effort: "high"})
		_, e := a.localRequest(httptest.NewRequest("POST", "/api/local/ask", bytes.NewReader(raw)))
		if (i == 0) != (e == nil) {
			t.Fatal(e)
		}
	}
	if calls != 1 || a.local.meters.Input != 31 {
		t.Fatal("local activity")
	}
}

func TestDraftAndPreferencesOnDisk(t *testing.T) {
	dir := t.TempDir()
	drafts := filepath.Join(dir, "drafts")
	if err := os.Mkdir(drafts, 0700); err != nil {
		t.Fatal(err)
	}
	d := newDocument(filepath.Join(dir, "Lemma.lean"), "exact h", "exact h", false)
	a := &app{doc: d, draftDir: drafts}
	post := func(action string, payload any) any {
		t.Helper()
		raw, _ := json.Marshal(payload)
		out, err := a.handle(httptest.NewRequest("POST", "/api/"+action, bytes.NewReader(raw)))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, state := range []struct {
		n int
		s string
	}{{2, "exact hypothesis"}, {1, "old revision"}} {
		post("draft/save", map[string]any{"doc": d.id, "seq": state.n, "draft": draft{Source: state.s}})
	}
	value := post("draft/load", map[string]string{"doc": d.id}).(draft)
	if value.Source != "exact hypothesis" {
		t.Fatal("late save replaced the current draft")
	}
	post("preference", modelChoice{Provider: "local", Model: "tutor", Effort: "high"})
	out, err := a.withChoice("local", connection{}, nil)
	if err != nil || out.(connection).Preference.Effort != "high" {
		t.Fatal("lost model preference")
	}
}
func TestRefreshScopeReduction(t *testing.T) {
	p := testPlan(t)
	p.account = account{Client: "oaiapp_demo", Subject: "subject", Tokens: grant{Access: "expired", Refresh: "rotation-A", Scope: planScope}, Expires: time.Now().Add(-time.Hour)}
	p.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		r.ParseForm()
		if r.URL.Path != "/api/accounts/oauth/token" || r.Form.Get("refresh_token") != "rotation-A" || r.Form.Get("scope") != "" {
			t.Fatal("unexpected refresh")
		}
		return response(`{"token_type":"Bearer","access_token":"new","refresh_token":"rotation-B","expires_in":3600,"scope":""}`, 200), nil
	})
	_, err := p.accessLocked(context.Background())
	if err == nil || p.account.canUsePlan() || p.account.Tokens.Refresh != "rotation-B" {
		t.Fatal("refresh did not respect updated permission", err)
	}
}
