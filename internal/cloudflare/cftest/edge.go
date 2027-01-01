package cftest

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
)

// This file is what the internet sees: the login in front of an address, the
// front door and the tunnel.

// target is where a request to a host ends, past the login.
type target struct {
	port   int    // of the service on the Mac, 0 for none
	worker bool   // through the front door
	name   string // of the address, for messages
}

// lookup follows an address to the Mac. ok is false when there is no such name.
func (a *API) lookup(host string) (t target, ok bool) {
	script := ""
	if word, sub, free := strings.Cut(strings.TrimSuffix(host, ".workers.dev"), "."); free && strings.HasSuffix(host, ".workers.dev") {
		if s := a.Scripts[word]; sub != a.Sub || s == nil || !s.Enabled {
			return t, false
		}
		script = word
	} else {
		i := slices.IndexFunc(a.Records, func(r object) bool { return r["name"] == host && r["proxied"] == true })
		if i < 0 {
			return t, false
		}
		for _, r := range a.Routes {
			if r["pattern"] == host+"/*" {
				script, _ = r["script"].(string)
			}
		}
		if script == "" {
			tunnel, direct := strings.CutSuffix(fmt.Sprint(a.Records[i]["content"]), ".cfargotunnel.com")
			if direct {
				t.port = a.ingress(tunnel, host)
			}
			return t, true
		}
	}
	t.worker = true
	t.port = a.behind(script)
	return t, true
}

// behind is the port that a Worker leads to.
func (a *API) behind(script string) int {
	s := a.Scripts[script]
	if s == nil {
		return 0
	}
	bindings, _ := s.Meta["bindings"].([]any)
	for _, b := range bindings {
		for _, service := range a.Services {
			if b.(object)["service_id"] != service["id"] {
				continue
			}
			network := service["host"].(object)["network"].(object)
			if slices.ContainsFunc(a.Tunnels, func(o object) bool { return o["id"] == network["tunnel_id"] }) {
				port, _ := service["http_port"].(float64)
				return int(port)
			}
		}
	}
	return 0
}

func (a *API) ingress(tunnel, host string) int {
	config, _ := a.Configs[tunnel]["config"].(object)
	rules, _ := config["ingress"].([]any)
	for _, r := range rules {
		if o := r.(object); o["hostname"] == host {
			u, _ := url.Parse(fmt.Sprint(o["service"]))
			port, _ := strconv.Atoi(u.Port())
			return port
		}
	}
	return 0
}

func (a *API) app(host string) object {
	for _, app := range a.Apps {
		if app["domain"] == host {
			return app
		}
	}
	return nil
}

// lookForHoles runs after every change and notes each address that leads to the
// Mac without a login.
func (a *API) lookForHoles() {
	hosts := map[string]bool{}
	for _, r := range a.Records {
		hosts[fmt.Sprint(r["name"])] = true
	}
	for name, s := range a.Scripts {
		hosts[name+"."+a.Sub+".workers.dev"] = true
		if s.Previews && a.behind(name) != 0 {
			a.Exposed = append(a.Exposed, "preview addresses of "+name)
		}
	}
	for host := range hosts {
		if t, ok := a.lookup(host); ok && t.port != 0 && a.app(host) == nil {
			a.Exposed = append(a.Exposed, host)
		}
	}
}

// RoundTrip answers a request to an address in the internet.
func (a *API) RoundTrip(r *http.Request) (*http.Response, error) {
	res, next, err := a.edge(r)
	if next != nil {
		// Without the lock: the Mac may ask for the signing keys.
		if res, err = a.Origin(next.port, r); err != nil && next.worker {
			return answer(r, 502, "The Mac does not answer.", "X-Robots-Tag", "noindex, nofollow"), nil
		}
	}
	return res, err
}

func answer(r *http.Request, status int, text string, header ...string) *http.Response {
	h := http.Header{}
	for i := 0; i < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader([]byte(text))), Request: r}
}

func (a *API) edge(r *http.Request) (*http.Response, *target, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	host := r.URL.Hostname()
	if host == Team && r.URL.Path == "/cdn-cgi/access/certs" {
		return answer(r, 200, a.certs(), "Content-Type", "application/json"), nil, nil
	}
	t, ok := a.lookup(host)
	if !ok {
		return nil, nil, errors.New("no such host")
	}
	r.Header.Del("Cf-Access-Jwt-Assertion")
	if app := a.app(host); app != nil {
		signed := a.login(r, app)
		if signed == "" {
			res := answer(r, 401, "", "WWW-Authenticate", `Bearer realm="OAuth"`)
			if a.hides(host) {
				res.Header.Set("X-Robots-Tag", "noindex, nofollow")
			}
			return res, nil, nil
		}
		r.Header.Set("Cf-Access-Jwt-Assertion", signed)
	} else if t.worker {
		return answer(r, 403, "This address needs a login."), nil, nil
	}
	if t.worker && a.Slow > 0 {
		a.Slow--
		return answer(r, 404, "There is nothing here yet"), nil, nil
	}
	if t.port == 0 {
		return answer(r, 502, "no way to the Mac"), nil, nil
	}
	return nil, &t, nil
}

func (a *API) hides(host string) bool {
	rules, _ := a.Ruleset["rules"].([]any)
	return slices.ContainsFunc(rules, func(x any) bool {
		rule := x.(object)
		return rule["enabled"] == true && rule["expression"] == fmt.Sprintf("http.host eq %q", host)
	})
}

// login returns the signed identity of a caller that the application lets in.
func (a *API) login(r *http.Request, app object) string {
	client := r.Header.Get("CF-Access-Client-Id")
	if client == "" || r.Header.Get("CF-Access-Client-Secret") != Secret {
		return ""
	}
	r.Header.Del("CF-Access-Client-Id")
	r.Header.Del("CF-Access-Client-Secret")
	for _, t := range a.Tokens {
		if t["client_id"] != client {
			continue
		}
		for _, p := range a.Policies[app["id"].(string)] {
			data, _ := json.Marshal(p["include"])
			if strings.Contains(string(data), fmt.Sprintf(`"token_id":%q`, t["id"])) {
				return a.Sign(app, jwt.MapClaims{"common_name": client, "sub": ""})
			}
		}
	}
	return ""
}

// Sign signs an identity like Cloudflare Access.
func (a *API) Sign(app object, claims jwt.MapClaims) string {
	claims["iss"], claims["aud"] = "https://"+Team, []any{app["aud"]}
	claims["iat"], claims["exp"] = time.Now().Unix(), time.Now().Add(time.Hour).Unix()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "key-1"
	signed, err := token.SignedString(a.signer())
	if err != nil {
		panic(err)
	}
	return signed
}

func (a *API) signer() *rsa.PrivateKey {
	if a.key == nil {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		a.key = key
	}
	return a.key
}

func (a *API) certs() string {
	k := a.signer()
	data, _ := json.Marshal(object{"keys": []object{{
		"kid": "key-1", "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
	}}})
	return string(data)
}

// signIn is dash.cloudflare.com/oauth2. It is as strict as the real one.
func (a *API) signIn(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	a.mu.Lock()
	defer a.mu.Unlock()
	refuse := func(why string) { http.Error(w, `{"error":"`+why+`"}`, http.StatusBadRequest) }
	switch r.URL.Path {
	case "/oauth2/auth":
		back, err := url.Parse(r.Form.Get("redirect_uri"))
		if err != nil || back.Scheme != "http" || back.Path != "/callback" || back.Hostname() != "localhost" {
			refuse("invalid_redirect_uri")
			return
		}
		if _, _, err := net.SplitHostPort(back.Host); err != nil {
			refuse("invalid_redirect_uri")
			return
		}
		if r.Form.Get("client_id") == "" || r.Form.Get("response_type") != "code" || r.Form.Get("code_challenge_method") != "S256" ||
			r.Form.Get("code_challenge") == "" || len(r.Form.Get("state")) < 8 {
			refuse("invalid_request")
			return
		}
		if a.Ask && r.Form.Get("click") == "" {
			link := func(click string) string {
				q := r.URL.Query()
				q.Set("click", click)
				return html.EscapeString("?" + q.Encode())
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><title>Stand-in</title><body style="font:18px -apple-system;margin:80px auto;max-width:480px"><h1>Stand-in for Cloudflare</h1><p>bear-bridge wants to use the example account.</p><p><a href="%s">Cancel</a> &nbsp; <a href="%s"><b>Allow</b></a></p>`, link("cancel"), link("allow"))
			return
		}
		q := url.Values{"state": {r.Form.Get("state")}}
		switch {
		case a.Deny || r.Form.Get("click") == "cancel":
			q.Set("error", "access_denied")
		case !slices.Equal(strings.Fields(r.Form.Get("scope")), cloudflare.Scopes):
			q.Set("error", "invalid_scope")
		default:
			code := a.id("made-up-code")
			a.codes[code] = r.Form.Get("code_challenge")
			q.Set("code", code)
		}
		back.RawQuery = q.Encode()
		http.Redirect(w, r, back.String(), http.StatusFound)
	case "/oauth2/token":
		challenge, ok := a.codes[r.Form.Get("code")]
		delete(a.codes, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Method != http.MethodPost || !ok || r.Form.Get("grant_type") != "authorization_code" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
			refuse("invalid_grant")
			return
		}
		token := a.id("made-up-sign-in-token")
		a.granted[token] = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(object{"access_token": token, "token_type": "bearer", "expires_in": 3600})
	case "/oauth2/revoke":
		if a.granted[r.Form.Get("token")] {
			a.granted[r.Form.Get("token")] = false
			a.Revoked++
		}
	default:
		http.NotFound(w, r)
	}
}
