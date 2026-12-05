package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// An expired saved login must lead to a new login, and the resulting client
// must keep refreshing after the login context is cancelled.
func TestExpiredLoginAndRefreshAfterCancel(t *testing.T) {
	refreshes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api":
			fmt.Fprint(w, r.Header.Get("Authorization"))
		case r.FormValue("refresh_token") == "old":
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
		case r.FormValue("grant_type") == "authorization_code":
			// Expires at once, so the first API call has to refresh.
			fmt.Fprint(w, `{"access_token":"a1","refresh_token":"new","token_type":"Bearer","expires_in":1}`)
		default:
			refreshes++
			fmt.Fprint(w, `{"access_token":"a2","token_type":"Bearer","expires_in":3600}`)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("credentials.json", fmt.Sprintf(`{"installed":{"client_id":"c","client_secret":"s","auth_uri":"%s/auth","token_uri":"%s/token","redirect_uris":["http://localhost"]}}`, srv.URL, srv.URL))
	write("token.json", `{"access_token":"x","refresh_token":"old","expiry":"2020-01-01T00:00:00Z"}`)

	ctx, cancel := context.WithCancel(context.Background())
	shown := false
	hc, err := Client(ctx, dir, func(link string) {
		shown = true
		u, _ := url.Parse(link)
		q := u.Query()
		go func() {
			if resp, err := http.Get(q.Get("redirect_uri") + "?code=ok&state=" + url.QueryEscape(q.Get("state"))); err == nil {
				resp.Body.Close()
			}
		}()
	})
	if err != nil || !shown {
		t.Fatalf("login shown = %v, err = %v", shown, err)
	}
	cancel()
	resp, err := hc.Get(srv.URL + "/api")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1", refreshes)
	}
}
