package cloudflare

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultDash is where people sign in to Cloudflare.
	DefaultDash = "https://dash.cloudflare.com"
	// SignInPort is where the browser comes back to. Cloudflare knows only this
	// one for bear-bridge.
	SignInPort = 8976

	clientID = "043e2f9826b6f91004dd77156a04a15e" // bear-bridge at Cloudflare. Not a secret.
)

// Scopes is what the sign-in asks for. Cloudflare refuses all of it when it
// does not know one, so change this only together with the client there.
// "offline_access" is missing on purpose: nothing is kept after the setup.
// Workers need "admin": with "edit" nobody can create or delete one, or pick the
// name below workers.dev.
var Scopes = []string{
	"workers-scripts.admin", "workers-routes.write", "argotunnel.write", "connectivity-directory.admin",
	"access-acct.write", "access.write", "access-service-token.write",
	"zone.read", "zone-transform-rules.write", "dns.write",
	"account-settings.read", "memberships.read", "user-details.read",
}

var (
	// ErrDenied means that the owner clicked on Cancel at Cloudflare.
	ErrDenied = errors.New("Cloudflare says that the access was not allowed")
	// ErrSignInPort means that the browser could not come back.
	ErrSignInPort = fmt.Errorf("another program uses port %d, which the sign-in needs; close it and try again", SignInPort)
	// ErrSignInTime means that nobody signed in.
	ErrSignInTime = errors.New("nobody signed in for 15 minutes")
)

// SignIn is one sign-in with the browser (OAuth 2, authorization code with
// PKCE). The token it ends with stays in memory.
type SignIn struct {
	Dash string // DefaultDash
	HTTP *http.Client
	Port int // SignInPort

	state, verifier string
	servers         []*http.Server
	result          chan signedIn
	once            sync.Once
}

type signedIn struct {
	code string
	err  error
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// Start waits for the browser on this Mac. It returns the page to open there.
func (s *SignIn) Start() (page string, err error) {
	s.state, s.verifier, s.result = random(), random(), make(chan signedIn, 1)
	v4, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", s.Port))
	if err != nil {
		return "", ErrSignInPort
	}
	s.Port = v4.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{v4}
	// A browser may take localhost for the one or the other.
	if v6, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", s.Port)); err == nil {
		listeners = append(listeners, v6)
	} else if l, err := net.Listen("tcp6", "[::1]:0"); err == nil { // so there is IPv6, and somebody has the port
		l.Close()
		v4.Close()
		return "", ErrSignInPort
	}
	for _, l := range listeners {
		server := &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 10 * time.Second}
		s.servers = append(s.servers, server)
		go func() { _ = server.Serve(l) }()
	}
	return fmt.Sprintf("http://localhost:%d/", s.Port), nil
}

// Stop ends the waiting.
func (s *SignIn) Stop() {
	for _, server := range s.servers {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if server.Shutdown(ctx) != nil {
			server.Close()
		}
		cancel()
	}
}

func (s *SignIn) redirect() string { return fmt.Sprintf("http://localhost:%d/callback", s.Port) }

func (s *SignIn) authorize() string {
	challenge := sha256.Sum256([]byte(s.verifier))
	return s.Dash + "/oauth2/auth?" + url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {s.redirect()},
		"scope": {strings.Join(Scopes, " ")}, "state": {s.state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}.Encode()
}

func (s *SignIn) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	// Another name that leads to this port is not for us.
	if host := r.Host; host != fmt.Sprintf("localhost:%d", s.Port) && host != fmt.Sprintf("127.0.0.1:%d", s.Port) {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method != http.MethodGet:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case r.URL.Path == "/":
		http.Redirect(w, r, s.authorize(), http.StatusFound)
	case r.URL.Path == "/callback":
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(s.state)) != 1 {
			page(w, http.StatusBadRequest, "This sign-in is too old", "Go back to bear-bridge and start again.")
			return
		}
		got := signedIn{code: q.Get("code")}
		switch {
		case q.Get("error") == "access_denied":
			got.err = ErrDenied
		case q.Get("error") != "":
			// The text comes from the address line, so only its safe part is shown.
			got.err = fmt.Errorf("Cloudflare refused the sign-in (%s)", plain(q.Get("error")))
		case got.code == "":
			got.err = errors.New("Cloudflare sent no answer to the sign-in")
		}
		if got.err != nil {
			page(w, http.StatusOK, "Not connected", "Nothing was changed at Cloudflare. You can close this tab.")
		} else {
			page(w, http.StatusOK, "You are signed in", "Go back to bear-bridge. You can close this tab.")
		}
		s.once.Do(func() { s.result <- got })
	default:
		http.NotFound(w, r)
	}
}

func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r == '_' {
			return r
		}
		return -1
	}, s)
	return s[:min(len(s), 40)]
}

func page(w http.ResponseWriter, status int, title, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%[1]s</title>
<style>:root{color-scheme:light dark}body{font:17px/1.5 -apple-system,sans-serif;display:grid;place-content:center;min-height:90vh;margin:0 24px;text-align:center}h1{font-size:24px;margin:0 0 8px}p{margin:0;opacity:.7}</style>
<h1>%[1]s</h1><p>%[2]s</p></html>
`, html.EscapeString(title), html.EscapeString(text))
}

// Wait waits for the browser and returns the token.
func (s *SignIn) Wait(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, 15*time.Minute, ErrSignInTime)
	defer cancel()
	select {
	case got := <-s.result:
		if got.err != nil {
			return "", got.err
		}
		return s.exchange(ctx, got.code)
	case <-ctx.Done():
		return "", context.Cause(ctx)
	}
}

func (s *SignIn) exchange(ctx context.Context, code string) (string, error) {
	status, body, err := s.post(ctx, "/oauth2/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.redirect()},
		"client_id": {clientID}, "code_verifier": {s.verifier},
	})
	if err != nil {
		return "", fmt.Errorf("Cloudflare cannot be reached: %w", err)
	}
	var answer struct {
		Token string `json:"access_token"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &answer) != nil || status != http.StatusOK || answer.Token == "" {
		return "", fmt.Errorf("Cloudflare did not finish the sign-in (answer %d %s)", status, plain(answer.Error))
	}
	return answer.Token, nil
}

// Revoke makes the token useless.
func (s *SignIn) Revoke(ctx context.Context, token string) error {
	status, _, err := s.post(ctx, "/oauth2/revoke", url.Values{"token": {token}, "token_type_hint": {"access_token"}, "client_id": {clientID}})
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("answer %d", status)
	}
	return err
}

func (s *SignIn) post(ctx context.Context, path string, form url.Values) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Dash+path, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "bear-bridge")
	res, err := s.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, data, err
}
