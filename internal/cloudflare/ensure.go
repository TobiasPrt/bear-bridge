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

func (c *Client) brand() string {
	if c.Name == "" {
		return "bear-bridge"
	}
	return c.Name
}

func (c *Client) name(host string) string { return c.brand() + " " + host }

// Zone is a domain at Cloudflare.
type Zone struct{ ID, Name, AccountID string }

// Zones returns the active domains of an account.
func (c *Client) Zones(ctx context.Context, account string) ([]Zone, error) {
	all, err := c.list(ctx, "/zones", url.Values{"account.id": {account}, "status": {"active"}})
	if err != nil {
		return nil, err
	}
	zones := []Zone{}
	for _, z := range all {
		owner, _ := z["account"].(object)
		if str(z, "status") == "active" && str(owner, "id") == account {
			zones = append(zones, Zone{str(z, "id"), str(z, "name"), account})
		}
	}
	return zones, nil
}

// Account is a Cloudflare account that the login can use.
type Account struct{ ID, Name string }

// Accounts returns the accounts of the login.
func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	all, err := c.list(ctx, "/accounts", nil)
	accounts := []Account{}
	for _, a := range all {
		accounts = append(accounts, Account{str(a, "id"), str(a, "name")})
	}
	if err == nil && len(accounts) > 0 {
		return accounts, nil
	}
	// Some logins may list only what the person is a member of.
	members, second := c.list(ctx, "/memberships", url.Values{"status": {"accepted"}})
	if second != nil {
		return accounts, err
	}
	for _, m := range members {
		if a, _ := m["account"].(object); str(a, "id") != "" {
			accounts = append(accounts, Account{str(a, "id"), str(a, "name")})
		}
	}
	return accounts, nil
}

// Email returns the address of the person who signed in, or nothing.
func (c *Client) Email(ctx context.Context) string {
	var user object
	if c.get(ctx, "/user", &user) != nil {
		return ""
	}
	return str(user, "email")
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

// LoginLogo is the logo on the login page. It also tells our design of the page
// from one that the owner made.
const LoginLogo = "https://raw.githubusercontent.com/TobiasPrt/bear-bridge/main/docs/assets/login-logo.png"

var loginDesign = object{
	"logo_path": LoginLogo, "background_color": "#ffffff", "text_color": "#232020",
	"header_text": "Your Bear notes", "footer_text": "Made by Tobias",
}

// EnsureLoginDesign gives the login page the look of bear-bridge. The page is
// the same for the whole account, so a design of the owner stays.
func (c *Client) EnsureLoginDesign(ctx context.Context, account string) error {
	org, design, err := c.loginDesign(ctx, account)
	if err != nil || holds(design, loginDesign) {
		return err
	}
	if str(design, "logo_path") != LoginLogo {
		for _, v := range design {
			if v != nil && v != "" {
				return nil
			}
		}
	}
	return c.setLoginDesign(ctx, account, org, loginDesign)
}

// RemoveLoginDesign takes our look away again, when no application is left that
// shows the login page.
func (c *Client) RemoveLoginDesign(ctx context.Context, account string) error {
	org, design, err := c.loginDesign(ctx, account)
	if err != nil || str(design, "logo_path") != LoginLogo {
		return err
	}
	apps, err := c.list(ctx, "/accounts/"+account+"/access/apps", nil)
	if err != nil || len(apps) > 0 {
		return err
	}
	empty := object{}
	for k := range loginDesign {
		empty[k] = ""
	}
	return c.setLoginDesign(ctx, account, org, empty)
}

func (c *Client) loginDesign(ctx context.Context, account string) (org, design object, err error) {
	err = c.get(ctx, "/accounts/"+account+"/access/organizations", &org)
	design, _ = org["login_design"].(object)
	return org, design, err
}

// setLoginDesign sends the other settings of the organization along as they are:
// Cloudflare replaces all of them.
// https://developers.cloudflare.com/cloudflare-one/access-controls/access-settings/independent-mfa/
func (c *Client) setLoginDesign(ctx context.Context, account string, org, design object) error {
	body := object{}
	for k, v := range org {
		body[k] = v
	}
	delete(body, "created_at")
	delete(body, "updated_at")
	body["login_design"] = design
	return c.change(ctx, "the look of the login page", http.MethodPut, "/accounts/"+account+"/access/organizations", body, nil)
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
	// The one with the right name wins over the known one: an address must not
	// have two.
	var have object
	for _, app := range all {
		if named := str(app, "name") == c.name(host); named || str(app, "id") == knownID && knownID != "" {
			if named || have == nil {
				have = app
			}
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
		"name": c.name(host), "type": "self_hosted", "domain": host,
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
		object{"name": c.name(tokenName), "duration": "8760h"}, &t)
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

// EnsureTunnel creates the tunnel. It gets no address of its own: only the
// front door reaches the Mac through it.
func (c *Client) EnsureTunnel(ctx context.Context, account, host, knownID string) (string, error) {
	path := "/accounts/" + account + "/cfd_tunnel"
	have, err := c.findTunnel(ctx, account, host, knownID)
	if err != nil {
		return "", err
	}
	if id := str(have, "id"); id != "" {
		if str(have, "name") == c.name(host) {
			return id, nil
		}
		return id, c.change(ctx, "the tunnel's name", http.MethodPatch, path+"/"+id, object{"name": c.name(host)}, nil)
	}
	var made object
	if err := c.change(ctx, "the tunnel", http.MethodPost, path, object{"name": c.name(host), "config_src": "cloudflare"}, &made); err != nil {
		return "", err
	}
	if str(made, "id") == "" {
		return "", errors.New("Cloudflare returned a tunnel without id")
	}
	return str(made, "id"), nil
}

func (c *Client) findTunnel(ctx context.Context, account, host, knownID string) (object, error) {
	all, err := c.list(ctx, "/accounts/"+account+"/cfd_tunnel", url.Values{"is_deleted": {"false"}})
	if err != nil {
		return nil, err
	}
	var named object
	for _, t := range all {
		if knownID != "" && str(t, "id") == knownID {
			return t, nil
		}
		if str(t, "name") == c.name(host) && named == nil {
			named = t
		}
	}
	return named, nil
}

// Up to version 0.2.1 the address led straight into the tunnel. The next three
// functions are for that.

// TunnelIsPublic says whether the tunnel itself answers an address.
func (c *Client) TunnelIsPublic(ctx context.Context, account, tunnel string) (bool, error) {
	var have object
	err := c.get(ctx, "/accounts/"+account+"/cfd_tunnel/"+tunnel+"/configurations", &have)
	if err != nil {
		if notFound(err) {
			err = nil
		}
		return false, err
	}
	config, _ := have["config"].(object)
	rules, _ := config["ingress"].([]any)
	for _, r := range rules {
		if o, _ := r.(object); str(o, "hostname") != "" {
			return true, nil
		}
	}
	return false, nil
}

// PointTunnel lets the tunnel answer the address itself, as before 1.0.
func (c *Client) PointTunnel(ctx context.Context, account, tunnel, host, origin string) error {
	return c.setIngress(ctx, account, tunnel, []any{
		object{"hostname": host, "service": origin},
		object{"service": "http_status:404"},
	})
}

// CloseTunnel takes the address away from the tunnel.
func (c *Client) CloseTunnel(ctx context.Context, account, tunnel string) error {
	return c.setIngress(ctx, account, tunnel, []any{object{"service": "http_status:404"}})
}

func (c *Client) setIngress(ctx context.Context, account, tunnel string, ingress []any) error {
	path := "/accounts/" + account + "/cfd_tunnel/" + tunnel + "/configurations"
	want := object{"ingress": ingress}
	var have object
	if err := c.get(ctx, path, &have); err != nil && !notFound(err) {
		return err
	}
	if holds(have["config"], want) {
		return nil
	}
	return c.change(ctx, "the tunnel's target", http.MethodPut, path, object{"config": want}, nil)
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

// EnsureNoIndex adds one rule that keeps the host name out of search engines,
// also on Cloudflare's own login pages. Other rules stay as they are.
func (c *Client) EnsureNoIndex(ctx context.Context, zone, host string) error {
	const what = "the rule that keeps the address out of search engines"
	rule := object{
		"expression": fmt.Sprintf("http.host eq %q", host), "action": "rewrite", "enabled": true,
		"action_parameters": object{"headers": object{"X-Robots-Tag": object{"operation": "set", "value": "noindex, nofollow"}}},
	}
	ref := c.noIndexRef(host)
	full := merge(rule, object{"ref": ref, "description": c.brand() + ": keep " + host + " out of search engines"})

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

func (c *Client) noIndexRef(host string) string {
	return strings.NewReplacer(".", "_", "-", "_").Replace(c.brand() + "_noindex_" + host)
}
