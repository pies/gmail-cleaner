// Package auth does the OAuth login for an installed (desktop) app:
// it shows the login URL and catches the redirect on a loopback port.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/gmail/v1"
)

// Scope gmail.modify allows reading labels/headers and moving messages to
// the Trash. It does not allow permanent deletion.
var scopes = []string{gmail.GmailModifyScope}

var ErrNoCredentials = errors.New("no OAuth client file")

// Client returns an HTTP client authorised for Gmail. It uses the saved
// token while it works and runs the browser login otherwise. showURL gets
// the login URL, which can be opened in any browser on this computer.
// Cancelling ctx stops the login but not the returned client.
func Client(ctx context.Context, dir string, showURL func(string)) (*http.Client, error) {
	cfg, err := config(dir, scopes...)
	if err != nil {
		return nil, err
	}

	tokPath := filepath.Join(dir, "token.json")
	// The client outlives ctx, and token refreshes use this context.
	longCtx := context.WithoutCancel(ctx)
	source := func(tok *oauth2.Token) oauth2.TokenSource {
		src := &savingSource{src: cfg.TokenSource(longCtx, tok), path: tokPath, last: tok.AccessToken}
		return oauth2.ReuseTokenSource(tok, src)
	}
	if tok, err := loadToken(tokPath); err == nil {
		ts := source(tok)
		_, err := ts.Token()
		if err == nil {
			return oauth2.NewClient(longCtx, ts), nil
		}
		if !IsExpired(err) {
			return nil, err // for example no network
		}
	}
	tok, err := login(ctx, cfg, showURL)
	if err != nil {
		return nil, err
	}
	if err := saveToken(tokPath, tok); err != nil {
		return nil, err
	}
	return oauth2.NewClient(longCtx, source(tok)), nil
}

func config(dir string, scopes ...string) (*oauth2.Config, error) {
	credPath := filepath.Join(dir, "credentials.json")
	raw, err := os.ReadFile(credPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: put the Desktop OAuth client JSON at %s", ErrNoCredentials, credPath)
	} else if err != nil {
		return nil, err
	}
	cfg, err := google.ConfigFromJSON(raw, scopes...)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", credPath, err)
	}
	return cfg, nil
}

// IMAPToken runs a separate login for full mailbox access, the only scope
// Google accepts for IMAP. The access token lasts an hour and is never
// saved; a refresh token is neither requested nor kept.
func IMAPToken(ctx context.Context, dir, email string, showURL func(string)) (string, error) {
	cfg, err := config(dir, gmail.MailGoogleComScope)
	if err != nil {
		return "", err
	}
	tok, err := login(ctx, cfg, showURL, oauth2.AccessTypeOnline, oauth2.SetAuthURLParam("login_hint", email))
	if err != nil {
		return "", err
	}
	if s, ok := tok.Extra("scope").(string); ok && !slices.Contains(strings.Fields(s), gmail.MailGoogleComScope) {
		return "", errors.New("full mailbox access was not granted, so the fast download can't run")
	}
	return tok.AccessToken, nil
}

// IsExpired reports whether Google rejected the saved login, so the user
// has to log in again.
func IsExpired(err error) bool {
	var re *oauth2.RetrieveError
	return errors.As(err, &re) && re.ErrorCode == "invalid_grant"
}

// Logout removes the saved token.
func Logout(dir string) error {
	err := os.Remove(filepath.Join(dir, "token.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func login(ctx context.Context, cfg *oauth2.Config, showURL func(string), opts ...oauth2.AuthCodeOption) (*oauth2.Token, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	cfg.RedirectURL = fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)

	state := randString()
	verifier := oauth2.GenerateVerifier()
	authURL := cfg.AuthCodeURL(state, append([]oauth2.AuthCodeOption{oauth2.AccessTypeOffline, oauth2.ApprovalForce, oauth2.S256ChallengeOption(verifier)}, opts...)...)

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("state") != state:
			http.Error(w, "bad state", http.StatusBadRequest)
			return
		case q.Get("error") != "":
			fmt.Fprintln(w, "Login cancelled. You can close this tab.")
			done <- result{err: fmt.Errorf("login: %s", q.Get("error"))}
		default:
			fmt.Fprintln(w, "Logged in. You can close this tab and go back to Gmail Cleaner.")
			done <- result{code: q.Get("code")}
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()

	showURL(authURL)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-done:
		if res.err != nil {
			return nil, res.err
		}
		return cfg.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
	}
}

func randString() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func loadToken(path string) (*oauth2.Token, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t oauth2.Token
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	if t.RefreshToken == "" {
		return nil, errors.New("token has no refresh token")
	}
	return &t, nil
}

func saveToken(path string, t *oauth2.Token) error {
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// savingSource writes refreshed tokens back to disk.
type savingSource struct {
	src  oauth2.TokenSource
	path string
	last string
}

func (s *savingSource) Token() (*oauth2.Token, error) {
	t, err := s.src.Token()
	if err != nil {
		return nil, err
	}
	if t.AccessToken != s.last {
		s.last = t.AccessToken
		_ = saveToken(s.path, t)
	}
	return t, nil
}
