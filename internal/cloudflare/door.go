package cloudflare

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// The front door is a Worker. It is the only way to the Mac: it reaches the
// bridge through a VPC service, which points into the tunnel. Its address is
// either a free one below workers.dev or one on a domain of the owner.

const (
	freeDomain = ".workers.dev"
	module     = "worker.js"
	binding    = "MAC" // as worker.js calls it
	// compatibility fixes how Cloudflare runs the Worker.
	compatibility = "2026-12-01"
)

// Door is the front door of one address.
type Door struct {
	Account string
	Zone    string // empty for a free address
	Host    string
	Script  string // name of the Worker
}

// IsFree says whether an address is a free one below workers.dev.
func IsFree(host string) bool { return strings.HasSuffix(host, freeDomain) }

// FreeHost is the free address of a Worker.
func FreeHost(word, subdomain string) string { return word + "." + subdomain + freeDomain }

// SplitFree is the reverse of FreeHost.
func SplitFree(host string) (word, subdomain string) {
	word, subdomain, _ = strings.Cut(strings.TrimSuffix(host, freeDomain), ".")
	return word, subdomain
}

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// IsLabel says whether s can be one part of an address.
func IsLabel(s string) bool { return label.MatchString(s) }

// DoorOf returns the front door of an address.
func (c *Client) DoorOf(account, zone, host string) Door {
	d := Door{Account: account, Zone: zone, Host: host}
	if IsFree(host) {
		d.Zone = ""
		d.Script, _ = SplitFree(host)
	} else {
		d.Script = c.slug(host)
	}
	return d
}

// slug is a name for host where only letters, digits and hyphens are allowed.
func (c *Client) slug(host string) string {
	s := c.brand() + "-" + strings.ReplaceAll(host, ".", "-")
	if len(s) > 63 {
		sum := sha256.Sum256([]byte(host))
		s = s[:54] + "-" + hex.EncodeToString(sum[:4])
	}
	return s
}

// Subdomain returns the account's name below workers.dev, or nothing.
func (c *Client) Subdomain(ctx context.Context, account string) (string, error) {
	var have object
	err := c.get(ctx, "/accounts/"+account+"/workers/subdomain", &have)
	if notFound(err) || code(err) == 10007 {
		return "", nil
	}
	return str(have, "subdomain"), err
}

// ErrNameTaken means that another Cloudflare account has the name.
var ErrNameTaken = errors.New("that name is taken")

// What Cloudflare answers about a name below workers.dev.
const (
	codeNameTaken = 10031 // with status 403, which is no lack of a permission
	codeNameFree  = 10032
)

// SubdomainFree asks whether a name below workers.dev can still be had. known
// is false when Cloudflare does not say; creating the name then decides.
func (c *Client) SubdomainFree(ctx context.Context, account, name string) (free, known bool) {
	err := c.get(ctx, "/accounts/"+account+"/workers/subdomains/"+url.PathEscape(name), nil)
	free = notFound(err) && code(err) == codeNameFree
	return free, free || code(err) == codeNameTaken
}

// CreateSubdomain gives the account a name below workers.dev. It never changes
// one that is there, because that would change the address of every Worker.
func (c *Client) CreateSubdomain(ctx context.Context, account, name string) error {
	have, err := c.Subdomain(ctx, account)
	if err != nil || have == name {
		return err
	}
	if have != "" {
		return fmt.Errorf("the account has the name %q already", have)
	}
	err = c.change(ctx, "the name below workers.dev", http.MethodPut, "/accounts/"+account+"/workers/subdomain", object{"subdomain": name}, nil)
	if code(err) == codeNameTaken {
		return ErrNameTaken
	}
	var e *Error
	if errors.As(err, &e) && !Forbidden(err) && e.Status < 500 && e.Status != http.StatusTooManyRequests {
		return ErrNameTaken
	}
	return err
}

// EnsureService creates the private way from the Worker into the tunnel.
func (c *Client) EnsureService(ctx context.Context, account, host, knownID, tunnel string, port int) (string, error) {
	path := "/accounts/" + account + "/connectivity/directory/services"
	have, err := c.findService(ctx, account, host, knownID)
	if err != nil {
		return "", err
	}
	want := object{
		"name": c.slug(host), "type": "http", "http_port": float64(port),
		"host": object{"ipv4": "127.0.0.1", "network": object{"tunnel_id": tunnel}},
	}
	id := str(have, "service_id")
	got := object{}
	switch {
	case id == "":
		err = c.change(ctx, "the private line", http.MethodPost, path, want, &got)
		if id = str(got, "service_id"); err == nil && id == "" {
			err = errors.New("Cloudflare returned a VPC service without id")
		}
	case !holds(have, want):
		err = c.change(ctx, "the private line", http.MethodPut, path+"/"+id, want, nil)
	}
	return id, err
}

func (c *Client) findService(ctx context.Context, account, host, knownID string) (object, error) {
	all, err := c.list(ctx, "/accounts/"+account+"/connectivity/directory/services", nil)
	if err != nil {
		return nil, err
	}
	var named object
	for _, s := range all {
		if knownID != "" && str(s, "service_id") == knownID {
			return s, nil
		}
		if str(s, "name") == c.slug(host) {
			named = s
		}
	}
	return named, nil
}

// script returns the Worker and whether bear-bridge made it. service is the
// VPC service of this installation, when it is known.
func (c *Client) script(ctx context.Context, d Door, service string) (have object, ours bool, err error) {
	all, err := c.list(ctx, "/accounts/"+d.Account+"/workers/scripts", nil)
	if err != nil {
		return nil, false, err
	}
	for _, s := range all {
		if str(s, "id") == d.Script {
			have = s
		}
	}
	if have == nil {
		return nil, false, nil
	}
	if tags, _ := have["tags"].([]any); contains(tags, c.brand()) {
		return have, true, nil
	}
	ours, err = c.bound(ctx, d, service)
	return have, ours, err
}

// bound says whether the Worker leads to the VPC service.
func (c *Client) bound(ctx context.Context, d Door, service string) (bool, error) {
	if service == "" {
		return false, nil
	}
	var settings object
	if err := c.get(ctx, "/accounts/"+d.Account+"/workers/scripts/"+d.Script+"/settings", &settings); err != nil {
		return false, err
	}
	bindings, _ := settings["bindings"].([]any)
	return slices.ContainsFunc(bindings, func(b any) bool {
		return holds(b, object{"type": "vpc_service", "name": binding, "service_id": service})
	}), nil
}

func (c *Client) scriptConflict(d Door) error {
	return &Conflict{fmt.Sprintf("the Worker %q", d.Script)}
}

// EnsureWorker uploads the front door. It has no address yet: OpenDoor gives
// it one.
func (c *Client) EnsureWorker(ctx context.Context, d Door, service, source string) error {
	have, ours, err := c.script(ctx, d, service)
	if err != nil {
		return err
	}
	if have != nil && !ours {
		return c.scriptConflict(d)
	}
	sum := sha256.Sum256([]byte(source + compatibility))
	mark := "code-" + hex.EncodeToString(sum[:6])
	leads := false
	if have != nil {
		if leads, err = c.bound(ctx, d, service); err != nil {
			return err
		}
		if tags, _ := have["tags"].([]any); leads && contains(tags, mark) {
			return nil
		}
	}
	// Cloudflare may give a new Worker an address at once. So it leads nowhere
	// until its addresses are off.
	if have == nil {
		if err := c.upload(ctx, d, "", source, c.brand()); err != nil {
			return err
		}
	}
	if !leads {
		if err := c.setFreeAddress(ctx, d, false); err != nil {
			return err
		}
	}
	return c.upload(ctx, d, service, source, c.brand(), mark)
}

func (c *Client) upload(ctx context.Context, d Door, service, source string, tags ...string) error {
	if c.ReadOnly {
		return &NeedsSetup{"the front door"}
	}
	bindings := []any{}
	if service != "" {
		bindings = append(bindings, object{"type": "vpc_service", "name": binding, "service_id": service})
	}
	metadata, err := json.Marshal(object{
		"main_module": module, "compatibility_date": compatibility, "bindings": bindings, "tags": tags,
	})
	if err != nil {
		return err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, p := range []struct{ disposition, kind, data string }{
		{`form-data; name="metadata"`, "application/json", string(metadata)},
		{`form-data; name="` + module + `"; filename="` + module + `"`, "application/javascript+module", source},
	} {
		w, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {p.disposition}, "Content-Type": {p.kind}})
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(p.data)); err != nil {
			return err
		}
	}
	if err := form.Close(); err != nil {
		return err
	}
	_, err = c.send(ctx, http.MethodPut, "/accounts/"+d.Account+"/workers/scripts/"+d.Script, form.FormDataContentType(), &body, nil)
	if err == nil {
		c.Changes++
	}
	return err
}

// setFreeAddress switches the address below workers.dev on or off. Preview
// addresses are always off, because the login does not cover them.
func (c *Client) setFreeAddress(ctx context.Context, d Door, on bool) error {
	path := "/accounts/" + d.Account + "/workers/scripts/" + d.Script + "/subdomain"
	want := object{"enabled": on, "previews_enabled": false}
	var have object
	if err := c.get(ctx, path, &have); err != nil {
		return err
	}
	if holds(have, want) {
		return nil
	}
	return c.change(ctx, "the address of the front door", http.MethodPost, path, want, nil)
}

// CheckDoor looks whether something else has the address. It changes nothing.
func (c *Client) CheckDoor(ctx context.Context, d Door, knownApp, service string) error {
	look := *c
	look.ReadOnly = true
	checks := []func() error{
		func() error { _, _, err := look.EnsureApp(ctx, d.Account, d.Host, knownApp, "", 1); return err },
		func() error {
			have, ours, err := look.script(ctx, d, service)
			if err == nil && have != nil && !ours {
				err = look.scriptConflict(d)
			}
			return err
		},
	}
	if d.Zone != "" {
		checks = append(checks,
			func() error { return look.ensureRoute(ctx, d) },
			func() error { return look.ensureDNS(ctx, d, "") })
	}
	for _, check := range checks {
		var missing *NeedsSetup
		if err := check(); err != nil && !errors.As(err, &missing) {
			return err
		}
	}
	return nil
}

// IsEarlier says whether an older installation has the address: bear-bridge
// made its login, but this Mac does not know it.
func (c *Client) IsEarlier(ctx context.Context, account, host, knownApp string) (bool, error) {
	all, err := c.list(ctx, "/accounts/"+account+"/access/apps", nil)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(all, func(a object) bool {
		return str(a, "name") == c.name(host) && str(a, "id") != knownApp
	}), nil
}

// OpenDoor makes the front door reachable. Call it last: the login has to be
// there before. tunnel is only for a DNS record from before version 1.0.
func (c *Client) OpenDoor(ctx context.Context, d Door, tunnel string) error {
	if d.Zone == "" {
		return c.setFreeAddress(ctx, d, true)
	}
	// On an own domain the address below workers.dev would have no login.
	if err := c.setFreeAddress(ctx, d, false); err != nil {
		return err
	}
	if err := c.EnsureNoIndex(ctx, d.Zone, d.Host); err != nil {
		return err
	}
	if err := c.ensureDNS(ctx, d, tunnel); err != nil {
		return err
	}
	return c.ensureRoute(ctx, d)
}

// nowhere is the address that Cloudflare documents for names without a server:
// the Worker answers before anything is sent there.
const nowhere = "100::"

func (c *Client) ensureDNS(ctx context.Context, d Door, tunnel string) error {
	path := "/zones/" + d.Zone + "/dns_records"
	all, err := c.list(ctx, path, url.Values{"name": {d.Host}})
	if err != nil {
		return err
	}
	for _, r := range all {
		kind := str(r, "type")
		if !strings.EqualFold(str(r, "name"), d.Host) || kind != "A" && kind != "AAAA" && kind != "CNAME" {
			continue
		}
		if str(r, "comment") != c.brand() && (tunnel == "" || str(r, "content") != tunnel+".cfargotunnel.com") {
			return &Conflict{"a DNS record (" + kind + ")"}
		}
		if r["proxied"] == true {
			return nil
		}
		return c.change(ctx, "the DNS record", http.MethodPatch, path+"/"+str(r, "id"), object{"proxied": true}, nil)
	}
	return c.change(ctx, "the DNS record", http.MethodPost, path,
		object{"type": "AAAA", "name": d.Host, "content": nowhere, "proxied": true, "ttl": 1, "comment": c.brand()}, nil)
}

func (c *Client) ensureRoute(ctx context.Context, d Door) error {
	path := "/zones/" + d.Zone + "/workers/routes"
	all, err := c.list(ctx, path, nil)
	if err != nil {
		return err
	}
	found := false
	for _, r := range all {
		if hostOf(strings.TrimPrefix(str(r, "pattern"), "http://")) != d.Host {
			continue
		}
		if str(r, "script") != d.Script {
			return &Conflict{fmt.Sprintf("the Worker route %q", str(r, "pattern"))}
		}
		found = found || str(r, "pattern") == d.Host+"/*"
	}
	if found {
		return nil
	}
	return c.change(ctx, "the address of the front door", http.MethodPost, path, object{"pattern": d.Host + "/*", "script": d.Script}, nil)
}

// RemoveRoute takes the front door away from the address, but leaves the
// address: one from before version 1.0 then leads into the tunnel again.
func (c *Client) RemoveRoute(ctx context.Context, d Door) error {
	path := "/zones/" + d.Zone + "/workers/routes"
	all, err := c.list(ctx, path, nil)
	if err != nil {
		return err
	}
	for _, r := range all {
		if str(r, "script") == d.Script {
			if err := c.delete(ctx, "the address of the front door", path+"/"+str(r, "id")); err != nil {
				return err
			}
		}
	}
	return nil
}

// CloseDoor takes the address offline and removes what belongs to it. What
// bear-bridge did not make stays.
func (c *Client) CloseDoor(ctx context.Context, d Door, service, tunnel string) error {
	if d.Zone != "" {
		// The name goes first: without it, nothing can be reached.
		path := "/zones/" + d.Zone + "/dns_records"
		all, err := c.list(ctx, path, url.Values{"name": {d.Host}})
		if err != nil {
			return err
		}
		for _, r := range all {
			if str(r, "name") == d.Host && (str(r, "comment") == c.brand() || tunnel != "" && str(r, "content") == tunnel+".cfargotunnel.com") {
				if err := c.delete(ctx, "the DNS record", path+"/"+str(r, "id")); err != nil {
					return err
				}
			}
		}
		if err := c.RemoveRoute(ctx, d); err != nil {
			return err
		}
		if err := c.removeNoIndex(ctx, d); err != nil {
			return err
		}
	}
	have, ours, err := c.script(ctx, d, service)
	if err != nil || have == nil || !ours {
		return err
	}
	if err := c.setFreeAddress(ctx, d, false); err != nil {
		return err
	}
	return c.delete(ctx, "the front door", "/accounts/"+d.Account+"/workers/scripts/"+d.Script)
}

func (c *Client) removeNoIndex(ctx context.Context, d Door) error {
	rulesets := "/zones/" + d.Zone + "/rulesets"
	var set object
	if err := c.get(ctx, rulesets+"/phases/"+phase+"/entrypoint", &set); err != nil {
		if notFound(err) {
			err = nil
		}
		return err
	}
	rules, _ := set["rules"].([]any)
	for _, r := range rules {
		if have, _ := r.(object); str(have, "ref") == c.noIndexRef(d.Host) {
			return c.delete(ctx, "the rule for search engines", rulesets+"/"+str(set, "id")+"/rules/"+str(have, "id"))
		}
	}
	return nil
}

// delete deletes something. What is gone already is fine.
func (c *Client) delete(ctx context.Context, what, path string) error {
	err := c.change(ctx, what, http.MethodDelete, path, nil, nil)
	if notFound(err) {
		return nil
	}
	return err
}

// RemoveService removes the private way from the Worker into the tunnel.
func (c *Client) RemoveService(ctx context.Context, account, host, knownID string) error {
	have, err := c.findService(ctx, account, host, knownID)
	if err != nil || have == nil {
		return err
	}
	return c.delete(ctx, "the private line", "/accounts/"+account+"/connectivity/directory/services/"+str(have, "service_id"))
}

// RemoveTunnel removes the tunnel. cloudflared must have stopped.
func (c *Client) RemoveTunnel(ctx context.Context, account, host, knownID string) error {
	have, err := c.findTunnel(ctx, account, host, knownID)
	if err != nil || have == nil {
		return err
	}
	path := "/accounts/" + account + "/cfd_tunnel/" + str(have, "id")
	if err := c.delete(ctx, "the tunnel's connections", path+"/connections"); err != nil {
		return err
	}
	return c.delete(ctx, "the tunnel", path)
}

// RemoveApp removes the login. Call it only when the address is offline.
func (c *Client) RemoveApp(ctx context.Context, account, host, knownID string) error {
	path := "/accounts/" + account + "/access/apps"
	all, err := c.list(ctx, path, nil)
	if err != nil {
		return err
	}
	for _, a := range all {
		if knownID != "" && str(a, "id") == knownID || str(a, "name") == c.name(host) {
			if err := c.delete(ctx, "the Access application", path+"/"+str(a, "id")); err != nil {
				return err
			}
		}
	}
	return nil
}

// StartTest creates a login for setup itself, to try the whole way to the Mac.
// The bridge does not know this login and refuses it, so it opens no note. It
// ends by itself after an hour, and EndTest removes it.
func (c *Client) StartTest(ctx context.Context, account, app, host string) (ServiceToken, error) {
	if err := c.EndTest(ctx, account, app, host); err != nil { // of a run that was cut off
		return ServiceToken{}, err
	}
	var t ServiceToken
	err := c.change(ctx, "the test login", http.MethodPost, "/accounts/"+account+"/access/service_tokens",
		object{"name": c.name(host) + testName, "duration": "1h"}, &t)
	if err != nil {
		return t, err
	}
	all, err := c.policies(ctx, account, app)
	if err != nil {
		return t, err
	}
	want := object{"decision": "non_identity", "include": []any{object{"service_token": object{"token_id": t.ID}}}}
	return t, c.ensurePolicy(ctx, account, app, all, testPolicy, want)
}

const (
	testName   = " setup test"
	testPolicy = "bear-bridge: setup test"
)

// EndTest removes what StartTest created.
func (c *Client) EndTest(ctx context.Context, account, app, host string) error {
	all, err := c.policies(ctx, account, app)
	if err != nil && !notFound(err) {
		return err
	}
	for _, p := range all {
		if str(p, "name") == testPolicy {
			if err := c.delete(ctx, "the policy", "/accounts/"+account+"/access/apps/"+app+"/policies/"+str(p, "id")); err != nil {
				return err
			}
		}
	}
	tokens, err := c.list(ctx, "/accounts/"+account+"/access/service_tokens", nil)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if str(t, "name") == c.name(host)+testName {
			if err := c.DeleteToken(ctx, account, str(t, "id")); err != nil {
				return err
			}
		}
	}
	return nil
}
