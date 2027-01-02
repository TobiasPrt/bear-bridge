package cloudflare_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
)

func start(t *testing.T, api *cftest.API) (*cloudflare.SignIn, string) {
	t.Helper()
	s := &cloudflare.SignIn{Dash: api.URL, HTTP: http.DefaultClient}
	page, err := s.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, page
}

func get(t *testing.T, c *http.Client, u string) (int, string, http.Header) {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body), res.Header
}

func TestSignIn(t *testing.T) {
	api := cftest.New(t)
	s, page := start(t, api)
	if !strings.HasPrefix(page, "http://localhost:") {
		t.Errorf("page: %s", page)
	}
	if _, body, _ := get(t, http.DefaultClient, page); !strings.Contains(body, "You are signed in") {
		t.Errorf("the browser shows %s", body)
	}
	token, err := s.Wait(t.Context())
	if err != nil || api.Valid() != 1 {
		t.Fatalf("token: %v", err)
	}
	c := &cloudflare.Client{API: api.URL, Token: token, HTTP: http.DefaultClient}
	if accounts, err := c.Accounts(t.Context()); err != nil || len(accounts) != 1 {
		t.Errorf("accounts: %v %v", accounts, err)
	}
	if err := s.Revoke(t.Context(), token); err != nil || api.Valid() != 0 {
		t.Errorf("revoke: %v", err)
	}
	if _, err := c.Accounts(t.Context()); !cloudflare.Forbidden(err) {
		t.Errorf("the token still works: %v", err)
	}
}

// What the browser is sent to, piece by piece.
func TestSignInRequest(t *testing.T) {
	s := &cloudflare.SignIn{Dash: cloudflare.DefaultDash, HTTP: http.DefaultClient}
	page, err := s.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	stay := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	_, _, h := get(t, stay, page)
	u, err := url.Parse(h.Get("Location"))
	if err != nil || u.Scheme+"://"+u.Host+u.Path != "https://dash.cloudflare.com/oauth2/auth" {
		t.Fatalf("%s %v", u, err)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"response_type": "code", "client_id": "043e2f9826b6f91004dd77156a04a15e", "redirect_uri": page + "callback", "code_challenge_method": "S256",
		"scope": "workers-scripts.admin workers-routes.write argotunnel.write connectivity-directory.admin access-acct.write access.write access-service-token.write zone.read zone-transform-rules.write dns.write account-settings.read memberships.read user-details.read",
	} {
		if q.Get(k) != want {
			t.Errorf("%s: %q, want %q", k, q.Get(k), want)
		}
	}
	if len(q.Get("state")) < 32 || len(q.Get("code_challenge")) != 43 || len(q) != 7 {
		t.Errorf("query: %v", q)
	}
	if cloudflare.SignInPort != 8976 {
		t.Error("Cloudflare knows only http://localhost:8976/callback")
	}
}

func TestSignInRefuses(t *testing.T) {
	api := cftest.New(t)
	s, page := start(t, api)
	// Somebody else's answer does not end the waiting.
	if status, _, _ := get(t, http.DefaultClient, page+"callback?code=made-up&state=wrong"); status != 400 {
		t.Errorf("a wrong state: %d", status)
	}
	req, _ := http.NewRequest(http.MethodGet, page, nil)
	req.Host = "attacker.example.com"
	if res, err := http.DefaultTransport.RoundTrip(req); err != nil || res.StatusCode != 404 {
		t.Errorf("another name for this port: %v %v", res, err)
	}
	api.Edit(func() { api.Deny = true })
	if _, body, _ := get(t, http.DefaultClient, page); !strings.Contains(body, "Not connected") {
		t.Errorf("the browser shows %s", body)
	}
	if _, err := s.Wait(t.Context()); !errors.Is(err, cloudflare.ErrDenied) {
		t.Errorf("got %v", err)
	}

	// The text of an error comes from the address line.
	s, page = start(t, api)
	stay := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	_, _, h := get(t, stay, page)
	u, _ := url.Parse(h.Get("Location"))
	get(t, http.DefaultClient, page+"callback?"+url.Values{"state": {u.Query().Get("state")}, "error": {"invalid_scope <b>\x1b[31m"}}.Encode())
	if _, err := s.Wait(t.Context()); err == nil || !strings.Contains(err.Error(), "(invalid_scopebm)") {
		t.Errorf("got %v", err)
	}

	s, _ = start(t, api)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Wait(ctx); err == nil {
		t.Error("it waits although it was stopped")
	}
}

func TestSignInPortTaken(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := &cloudflare.SignIn{Dash: cloudflare.DefaultDash, HTTP: http.DefaultClient, Port: l.Addr().(*net.TCPAddr).Port}
	if _, err := s.Start(); !errors.Is(err, cloudflare.ErrSignInPort) {
		t.Errorf("got %v", err)
	}
}
