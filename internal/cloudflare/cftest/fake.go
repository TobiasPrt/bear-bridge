// Package cftest is a stand-in for Cloudflare, for tests: its API, its sign-in
// and what it does with a request to an address. All names and ids are made up.
package cftest

import (
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
)

const (
	Token     = "made-up-api-token"
	TunnelKey = "made-up-tunnel-key"
	Secret    = "made-up-client-secret"
	AccountID = "acc1"
	ZoneID    = "zone1"
	ZoneName  = "example.com"
	Team      = "example-team.cloudflareaccess.com"
	Email     = "owner@example.com"
	Subdomain = "example-name"
)

type object = map[string]any

// API is a fake Cloudflare with one account and one domain.
type API struct {
	*httptest.Server

	mu     sync.Mutex
	next   int
	writes []string

	ZeroTrust bool                  // is Access switched on?
	Org       object                // its settings
	Fail      map[string]int        // "METHOD path-suffix" -> status
	Refuse    func(call string) int // a status other than 0 is the answer to the call

	Accounts []object
	Zones    []object
	// Workers
	Sub     string                                                  // the account's name below workers.dev
	Taken   map[string]bool                                         // names of other accounts
	TakenIf func(name string) bool                                  // and more of them
	Scripts map[string]*Script                                      // by name
	Routes  []object                                                // of the domain
	Slow    int                                                     // how many requests a new address still fails
	Exposed []string                                                // addresses that led to the Mac without a login
	Origin  func(port int, r *http.Request) (*http.Response, error) // the Mac behind the tunnel

	IDPs, Apps, Tokens, Tunnels, Records, Services []object
	Policies                                       map[string][]object // by app
	Configs                                        map[string]object   // by tunnel
	Ruleset                                        object              // nil: none yet

	// Sign-in
	Deny    bool              // the person clicks on Cancel
	Ask     bool              // show a page with two buttons
	codes   map[string]string // code -> challenge
	granted map[string]bool   // token -> still valid
	Lacks   string            // a scope that sign-ins do not get
	Revoked int

	key *rsa.PrivateKey
}

// Script is a Worker.
type Script struct {
	Meta     object
	Source   string
	Enabled  bool
	Previews bool
}

// Start starts a fake with Zero Trust switched on. The caller closes it.
func Start() *API {
	a := &API{
		ZeroTrust: true, Org: object{"auth_domain": Team, "name": "example", "session_duration": "24h", "login_design": object{}, "created_at": "2027-01-01T10:00:00Z",
			// As Cloudflare returns it for a new organization, and refuses it.
			"service_token_inactivity": object{"enabled": false}},
		Fail: map[string]int{}, Policies: map[string][]object{}, Configs: map[string]object{},
		Accounts: []object{{"id": AccountID, "name": "Example account"}},
		Zones:    []object{{"id": ZoneID, "name": ZoneName, "status": "active", "account": object{"id": AccountID}}},
		Sub:      Subdomain, Taken: map[string]bool{"taken": true}, Scripts: map[string]*Script{},
		codes: map[string]string{}, granted: map[string]bool{},
	}
	a.Origin = func(port int, r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = "http", fmt.Sprintf("127.0.0.1:%d", port)
		return http.DefaultTransport.RoundTrip(r)
	}
	a.Server = httptest.NewServer(a)
	return a
}

// New starts a fake for a test.
func New(t interface{ Cleanup(func()) }) *API {
	a := Start()
	t.Cleanup(a.Close)
	return a
}

// Load fills the fake with what another version made, as JSON.
func (a *API) Load(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next = 100 // new ids must differ from the ones in data
	return json.Unmarshal(data, &struct {
		IDPs     *[]object            `json:"idps"`
		Apps     *[]object            `json:"apps"`
		Policies *map[string][]object `json:"policies"`
		Tunnels  *[]object            `json:"tunnels"`
		Configs  *map[string]object   `json:"configs"`
		Records  *[]object            `json:"records"`
		Ruleset  *object              `json:"ruleset"`
		Tokens   *[]object            `json:"tokens"`
	}{&a.IDPs, &a.Apps, &a.Policies, &a.Tunnels, &a.Configs, &a.Records, &a.Ruleset, &a.Tokens})
}

// Writes returns the changes since the last time, as "METHOD path".
func (a *API) Writes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.writes
	a.writes = nil
	return w
}

// Edit changes the fake's data safely.
func (a *API) Edit(f func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f()
}

// Valid says how many tokens of a sign-in still work.
func (a *API) Valid() (n int) {
	a.Edit(func() {
		for _, ok := range a.granted {
			if ok {
				n++
			}
		}
	})
	return n
}

func (a *API) id(prefix string) string {
	a.next++
	return fmt.Sprintf("%s-%d", prefix, a.next)
}

// ServeHTTP is all of Cloudflare: the API, the sign-in, and the addresses.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch host := r.Host; {
	case strings.HasPrefix(r.URL.Path, "/oauth2/"):
		a.signIn(w, r)
	case host == "api.cloudflare.com" || strings.HasPrefix(host, "127.0.0.1:") || strings.HasPrefix(host, "localhost:"):
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/client/v4")
		a.api(w, r)
	default:
		r.URL.Scheme, r.URL.Host, r.RequestURI = "https", host, ""
		res, err := a.RoundTrip(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		maps.Copy(w.Header(), res.Header)
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	}
}

func (a *API) api(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reply := func(status int, result any, code int, message string) {
		body := object{"success": status < 400, "errors": []any{}, "messages": []any{}, "result": result}
		if status >= 400 {
			body["errors"] = []any{object{"code": code, "message": message}}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token != Token && !a.granted[token] {
		reply(403, nil, 10000, "Authentication error")
		return
	}
	call := r.Method + " " + r.URL.Path
	for suffix, status := range a.Fail {
		if method, path, _ := strings.Cut(suffix, " "); method == r.Method && strings.HasSuffix(r.URL.Path, path) {
			reply(status, nil, 10000, "Authentication error")
			return
		}
	}
	if a.Refuse != nil {
		if status := a.Refuse(call); status != 0 {
			reply(status, nil, 10013, "internal error")
			return
		}
	}
	// An API token has the older permission "Workers Scripts", which allows it.
	if scope := "workers-scripts.admin"; token != Token && a.needsWorkersAdmin(r) && (a.Lacks == scope || !slices.Contains(cloudflare.Scopes, scope)) {
		reply(403, nil, 10023, "No access to the specified resource")
		return
	}
	if r.Method != http.MethodGet {
		a.writes = append(a.writes, call)
	}
	body := object{}
	if kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind == "multipart/form-data" {
		form, err := multipart.NewReader(r.Body, params["boundary"]).ReadForm(1 << 20)
		if err == nil && len(form.Value["metadata"]) == 1 && len(form.File["worker.js"]) == 1 {
			_ = json.Unmarshal([]byte(form.Value["metadata"][0]), &body)
			if f, err := form.File["worker.js"][0].Open(); err == nil {
				source, _ := io.ReadAll(f)
				body["source"] = string(source)
			}
		}
	} else if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	status, result, message := a.route(r, body)
	a.lookForHoles()
	if status >= 400 {
		code := 7003
		if c, ok := codes[message]; ok {
			code = c
		} else if strings.HasSuffix(r.URL.Path, "/workers/subdomain") && status == 404 {
			code = 10007
		}
		reply(status, nil, code, message)
		return
	}
	reply(status, result, 0, "")
}

// needsWorkersAdmin says what an editor of Workers may not do: create or delete
// one, or change the name below workers.dev.
func (a *API) needsWorkersAdmin(r *http.Request) bool {
	workers := "/accounts/" + AccountID + "/workers/"
	if r.Method == http.MethodPut && r.URL.Path == workers+"subdomain" {
		return true
	}
	name, ok := strings.CutPrefix(r.URL.Path, workers+"scripts/")
	return ok && !strings.Contains(name, "/") && (r.Method == http.MethodDelete || r.Method == http.MethodPut && a.Scripts[name] == nil)
}

func (a *API) route(r *http.Request, body object) (int, any, string) {
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/user":
		return 200, object{"id": "user1", "email": Email}, ""
	case r.URL.Path == "/accounts":
		return 200, a.Accounts, ""
	case r.URL.Path == "/memberships":
		return 200, []object{}, ""
	case r.URL.Path == "/zones":
		found := []object{}
		for _, z := range a.Zones {
			if q.Get("name") == "" || q.Get("name") == z["name"] {
				found = append(found, z)
			}
		}
		return 200, found, ""
	case len(p) >= 3 && p[0] == "accounts" && p[1] == AccountID && p[2] == "workers":
		return a.workers(r.Method, p[3:], body)
	case len(p) >= 3 && p[0] == "accounts" && p[1] == AccountID:
		return a.account(r.Method, p[2:], body)
	case len(p) >= 3 && p[0] == "zones" && p[1] == ZoneID:
		return a.zone(r, p[2:], body)
	}
	return 404, nil, "no such route"
}

// What Cloudflare answers where the code matters.
const (
	nameTaken  = "Subdomain is unavailable. Please try a different one."
	nameIsFree = "This subdomain is not registered."
	badOrg     = "access.api.error.invalid_org_config: service_token_inactivity must include enabled, inactivity_threshold_days, and action"
)

var codes = map[string]int{nameTaken: 10031, nameIsFree: 10032, badOrg: 12062}

func (a *API) taken(name string) bool { return a.Taken[name] || a.TakenIf != nil && a.TakenIf(name) }

func (a *API) workers(method string, p []string, body object) (int, any, string) {
	if p[0] == "subdomains" && len(p) == 2 && method == http.MethodGet {
		if a.taken(p[1]) {
			return 403, nil, nameTaken
		}
		return 404, nil, nameIsFree
	}
	if p[0] == "subdomain" {
		if method == http.MethodPut {
			name, _ := body["subdomain"].(string)
			if a.taken(name) {
				return 403, nil, nameTaken
			}
			a.Sub = name
		}
		if a.Sub == "" {
			return 404, nil, "You do not have a workers.dev subdomain."
		}
		return 200, object{"subdomain": a.Sub}, ""
	}
	if p[0] != "scripts" {
		return 404, nil, "no such route"
	}
	if len(p) == 1 {
		list := []object{}
		for _, name := range slices.Sorted(maps.Keys(a.Scripts)) {
			list = append(list, object{"id": name, "tags": a.Scripts[name].Meta["tags"]})
		}
		return 200, list, ""
	}
	s := a.Scripts[p[1]]
	if method == http.MethodPut && len(p) == 2 {
		if body["main_module"] != "worker.js" || body["source"] == nil {
			return 400, nil, "the upload is not complete"
		}
		if s == nil { // the worst case: a new Worker is online at once
			s = &Script{Enabled: true, Previews: true}
			a.Scripts[p[1]] = s
		}
		s.Source, _ = body["source"].(string)
		delete(body, "source")
		s.Meta = body
		return 200, object{"id": p[1]}, ""
	}
	if s == nil {
		return 404, nil, "This Worker does not exist on your account."
	}
	switch {
	case method == http.MethodDelete && len(p) == 2:
		delete(a.Scripts, p[1])
		return 200, nil, ""
	case at(p, 2) == "settings":
		return 200, s.Meta, ""
	case at(p, 2) == "subdomain":
		if method == http.MethodPost {
			s.Enabled, s.Previews = body["enabled"] == true, body["previews_enabled"] == true
		}
		return 200, object{"enabled": s.Enabled, "previews_enabled": s.Previews}, ""
	}
	return 404, nil, "no such route"
}

func (a *API) account(method string, p []string, body object) (int, any, string) {
	switch path := strings.Join(p, "/"); {
	case path == "access/organizations":
		if !a.ZeroTrust {
			return 404, nil, "access.api.error.not_enabled: access is not enabled"
		}
		if method == http.MethodPut { // it changes what is sent
			if body["auth_domain"] != Team || body["name"] == nil {
				return 400, nil, "access.api.error.invalid_request"
			}
			if s, ok := body["service_token_inactivity"].(object); ok && len(s) < 3 {
				return 400, nil, badOrg
			}
			org := maps.Clone(a.Org)
			maps.Copy(org, body)
			a.Org = org
		}
		return 200, a.Org, ""
	case strings.HasPrefix(path, "access/") && !a.ZeroTrust:
		return 403, nil, "access.api.error.not_enabled"
	case path == "access/identity_providers":
		return a.collection(method, &a.IDPs, "idp", "", body)
	case p[0] == "access" && p[1] == "apps" && len(p) <= 3:
		if method == http.MethodPost {
			body["aud"] = "made-up-audience"
		}
		return a.collection(method, &a.Apps, "app", at(p, 2), body)
	case p[0] == "access" && p[1] == "apps" && p[3] == "policies":
		if !slices.ContainsFunc(a.Apps, func(o object) bool { return o["id"] == p[2] }) {
			return 404, nil, "not found"
		}
		list := a.Policies[p[2]]
		for _, other := range list {
			if other["precedence"] == body["precedence"] && other["id"] != at(p, 4) && method != http.MethodGet && method != http.MethodDelete {
				return 400, nil, "precedence must be unique"
			}
		}
		status, result, message := a.collection(method, &list, "policy", at(p, 4), body)
		a.Policies[p[2]] = list
		return status, result, message
	case p[0] == "access" && p[1] == "service_tokens":
		if method == http.MethodPost {
			a.next++
			body["client_id"] = fmt.Sprintf("made-up-client-%d.access", a.next)
			length, err := time.ParseDuration(body["duration"].(string))
			if err != nil {
				return 400, nil, "wrong duration"
			}
			body["expires_at"] = time.Now().Add(length).UTC().Format(time.RFC3339)
			status, result, message := a.collection(method, &a.Tokens, "token", "", body)
			shown := maps.Clone(result.(object))
			shown["client_secret"] = Secret
			return status, shown, message
		}
		return a.collection(method, &a.Tokens, "token", at(p, 2), body)
	case strings.HasPrefix(path, "connectivity/directory/services"):
		if method == http.MethodPut || method == http.MethodPost {
			if host, _ := body["host"].(object); host == nil || host["ipv4"] != "127.0.0.1" || body["type"] != "http" {
				return 400, nil, "the service is not complete"
			}
		}
		status, result, message := a.collection(method, &a.Services, "service", at(p, 3), body)
		for _, s := range a.Services {
			s["service_id"] = s["id"]
		}
		return status, result, message
	case p[0] == "cfd_tunnel" && at(p, 2) == "token":
		return 200, TunnelKey, ""
	case p[0] == "cfd_tunnel" && at(p, 2) == "connections":
		return 200, nil, ""
	case p[0] == "cfd_tunnel" && at(p, 2) == "configurations":
		if method == http.MethodPut {
			a.Configs[p[1]] = body
		}
		if c, ok := a.Configs[p[1]]; ok {
			return 200, c, ""
		}
		return 200, object{"config": nil}, ""
	case p[0] == "cfd_tunnel":
		return a.collection(method, &a.Tunnels, "tunnel", at(p, 1), body)
	}
	return 404, nil, "no such route"
}

func (a *API) zone(r *http.Request, p []string, body object) (int, any, string) {
	switch path := strings.Join(p, "/"); {
	case p[0] == "workers" && at(p, 1) == "routes":
		return a.collection(r.Method, &a.Routes, "route", at(p, 2), body)
	case p[0] == "dns_records":
		if r.Method == http.MethodGet {
			list := []object{}
			for _, rec := range a.Records {
				if rec["name"] == r.URL.Query().Get("name") {
					list = append(list, rec)
				}
			}
			return 200, list, ""
		}
		return a.collection(r.Method, &a.Records, "record", at(p, 1), body)
	case path == "rulesets/phases/http_response_headers_transform/entrypoint" && r.Method == http.MethodGet:
		if a.Ruleset == nil {
			return 404, nil, "could not find entrypoint ruleset"
		}
		return 200, a.Ruleset, ""
	case path == "rulesets" && r.Method == http.MethodPost:
		body["id"] = a.id("ruleset")
		for _, rule := range body["rules"].([]any) {
			rule.(object)["id"] = a.id("rule")
		}
		a.Ruleset = body
		return 200, body, ""
	case p[0] == "rulesets" && at(p, 2) == "rules" && a.Ruleset != nil && p[1] == a.Ruleset["id"]:
		var rules []object
		for _, x := range a.Ruleset["rules"].([]any) {
			rules = append(rules, x.(object))
		}
		status, _, message := a.collection(r.Method, &rules, "rule", at(p, 3), body)
		out := []any{}
		for _, x := range rules {
			out = append(out, x)
		}
		a.Ruleset["rules"] = out
		return status, a.Ruleset, message
	}
	return 404, nil, "no such route"
}

func at(p []string, i int) string {
	if i < len(p) {
		return p[i]
	}
	return ""
}

func (a *API) collection(method string, list *[]object, prefix, id string, body object) (int, any, string) {
	i := slices.IndexFunc(*list, func(o object) bool { return o["id"] == id })
	if method != http.MethodPost && id != "" && i < 0 {
		return 404, nil, "not found"
	}
	switch method {
	case http.MethodGet:
		if id != "" {
			return 200, (*list)[i], ""
		}
		if *list == nil {
			return 200, []object{}, ""
		}
		return 200, *list, ""
	case http.MethodPost:
		body["id"] = a.id(prefix)
		*list = append(*list, body)
		return 200, body, ""
	case http.MethodPut, http.MethodPatch:
		next := body
		if method == http.MethodPatch {
			next = maps.Clone((*list)[i])
			maps.Copy(next, body)
		}
		next["id"] = id
		if aud, ok := (*list)[i]["aud"]; ok {
			next["aud"] = aud
		}
		(*list)[i] = next
		return 200, next, ""
	case http.MethodDelete:
		*list = slices.Delete(*list, i, i+1)
		return 200, object{"id": id}, ""
	}
	return 405, nil, "method not allowed"
}
