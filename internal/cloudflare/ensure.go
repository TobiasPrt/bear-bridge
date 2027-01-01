package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Each Ensure function looks first and changes only what is missing or
// different, so that setup can run again at any time. What it creates carries
// the host name, so that it is found again even without the config file.

const (
	comment     = "bear-bridge"
	ownerPolicy = "bear-bridge: owner"
	tokenPolicy = "bear-bridge: token "
	phase       = "http_response_headers_transform"
)

// RedirectURIs are the addresses that assistants return to after sign-in, as
// their makers document them. Add one only with its source. An address may end
// in /* for everything below it, which Cloudflare understands.
//
// Assistants that return to localhost need no entry. The Gemini app is left out
// on purpose: it returns to oauth-redirect.googleusercontent.com, where other
// developers can get addresses too. Owners who want it add it themselves.
var RedirectURIs = []string{
	// Claude: https://claude.com/docs/connectors/building/authentication
	"https://claude.ai/api/mcp/auth_callback",
	"https://claude.com/api/mcp/auth_callback",
	// Grok: not in its docs, in use since the first release
	"https://grok.com/connectors-oauth-exchange-code/",
	// ChatGPT and its dots: https://developers.openai.com/plugins/build/auth
	// The second one ends in an id that ChatGPT makes up for each connection.
	"https://chatgpt.com/connector_platform_oauth_redirect",
	"https://chatgpt.com/connector/oauth/*",
	// Google Antigravity, here and as a remote agent: https://antigravity.google/docs/mcp
	"https://antigravity.google/oauth-callback",
	"https://antigravity.google.com/oauth/callback",
	// Perplexity: https://www.perplexity.ai/help-center/en/articles/13915507-adding-custom-remote-connectors
	"https://www.perplexity.ai/rest/connections/oauth_callback",
	"https://enterprise.perplexity.ai/rest/connections/oauth_callback",
	// Cursor: https://cursor.com/docs/mcp
	"https://www.cursor.com/agents/mcp/oauth/callback",
	// VS Code: https://code.visualstudio.com/api/extension-guides/ai/mcp
	"https://vscode.dev/redirect",
}

func name(host string) string { return "bear-bridge " + host }

// Zone is a domain at Cloudflare.
type Zone struct{ ID, Name, AccountID string }

// ErrNoZone means that the token sees no domain for the host name.
var ErrNoZone = errors.New("no active domain for this address is visible to the token")

// FindZone returns the domain that the host name belongs to.
func (c *Client) FindZone(ctx context.Context, host string) (Zone, error) {
	labels := strings.Split(host, ".")
	for i := 0; i < len(labels)-1; i++ {
		candidate := strings.Join(labels[i:], ".")
		var zones []struct {
			ID, Name, Status string
			Account          struct{ ID string }
		}
		if err := c.get(ctx, "/zones?name="+url.QueryEscape(candidate), &zones); err != nil {
			return Zone{}, err
		}
		for _, z := range zones {
			if z.Name == candidate && z.Status == "active" {
				return Zone{z.ID, z.Name, z.Account.ID}, nil
			}
		}
	}
	return Zone{}, ErrNoZone
}

// ErrNoOrganization means that Zero Trust was never switched on.
var ErrNoOrganization = errors.New("Zero Trust is not switched on for this Cloudflare account")

// TeamDomain returns https://<team>.cloudflareaccess.com.
func (c *Client) TeamDomain(ctx context.Context, account string) (string, error) {
	var org object
	err := c.get(ctx, "/accounts/"+account+"/access/organizations", &org)
	var e *Error
	if notFound(err) || errors.As(err, &e) && strings.Contains(e.Message, "not_enabled") {
		return "", ErrNoOrganization
	}
	if err != nil {
		return "", err
	}
	domain := str(org, "auth_domain")
	if domain == "" {
		return "", ErrNoOrganization
	}
	return "https://" + strings.TrimPrefix(domain, "https://"), nil
}

// EnsureOneTimePIN returns the login method that mails a code.
func (c *Client) EnsureOneTimePIN(ctx context.Context, account string) (string, error) {
	path := "/accounts/" + account + "/access/identity_providers"
	all, err := c.list(ctx, path, nil)
	if err != nil {
		return "", err
	}
	for _, p := range all {
		if str(p, "type") == "onetimepin" {
			return str(p, "id"), nil
		}
	}
	var made object
	err = c.change(ctx, "the login method with one-time codes", http.MethodPost, path,
		object{"name": "One-time PIN", "type": "onetimepin", "config": object{}}, &made)
	return str(made, "id"), err
}

// EnsureApp creates the Access application, which asks everybody for a login.
func (c *Client) EnsureApp(ctx context.Context, account, host, knownID, idp string, sessionDays int) (id, audience string, err error) {
	path := "/accounts/" + account + "/access/apps"
	all, err := c.list(ctx, path, nil)
	if err != nil {
		return "", "", err
	}
	var have object
	for _, app := range all {
		if str(app, "id") == knownID && knownID != "" || str(app, "name") == name(host) {
			have = app
			continue
		}
		if covers(app, host) {
			return "", "", &Conflict{fmt.Sprintf("the Access application %q", str(app, "name"))}
		}
	}
	uris := []any{}
	for _, u := range RedirectURIs {
		uris = append(uris, u)
	}
	// Keep return addresses that the owner added.
	oauth, _ := have["oauth_configuration"].(object)
	registration, _ := oauth["dynamic_client_registration"].(object)
	existing, _ := registration["allowed_uris"].([]any)
	if len(existing) > 0 {
		merged := append([]any{}, existing...)
		for _, u := range uris {
			if !contains(merged, u) {
				merged = append(merged, u)
			}
		}
		uris = merged
	}
	want := object{
		"name": name(host), "type": "self_hosted", "domain": host,
		"destinations":              []any{object{"type": "public", "uri": host}},
		"allowed_idps":              []any{idp},
		"session_duration":          "24h",
		"app_launcher_visible":      false,
		"service_auth_401_redirect": true,
		"oauth_configuration": object{
			"enabled": true,
			"dynamic_client_registration": object{
				"enabled": true, "allow_any_on_localhost": true, "allow_any_on_loopback": true, "allowed_uris": uris,
			},
			"grant": object{"session_duration": fmt.Sprintf("%dh", sessionDays*24), "access_token_lifetime": "15m"},
		},
	}
	got := have
	switch {
	case have == nil:
		err = c.change(ctx, "the Access application", http.MethodPost, path, want, &got)
	case !holds(have, want):
		body := merge(have, want)
		for _, k := range []string{"id", "uid", "aud", "created_at", "updated_at", "self_hosted_domains"} {
			delete(body, k)
		}
		err = c.change(ctx, "the Access application", http.MethodPut, path+"/"+str(have, "id"), body, &got)
	}
	if err != nil {
		return "", "", err
	}
	id, audience = str(got, "id"), str(got, "aud")
	if id == "" || audience == "" {
		return "", "", errors.New("Cloudflare returned an application without id or audience")
	}
	return id, audience, nil
}

func contains(list []any, v any) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func covers(app object, host string) bool {
	if hostOf(str(app, "domain")) == host {
		return true
	}
	domains, _ := app["self_hosted_domains"].([]any)
	for _, d := range domains {
		if s, _ := d.(string); hostOf(s) == host {
			return true
		}
	}
	destinations, _ := app["destinations"].([]any)
	for _, d := range destinations {
		if o, _ := d.(object); hostOf(str(o, "uri")) == host {
			return true
		}
	}
	return false
}

// EnsureOwner lets one mail address in. It returns the names of policies that
// bear-bridge did not create and that let somebody else in.
func (c *Client) EnsureOwner(ctx context.Context, account, app, email string) (others []string, err error) {
	all, err := c.policies(ctx, account, app)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if !strings.HasPrefix(str(p, "name"), "bear-bridge: ") && str(p, "decision") != "deny" {
			others = append(others, str(p, "name"))
		}
	}
	want := object{"decision": "allow", "include": []any{object{"email": object{"email": email}}}}
	return others, c.ensurePolicy(ctx, account, app, all, ownerPolicy, want)
}

// EnsureToken lets a service token in.
func (c *Client) EnsureToken(ctx context.Context, account, app, tokenName, tokenID string) error {
	all, err := c.policies(ctx, account, app)
	if err != nil {
		return err
	}
	want := object{"decision": "non_identity", "include": []any{object{"service_token": object{"token_id": tokenID}}}}
	return c.ensurePolicy(ctx, account, app, all, tokenPolicy+tokenName, want)
}

func (c *Client) policies(ctx context.Context, account, app string) ([]object, error) {
	return c.list(ctx, "/accounts/"+account+"/access/apps/"+app+"/policies", nil)
}

func (c *Client) ensurePolicy(ctx context.Context, account, app string, all []object, policy string, want object) error {
	path := "/accounts/" + account + "/access/apps/" + app + "/policies"
	next := 1.0
	for _, p := range all {
		if n, _ := p["precedence"].(float64); n >= next {
			next = n + 1
		}
	}
	for _, p := range all {
		if str(p, "name") != policy {
			continue
		}
		if holds(p, want) {
			return nil
		}
		want["name"], want["precedence"] = policy, p["precedence"]
		// The owner may have made the policy stricter.
		for _, k := range []string{"exclude", "require"} {
			if list, _ := p[k].([]any); len(list) > 0 {
				want[k] = list
			}
		}
		return c.change(ctx, "the Access policy "+policy, http.MethodPut, path+"/"+str(p, "id"), want, nil)
	}
	want["name"], want["precedence"] = policy, next
	return c.change(ctx, "the Access policy "+policy, http.MethodPost, path, want, nil)
}

// ServiceToken is a new token. Cloudflare shows the secret only this once.
type ServiceToken struct {
	ID           string    `json:"id"`
	ClientID     string    `json:"client_id"`
	ClientSecret string    `json:"client_secret"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// CreateToken creates a service token for one year.
func (c *Client) CreateToken(ctx context.Context, account, tokenName string) (ServiceToken, error) {
	var t ServiceToken
	err := c.change(ctx, "the service token", http.MethodPost, "/accounts/"+account+"/access/service_tokens",
		object{"name": "bear-bridge " + tokenName, "duration": "8760h"}, &t)
	if err == nil && (t.ID == "" || t.ClientID == "" || t.ClientSecret == "") {
		err = errors.New("Cloudflare returned an incomplete service token")
	}
	return t, err
}

// RemoveToken takes a service token's policy away and deletes the token. What
// is gone already is fine.
func (c *Client) RemoveToken(ctx context.Context, account, app, tokenName, tokenID string) error {
	all, err := c.policies(ctx, account, app)
	if err != nil {
		return err
	}
	for _, p := range all {
		if str(p, "name") == tokenPolicy+tokenName {
			err := c.change(ctx, "the policy", http.MethodDelete, "/accounts/"+account+"/access/apps/"+app+"/policies/"+str(p, "id"), nil, nil)
			if err != nil && !notFound(err) {
				return err
			}
		}
	}
	return c.DeleteToken(ctx, account, tokenID)
}

// DeleteToken deletes a service token.
func (c *Client) DeleteToken(ctx context.Context, account, tokenID string) error {
	err := c.change(ctx, "the service token", http.MethodDelete, "/accounts/"+account+"/access/service_tokens/"+tokenID, nil, nil)
	if notFound(err) {
		return nil
	}
	return err
}

// EnsureTunnel creates the tunnel and points it at the bridge.
func (c *Client) EnsureTunnel(ctx context.Context, account, host, knownID, origin string) (string, error) {
	path := "/accounts/" + account + "/cfd_tunnel"
	all, err := c.list(ctx, path, url.Values{"is_deleted": {"false"}})
	if err != nil {
		return "", err
	}
	id := ""
	for _, t := range all {
		if str(t, "id") == knownID && knownID != "" || str(t, "name") == name(host) && id == "" {
			id = str(t, "id")
		}
	}
	if id == "" {
		var made object
		if err := c.change(ctx, "the tunnel", http.MethodPost, path, object{"name": name(host), "config_src": "cloudflare"}, &made); err != nil {
			return "", err
		}
		if id = str(made, "id"); id == "" {
			return "", errors.New("Cloudflare returned a tunnel without id")
		}
	}
	want := object{"ingress": []any{
		object{"hostname": host, "service": origin},
		object{"service": "http_status:404"},
	}}
	var have object
	if err := c.get(ctx, path+"/"+id+"/configurations", &have); err != nil && !notFound(err) {
		return "", err
	}
	if holds(have["config"], want) {
		return id, nil
	}
	return id, c.change(ctx, "the tunnel's target", http.MethodPut, path+"/"+id+"/configurations", object{"config": want}, nil)
}

// TunnelToken returns the key with which cloudflared runs the tunnel.
func (c *Client) TunnelToken(ctx context.Context, account, tunnel string) (string, error) {
	var token string
	if err := c.get(ctx, "/accounts/"+account+"/cfd_tunnel/"+tunnel+"/token", &token); err != nil {
		return "", err
	}
	if token == "" {
		return "", errors.New("Cloudflare returned an empty tunnel key")
	}
	return token, nil
}

// EnsureDNS points the host name at the tunnel.
func (c *Client) EnsureDNS(ctx context.Context, zone, host, tunnel string) error {
	path := "/zones/" + zone + "/dns_records"
	all, err := c.list(ctx, path, url.Values{"name": {host}})
	if err != nil {
		return err
	}
	want := object{"type": "CNAME", "name": host, "content": tunnel + ".cfargotunnel.com", "proxied": true}
	for _, r := range all {
		kind := str(r, "type")
		if !strings.EqualFold(str(r, "name"), host) || kind != "A" && kind != "AAAA" && kind != "CNAME" {
			continue
		}
		if holds(r, want) {
			return nil
		}
		if str(r, "comment") != comment && str(r, "content") != want["content"] {
			return &Conflict{"a DNS record (" + kind + ")"}
		}
		return c.change(ctx, "the DNS record", http.MethodPatch, path+"/"+str(r, "id"), want, nil)
	}
	want["comment"], want["ttl"] = comment, 1
	return c.change(ctx, "the DNS record", http.MethodPost, path, want, nil)
}

// EnsureNoIndex adds one rule that keeps the host name out of search engines,
// also on Cloudflare's own login pages. Other rules stay as they are.
func (c *Client) EnsureNoIndex(ctx context.Context, zone, host string) error {
	const what = "the rule that keeps the address out of search engines"
	rule := object{
		"expression": fmt.Sprintf("http.host eq %q", host), "action": "rewrite", "enabled": true,
		"action_parameters": object{"headers": object{"X-Robots-Tag": object{"operation": "set", "value": "noindex, nofollow"}}},
	}
	ref := "bear_bridge_noindex_" + strings.NewReplacer(".", "_", "-", "_").Replace(host)
	full := merge(rule, object{"ref": ref, "description": "bear-bridge: keep " + host + " out of search engines"})

	rulesets := "/zones/" + zone + "/rulesets"
	var set object
	err := c.get(ctx, rulesets+"/phases/"+phase+"/entrypoint", &set)
	if notFound(err) {
		return c.change(ctx, what, http.MethodPost, rulesets,
			object{"name": "default", "kind": "zone", "phase": phase, "rules": []any{full}}, nil)
	}
	if err != nil {
		return err
	}
	rules, _ := set["rules"].([]any)
	path := rulesets + "/" + str(set, "id") + "/rules"
	for _, r := range rules {
		have, _ := r.(object)
		same := object{}
		for k, v := range have {
			same[k] = v
		}
		same["expression"] = strings.Trim(str(have, "expression"), "() ")
		if holds(same, rule) {
			return nil
		}
	}
	for _, r := range rules {
		if have, _ := r.(object); str(have, "ref") == ref {
			return c.change(ctx, what, http.MethodPatch, path+"/"+str(have, "id"), full, nil)
		}
	}
	return c.change(ctx, what, http.MethodPost, path, full, nil)
}
