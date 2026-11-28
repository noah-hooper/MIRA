package main

import (
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"time"
)

const referenceReady = "mira-reference-ready\n"

// The reference window has static content and carries no editor session credential.
func referenceAddress(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.Path != "/reference.html" || u.Hostname() != "127.0.0.1" {
		return false
	}
	_, port, err := net.SplitHostPort(u.Host)
	return err == nil && port != "" && (u.RawQuery == "theme=light" || u.RawQuery == "theme=dark")
}

func launchReference(address string) (any, error) {
	if !referenceAddress(address) {
		return nil, errors.New("Invalid local reference address.")
	}
	if runtime.GOOS != "windows" {
		return map[string]any{"browser": true}, nil
	}
	path, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// This child owns a visible GUI. Background tools use different startup flags.
	if err := startReferenceWindow(exec.Command(path, "-reference", address), 8*time.Second); err != nil {
		return nil, err
	}
	return map[string]any{"opened": true}, nil
}

// A successful process start alone doesn't guarantee a visible WebView2 window.
func startReferenceWindow(cmd *exec.Cmd, timeout time.Duration) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	visible := make(chan bool, 1)
	go func() {
		var signal [len(referenceReady)]byte
		_, err := io.ReadFull(stdout, signal[:])
		visible <- err == nil && string(signal[:]) == referenceReady
		_ = cmd.Wait()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ok := <-visible:
		if ok {
			return nil
		}
	case <-timer.C:
	}
	_ = cmd.Process.Kill()
	return errors.New("The separate Lean reference window could not open.")
}
