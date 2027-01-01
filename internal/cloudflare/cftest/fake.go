// Package cftest is a stand-in for the Cloudflare API, for tests. All names
// and ids are made up.
package cftest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	Token     = "made-up-api-token"
	TunnelKey = "made-up-tunnel-key"
	Secret    = "made-up-client-secret"
	AccountID = "acc1"
	ZoneID    = "zone1"
	ZoneName  = "example.com"
	Team      = "example-team.cloudflareaccess.com"
)

type object = map[string]any

// API is a fake account with one domain.
type API struct {
	*httptest.Server

	mu     sync.Mutex
	t      *testing.T
	next   int
	writes []string

	ZeroTrust bool              // is Access switched on?
	Fail      map[string]int    // "METHOD path-suffix" -> status
	OnFail    func(call string) // runs when Fail hits

	IDPs, Apps, Tokens, Tunnels, Records []object
	Policies                             map[string][]object // by app
	Configs                              map[string]object   // by tunnel
	Ruleset                              object              // nil: none yet
}

// New starts a fake with Zero Trust switched on.
func New(t *testing.T) *API {
	a := &API{t: t, ZeroTrust: true, Fail: map[string]int{}, Policies: map[string][]object{}, Configs: map[string]object{}}
	a.Server = httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.Close)
	return a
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

func (a *API) id(prefix string) string {
	a.next++
	return fmt.Sprintf("%s-%d", prefix, a.next)
}

func (a *API) serve(w http.ResponseWriter, r *http.Request) {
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
	if r.Header.Get("Authorization") != "Bearer "+Token {
		reply(403, nil, 10000, "Authentication error")
		return
	}
	call := r.Method + " " + r.URL.Path
	for suffix, status := range a.Fail {
		if method, path, _ := strings.Cut(suffix, " "); method == r.Method && strings.HasSuffix(r.URL.Path, path) {
			if a.OnFail != nil {
				a.OnFail(call)
			}
			reply(status, nil, 10000, "Authentication error")
			return
		}
	}
	if r.Method != http.MethodGet {
		a.writes = append(a.writes, call)
	}
	body := object{}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	status, result, message := a.route(r, body)
	if status >= 400 {
		reply(status, nil, 7003, message)
		return
	}
	reply(status, result, 0, "")
}

func (a *API) route(r *http.Request, body object) (int, any, string) {
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/zones":
		if q.Get("name") == ZoneName {
			return 200, []object{{"id": ZoneID, "name": ZoneName, "status": "active", "account": object{"id": AccountID}}}, ""
		}
		return 200, []object{}, ""
	case len(p) >= 3 && p[0] == "accounts" && p[1] == AccountID:
		return a.account(r.Method, p[2:], body)
	case len(p) >= 3 && p[0] == "zones" && p[1] == ZoneID:
		return a.zone(r, p[2:], body)
	}
	return 404, nil, "no such route"
}

func (a *API) account(method string, p []string, body object) (int, any, string) {
	switch path := strings.Join(p, "/"); {
	case path == "access/organizations":
		if !a.ZeroTrust {
			return 404, nil, "access.api.error.not_enabled: access is not enabled"
		}
		return 200, object{"auth_domain": Team, "name": "example"}, ""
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
			n := len(a.Tokens) + 1
			body["client_id"] = fmt.Sprintf("made-up-client-%d.access", n)
			body["expires_at"] = time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339)
			status, result, message := a.collection(method, &a.Tokens, "token", "", body)
			shown := maps.Clone(result.(object))
			shown["client_secret"] = Secret
			return status, shown, message
		}
		return a.collection(method, &a.Tokens, "token", at(p, 2), body)
	case p[0] == "cfd_tunnel" && len(p) == 1:
		return a.collection(method, &a.Tunnels, "tunnel", "", body)
	case p[0] == "cfd_tunnel" && at(p, 2) == "token":
		return 200, TunnelKey, ""
	case p[0] == "cfd_tunnel" && at(p, 2) == "configurations":
		if method == http.MethodPut {
			a.Configs[p[1]] = body
		}
		if c, ok := a.Configs[p[1]]; ok {
			return 200, c, ""
		}
		return 200, object{"config": nil}, ""
	}
	return 404, nil, "no such route"
}

func (a *API) zone(r *http.Request, p []string, body object) (int, any, string) {
	switch path := strings.Join(p, "/"); {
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
