package setup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear/beartest"
	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/ui"
)

func TestMain(m *testing.M) {
	beartest.Main()
	os.Exit(m.Run())
}

const (
	host  = "bear.example.com"
	email = "owner@example.com"
)

// fixture is a Mac with a fake Bear, a fake Cloudflare and a fake launchd.
type fixture struct {
	t       *testing.T
	env     *Env
	api     *cftest.API
	bear    *beartest.Fake
	out     *bytes.Buffer
	ran     []string
	loaded  map[string]bool
	noBear  bool // Bear is not running
	opened  []string
	running string            // version of the running bridge
	foreign map[string]bool   // addresses that another program holds
	ports   map[string]string // the address that each job was started with

	stopTakes time.Duration            // how long a job needs to stop
	stopping  map[string]time.Duration // what is left of it
	broken    map[string]bool          // jobs that launchd never starts
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, api: cftest.New(t), bear: beartest.New(t), out: &bytes.Buffer{}, loaded: map[string]bool{}, running: "1.2.3",
		foreign: map[string]bool{}, ports: map[string]string{}, stopping: map[string]time.Duration{}, broken: map[string]bool{}}
	f.env = &Env{
		Dir: config.Dir(filepath.Join(t.TempDir(), "Application Support")), Version: "1.2.3", Guide: "# Agent guide\n\nTemplate.",
		UI: ui.Plain(f.out), OpenURL: func(u string) error { f.opened = append(f.opened, u); return nil },
		API: f.api.URL, HTTP: &http.Client{Transport: f, CheckRedirect: noRedirect},
		Run: f.run, Look: func(string) (string, error) { return "/opt/homebrew/bin/cloudflared", nil },
		InUse: func(addr string) bool { return f.holder(addr) != "" },
		Sleep: f.sleep, AgentsDir: filepath.Join(t.TempDir(), "LaunchAgents"), UID: 501,
		Bridge: "/opt/homebrew/opt/bear-bridge/bin/bear-bridge",
	}
	f.env.ReadSecret = func() (string, error) { return readSecretLine(f.env.In) }
	// The config names the fake bearcli before setup runs.
	if err := f.env.Dir.Save(config.Config{BearCLI: f.bear.Path}); err != nil {
		t.Fatal(err)
	}
	return f
}

func readSecretLine(in *bufio.Reader) (string, error) {
	line, err := in.ReadString('\n')
	return strings.TrimSpace(line), err
}

// holder names who listens on an address. A job that finds its port taken
// stays loaded but does not listen.
func (f *fixture) holder(addr string) string {
	if f.foreign[addr] {
		return "another program"
	}
	for _, label := range []string{serverLabel, tunnelLabel} {
		if f.loaded[label] && f.ports[label] == addr {
			return label
		}
	}
	return ""
}

var (
	jobPIDs    = map[string]string{serverLabel: "101", tunnelLabel: "102"}
	metricsArg = regexp.MustCompile(`<string>--metrics</string>\s*<string>(.*)</string>`)
)

func (f *fixture) sleep(d time.Duration) {
	for label := range f.stopping {
		f.stopping[label] -= d
	}
}

func (f *fixture) run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{filepath.Base(name)}, args...), " ")
	f.ran = append(f.ran, line)
	failed := errors.New("exit status 1")
	switch {
	case strings.HasPrefix(line, "pgrep") && f.noBear:
		return nil, failed
	case strings.HasPrefix(line, "open -g"):
		f.noBear = false
	case strings.HasPrefix(line, "launchctl bootstrap"):
		label := strings.TrimSuffix(filepath.Base(args[2]), ".plist")
		if f.stopping[label] > 0 || f.broken[label] {
			return []byte("Bootstrap failed: 5: Input/output error\n"), failed
		}
		f.loaded[label] = true
		switch label {
		case serverLabel:
			f.ports[label] = f.config().Listen
		case tunnelLabel:
			plist, _ := os.ReadFile(args[2])
			f.ports[label] = string(metricsArg.FindSubmatch(plist)[1])
		}
	case strings.HasPrefix(line, "launchctl bootout"):
		label := filepath.Base(args[1])
		if f.loaded[label] {
			f.stopping[label] = f.stopTakes
		}
		delete(f.loaded, label)
	case strings.HasPrefix(line, "launchctl print"):
		label := filepath.Base(args[1])
		if !f.loaded[label] {
			return nil, failed
		}
		return []byte("state = running\n\tpid = " + jobPIDs[label] + "\n"), nil
	case strings.HasPrefix(line, "lsof"):
		label := f.holder("127.0.0.1" + strings.TrimPrefix(args[4], "-iTCP"))
		if label == "" || jobPIDs[label] != args[3] {
			return nil, failed
		}
	}
	return nil, nil
}

// RoundTrip is the internet as this Mac sees it.
func (f *fixture) RoundTrip(r *http.Request) (*http.Response, error) {
	if "http://"+r.URL.Host == f.api.URL {
		return http.DefaultTransport.RoundTrip(r)
	}
	h := http.Header{}
	answer := func(status int) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}
	switch f.holder(r.URL.Host) {
	case serverLabel:
		h.Set(bridge.VersionHeader, f.running)
		return answer(401)
	case tunnelLabel, "another program":
		return answer(200)
	}
	switch r.URL.Host {
	case cftest.Team:
		return answer(200)
	case host:
		var found bool
		f.api.Edit(func() {
			found = len(f.api.Records) > 0
			if f.api.Ruleset != nil {
				h.Set("X-Robots-Tag", "noindex, nofollow")
			}
			if len(f.api.Apps) > 0 {
				h.Set("WWW-Authenticate", `Bearer realm="OAuth"`)
			} else {
				h.Set(bridge.VersionHeader, f.running)
			}
		})
		if found {
			return answer(401)
		}
	}
	return nil, errors.New("connection refused")
}

// typist answers one line per question and shows it, like a terminal. The API
// token stays invisible.
type typist struct {
	lines []string
	out   io.Writer
}

func (p *typist) Read(b []byte) (int, error) {
	if len(p.lines) == 0 {
		return 0, io.EOF
	}
	line := p.lines[0] + "\n"
	p.lines = p.lines[1:]
	if line != cftest.Token+"\n" && line != "wrong-token\n" {
		io.WriteString(p.out, line)
	}
	return copy(b, line), nil
}

// answer feeds the dialog, one line per question.
func (f *fixture) answer(lines ...string) {
	f.out.Reset()
	f.env.In = bufio.NewReader(&typist{lines: lines, out: f.out})
}

// record saves the dialog as a user sees it, when BEAR_TRANSCRIPTS names a
// folder.
func (f *fixture) record(name string) {
	dir := os.Getenv("BEAR_TRANSCRIPTS")
	if dir == "" {
		return
	}
	text := strings.ReplaceAll(f.out.String(), string(f.env.Dir), "~/Library/Application Support/bear-bridge")
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		f.t.Error(err)
	}
}

func (f *fixture) setup(lines ...string) {
	f.t.Helper()
	f.answer(lines...)
	if err := f.env.Setup(f.t.Context()); err != nil {
		f.t.Fatalf("setup: %v\n%s", err, f.out)
	}
}

func (f *fixture) config() config.Config {
	f.t.Helper()
	c, err := f.env.Dir.Load()
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func (f *fixture) snapshot() string {
	var s string
	f.api.Edit(func() {
		data, _ := json.MarshalIndent([]any{f.api.IDPs, f.api.Apps, f.api.Policies, f.api.Tunnels, f.api.Configs, f.api.Records, f.api.Ruleset, f.api.Tokens}, "", " ")
		s = string(data)
	})
	return s
}

// shows fails when the output lacks one of the texts.
func (f *fixture) shows(want ...string) {
	f.t.Helper()
	for _, w := range want {
		if !strings.Contains(f.out.String(), w) {
			f.t.Errorf("output lacks %q:\n%s", w, f.out)
		}
	}
}

// showsPermissions looks for each permission on a line of its own, in columns.
func (f *fixture) showsPermissions(list []string) {
	f.t.Helper()
	var lines []string
	for line := range strings.Lines(f.out.String()) {
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	for _, p := range list {
		if !slices.Contains(lines, strings.ReplaceAll(p, " · ", " ")) {
			f.t.Errorf("output lacks the permission %q:\n%s", p, f.out)
		}
	}
}

func TestSetup(t *testing.T) {
	f := newFixture(t)
	f.api.Edit(func() { // the owner's own rule must survive
		f.api.Ruleset = map[string]any{"id": "ruleset-0", "rules": []any{map[string]any{"id": "rule-0", "ref": "mine", "expression": "true", "action": "rewrite"}}}
	})
	f.setup("", host, email, "", cftest.Token)
	f.record("setup-first-run.txt")
	f.shows("https://"+host+"/mcp", "Done.", "Days until you have to sign in again (such as 30 or 180) [30]")
	f.showsPermissions(SetupPermissions)

	var want map[string]any
	if err := json.Unmarshal([]byte(`{
		"name": "bear-bridge bear.example.com", "type": "self_hosted", "domain": "bear.example.com",
		"oauth_configuration": {"enabled": true,
			"dynamic_client_registration": {"enabled": true, "allow_any_on_localhost": true, "allow_any_on_loopback": true, "allowed_uris": [
				"https://claude.ai/api/mcp/auth_callback", "https://claude.com/api/mcp/auth_callback", "https://grok.com/connectors-oauth-exchange-code/",
				"https://chatgpt.com/connector_platform_oauth_redirect", "https://chatgpt.com/connector/oauth/*",
				"https://antigravity.google/oauth-callback", "https://antigravity.google.com/oauth/callback",
				"https://www.perplexity.ai/rest/connections/oauth_callback", "https://enterprise.perplexity.ai/rest/connections/oauth_callback",
				"https://www.cursor.com/agents/mcp/oauth/callback", "https://vscode.dev/redirect"]},
			"grant": {"session_duration": "720h", "access_token_lifetime": "15m"}}}`), &want); err != nil {
		t.Fatal(err)
	}
	c := f.config()
	f.api.Edit(func() {
		app := f.api.Apps[0]
		for k, v := range want {
			got, _ := json.Marshal(app[k])
			expected, _ := json.Marshal(v)
			if !bytes.Equal(got, expected) {
				t.Errorf("application %s:\n got %s\nwant %s", k, got, expected)
			}
		}
		policy, _ := json.Marshal(f.api.Policies[c.Cloudflare.AppID])
		if len(f.api.Policies[c.Cloudflare.AppID]) != 1 || !strings.Contains(string(policy), `"decision":"allow"`) || !strings.Contains(string(policy), `{"email":{"email":"owner@example.com"}}`) {
			t.Errorf("policies: %s", policy)
		}
		rec := f.api.Records[0]
		if rec["type"] != "CNAME" || rec["name"] != host || rec["content"] != c.Cloudflare.TunnelID+".cfargotunnel.com" || rec["proxied"] != true {
			t.Errorf("record: %v", rec)
		}
		ingress, _ := json.Marshal(f.api.Configs[c.Cloudflare.TunnelID])
		if !strings.Contains(string(ingress), `"service":"http://127.0.0.1:8377"`) || !strings.Contains(string(ingress), "http_status:404") {
			t.Errorf("tunnel: %s", ingress)
		}
		rules := f.api.Ruleset["rules"].([]any)
		mine, _ := json.Marshal(rules[0])
		added, _ := json.Marshal(rules[len(rules)-1])
		if len(rules) != 2 || string(mine) != `{"action":"rewrite","expression":"true","id":"rule-0","ref":"mine"}` ||
			!strings.Contains(string(added), `http.host eq \"bear.example.com\"`) || !strings.Contains(string(added), "noindex, nofollow") {
			t.Errorf("rules: %s, %s", mine, added)
		}
	})
	// The login is in place before the address exists.
	writes := f.api.Writes()
	if last := writes[len(writes)-1]; !strings.HasPrefix(last, "POST /zones/") || !strings.HasSuffix(last, "/dns_records") {
		t.Errorf("last change: %s", last)
	}

	if c.TeamDomain != "https://"+cftest.Team || c.Audience != "made-up-audience" || c.SessionDays != 30 ||
		!slices.Equal(c.AllowedEmails, []string{email}) || !slices.Equal(c.Excluded(), []string{"private"}) || c.Listen != config.DefaultListen {
		t.Errorf("config: %+v", c)
	}
	if got := f.bear.Get(c.GuideNoteID).Content; got != f.env.Guide {
		t.Errorf("guide note: %q", got)
	}
	if !slices.Equal(f.opened, []string{"https://dash.cloudflare.com/profile/api-tokens"}) {
		t.Errorf("opened %v", f.opened)
	}
	f.checkSecrets()
	f.checkAgents()
}

// checkSecrets looks for the API token and the tunnel key where they must not
// be.
func (f *fixture) checkSecrets() {
	f.t.Helper()
	for _, secret := range []string{cftest.Token, cftest.TunnelKey} {
		if strings.Contains(f.out.String(), secret) || strings.Contains(strings.Join(f.ran, "\n"), secret) {
			f.t.Errorf("%s was printed or passed as an argument", secret)
		}
	}
	for _, root := range []string{string(f.env.Dir), f.env.AgentsDir} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if bytes.Contains(data, []byte(cftest.Token)) || bytes.Contains(data, []byte(cftest.TunnelKey)) && path != f.env.Dir.TunnelToken() {
				f.t.Errorf("%s contains a secret", path)
			}
			return nil
		})
		if err != nil {
			f.t.Error(err)
		}
	}
	if data, err := os.ReadFile(f.env.Dir.TunnelToken()); err != nil || strings.TrimSpace(string(data)) != cftest.TunnelKey {
		f.t.Errorf("tunnel key file: %q %v", data, err)
	}
	if err := f.env.modes(); err != nil {
		f.t.Error(err)
	}
}

func (f *fixture) checkAgents() {
	f.t.Helper()
	for _, a := range agents {
		path := f.env.agentFile(a.label)
		if !f.loaded[a.label] {
			f.t.Errorf("%s is not loaded", a.label)
		}
		if out, err := exec.Command("/usr/bin/plutil", "-lint", path).CombinedOutput(); err != nil {
			f.t.Errorf("%s", out)
		}
		data, _ := os.ReadFile(path)
		if bytes.Contains(data, []byte("{{")) || !bytes.Contains(data, []byte("<string>"+a.label+"</string>")) {
			f.t.Errorf("%s: %s", path, data)
		}
	}
}

func TestSetupTwiceChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "180", cftest.Token)
	f.api.Writes()
	before, config1, notes := f.snapshot(), f.config(), len(f.bear.Notes())

	f.setup("", "", "", cftest.Token)
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("the second run changed: %v", w)
	}
	f.record("setup-second-run.txt")
	f.shows(`Note "Agent guide" is there`, "already right", "again (such as 30 or 180) [180]")
	if !strings.Contains(before, `"session_duration": "4320h"`) || f.snapshot() != before {
		t.Error("the 180 days were lost")
	}
	if a, b := mustJSON(config1), mustJSON(f.config()); a != b {
		t.Errorf("config changed:\n%s\n%s", a, b)
	}
	if got := len(f.bear.Notes()); got != notes {
		t.Errorf("%d notes, want %d", got, notes)
	}

	// Without the config file everything is found again, except the guide.
	if err := f.env.Dir.Save(config.Config{BearCLI: f.bear.Path}); err != nil {
		t.Fatal(err)
	}
	f.setup("", host, email, "180", cftest.Token)
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("without the config file it changed: %v", w)
	}
}

func TestGuideOutsideOnlyTags(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	c, notes := f.config(), len(f.bear.Notes())
	c.OnlyTags = []string{"agents"}
	if err := f.env.Dir.Save(c); err != nil {
		t.Fatal(err)
	}

	f.setup("", "", "", cftest.Token)
	f.shows(`Note "Agent guide" is there`)
	if got := f.config(); got.GuideNoteID != c.GuideNoteID || !slices.Equal(got.OnlyTags, c.OnlyTags) {
		t.Errorf("config: %+v", got)
	}
	if got := len(f.bear.Notes()); got != notes {
		t.Errorf("%d notes, want %d", got, notes)
	}
	f.out.Reset()
	if err := f.env.Doctor(t.Context(), false); err != nil {
		t.Errorf("doctor: %v\n%s", err, f.out)
	}
	f.shows("✓ The Agent guide")

	// exclude_tags still hides it.
	guide := f.bear.Get(c.GuideNoteID)
	guide.Content += " #private"
	f.bear.Put(guide)
	f.out.Reset()
	if err := f.env.Doctor(t.Context(), false); !errors.Is(err, ErrProblems) {
		t.Errorf("doctor with a hidden guide: %v", err)
	}
	f.shows("✗ The Agent guide")
}

func mustJSON(v any) string { data, _ := json.Marshal(v); return string(data) }

func TestSetupRepairs(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	f.api.Edit(func() {
		app := f.api.Apps[0]
		oauth := app["oauth_configuration"].(map[string]any)
		oauth["enabled"] = false
		registration := oauth["dynamic_client_registration"].(map[string]any)
		registration["allowed_uris"] = []any{"https://bot.example.com/callback"}
		app["logo_url"] = "https://example.com/logo.png"
		policy := f.api.Policies[app["id"].(string)][0]
		policy["include"] = append(policy["include"].([]any), map[string]any{"everyone": map[string]any{}})
		policy["require"] = []any{map[string]any{"geo": map[string]any{"country_code": "DE"}}}
		f.api.Records[0]["proxied"] = false
		f.api.Ruleset["rules"].([]any)[0].(map[string]any)["enabled"] = false
		f.api.Configs[f.api.Tunnels[0]["id"].(string)]["config"] = map[string]any{"ingress": []any{map[string]any{"service": "http://127.0.0.1:1"}}}
	})
	f.api.Writes()
	f.setup("", "", "", cftest.Token)
	if w := f.api.Writes(); len(w) != 5 {
		t.Errorf("repairs: %v", w)
	}
	f.api.Edit(func() {
		app := f.api.Apps[0]
		uris := app["oauth_configuration"].(map[string]any)["dynamic_client_registration"].(map[string]any)["allowed_uris"].([]any)
		if len(uris) != 1+len(cloudflare.RedirectURIs) || uris[0] != "https://bot.example.com/callback" || app["logo_url"] != "https://example.com/logo.png" {
			t.Errorf("the owner's own settings were lost: %v %v", uris, app["logo_url"])
		}
		if got := mustJSON(f.api.Policies[app["id"].(string)]); strings.Contains(got, "everyone") || !strings.Contains(got, "country_code") {
			t.Errorf("policy: %s", got)
		}
	})
	if strings.Contains(f.snapshot(), "127.0.0.1:1\"") {
		t.Error("the tunnel was not repaired")
	}
}

// Who installed an older version gets the new return addresses with the next
// run of setup. What the owner added stays, and nothing is listed twice.
func TestSetupAddsReturnAddresses(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	registration := func() map[string]any {
		return f.api.Apps[0]["oauth_configuration"].(map[string]any)["dynamic_client_registration"].(map[string]any)
	}
	old := []any{
		"https://claude.ai/api/mcp/auth_callback", "https://bot.example.com/callback",
		"https://claude.com/api/mcp/auth_callback", "https://grok.com/connectors-oauth-exchange-code/",
	}
	f.api.Edit(func() { registration()["allowed_uris"] = old })
	f.api.Writes()
	f.answer(cftest.Token)
	if err := f.env.Doctor(t.Context(), true); !errors.Is(err, ErrProblems) {
		t.Errorf("doctor does not see that addresses are missing: %v", err)
	}
	f.setup("", "", "", cftest.Token)
	if w := f.api.Writes(); len(w) != 1 {
		t.Errorf("writes: %v", w)
	}
	f.api.Edit(func() {
		uris := registration()["allowed_uris"].([]any)
		if len(uris) != 1+len(cloudflare.RedirectURIs) || !reflect.DeepEqual(uris[:len(old)], old) {
			t.Errorf("addresses: %v", uris)
		}
		for _, want := range cloudflare.RedirectURIs {
			if n := strings.Count(mustJSON(uris), mustJSON(want)); n != 1 {
				t.Errorf("%s is listed %d times", want, n)
			}
		}
	})
	f.setup("", "", "", cftest.Token)
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("a further run changes something: %v", w)
	}
}

var exitTimeOut = regexp.MustCompile(`<key>ExitTimeOut</key>\s*<integer>(\d+)</integer>`)

// launchd starts a job again only when the old one has ended, or when it ended
// it after the job's ExitTimeOut.
func TestRestartWaitsForTheLongestStop(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	longest := time.Duration(0)
	for _, label := range []string{serverLabel, tunnelLabel} { // the jobs that keep running
		data, err := os.ReadFile(f.env.agentFile(label))
		if err != nil {
			t.Fatal(err)
		}
		m := exitTimeOut.FindSubmatch(data)
		if m == nil {
			t.Fatalf("%s has no ExitTimeOut, so nobody knows how long its stop can take", label)
		}
		seconds, _ := strconv.Atoi(string(m[1]))
		longest = max(longest, time.Duration(seconds)*time.Second)
	}
	f.stopTakes = 2 * longest // launchd needs a moment itself, and the Mac can be busy
	f.answer()
	if err := f.env.Restart(t.Context()); err != nil {
		t.Errorf("restart: %v\n%s", err, f.out)
	}
	f.checkAgents()
	f.setup("", "", "", cftest.Token)
	f.checkAgents()
}

func TestRestartGoesOnAfterAFailure(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	started := func() (labels []string) {
		for _, line := range f.ran {
			if path, ok := strings.CutPrefix(line, "launchctl bootstrap gui/501 "); ok {
				if label := strings.TrimSuffix(filepath.Base(path), ".plist"); !slices.Contains(labels, label) {
					labels = append(labels, label)
				}
			}
		}
		return labels
	}
	all := []string{"bear-bridge.bear", serverLabel, tunnelLabel}

	f.broken[serverLabel], f.ran = true, nil
	f.answer()
	err := f.env.Restart(t.Context())
	if err == nil || !strings.Contains(err.Error(), serverLabel+" did not start") {
		t.Errorf("got %v", err)
	}
	if got := started(); !slices.Equal(got, all) || !f.loaded[tunnelLabel] {
		t.Errorf("started %v", got)
	}
	f.shows("Bootstrap failed: 5", "bear-bridge.tunnel restarted")

	f.ran = nil
	f.answer("", "", "", cftest.Token)
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), serverLabel) {
		t.Errorf("setup: %v", err)
	}
	if got := started(); !slices.Equal(got, all) {
		t.Errorf("setup started %v", got)
	}

	// Without all files there is nothing to restart, and nothing is stopped.
	if err := os.Remove(f.env.agentFile(tunnelLabel)); err != nil {
		t.Fatal(err)
	}
	f.ran = nil
	if err := f.env.Restart(t.Context()); err == nil || len(f.ran) != 0 {
		t.Errorf("got %v after %v", err, f.ran)
	}
}

// Only whole addresses of known hosts, and a wildcard only as the last part of
// a path: anything wider would let others receive a sign-in.
func TestReturnAddressesAreNarrow(t *testing.T) {
	for _, s := range cloudflare.RedirectURIs {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.Contains(u.Host, "*") {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if strings.HasSuffix(u.Host, "googleusercontent.com") {
			t.Errorf("%s: other developers can get addresses there", s)
		}
		path := strings.TrimSuffix(u.Path, "/*")
		if len(path) < 2 || strings.Contains(path, "*") {
			t.Errorf("%s is too wide", s)
		}
	}
}

func TestSetupLeavesForeignThingsAlone(t *testing.T) {
	f := newFixture(t)
	f.api.Edit(func() {
		f.api.Records = []map[string]any{{"id": "r0", "type": "A", "name": host, "content": "192.0.2.1"}}
		f.api.Apps = []map[string]any{{"id": "a0", "name": "Old thing", "domain": host + "/mcp"}}
	})
	f.answer("", host, email, "", cftest.Token) // and nothing more: the owner gives up
	if err := f.env.Setup(t.Context()); !errors.Is(err, ErrStopped) {
		t.Fatalf("got %v\n%s", err, f.out)
	}
	f.shows(`The Access application "Old thing" already uses ` + host)

	f.api.Edit(func() { f.api.Apps = nil })
	f.answer("", host, email, "", cftest.Token)
	if err := f.env.Setup(t.Context()); !errors.Is(err, ErrStopped) {
		t.Fatalf("got %v\n%s", err, f.out)
	}
	f.shows("A DNS record (A) already uses " + host)
	f.api.Edit(func() {
		if len(f.api.Records) != 1 || f.api.Records[0]["content"] != "192.0.2.1" {
			t.Errorf("records: %v", f.api.Records)
		}
		f.api.Records = nil
	})
	if f.loaded["bear-bridge.server"] {
		t.Error("installed although setup stopped")
	}
	f.setup("", host, email, "", cftest.Token) // goes on where it stopped
	f.api.Edit(func() {
		if len(f.api.Apps) != 1 || len(f.api.Tunnels) != 1 {
			t.Errorf("made twice: %v %v", f.api.Apps, f.api.Tunnels)
		}
	})
}

func TestSetupGuidesThroughProblems(t *testing.T) {
	f := newFixture(t)
	f.noBear = true
	f.api.Edit(func() { f.api.ZeroTrust = false })
	f.env.OpenURL = func(u string) error {
		if strings.Contains(u, "one.dash") {
			f.api.Edit(func() { f.api.ZeroTrust = true })
		}
		return nil
	}
	f.setup("", "https://bear.example.com", "example.com", host, "not an address", email, "0", "ten", "7", cftest.Token, "")
	f.record("setup-with-problems.txt")
	f.shows("such as bear.example.com", "That is not an email address", "Enter a number from 1 to 365", "Zero Trust is not switched on", "Zero Trust is on")
	if !slices.ContainsFunc(f.ran, func(s string) bool { return strings.HasPrefix(s, "open -g -j -a ") }) {
		t.Errorf("Bear was not started in the background: %v", f.ran)
	}
	if got := f.config().SessionDays; got != 7 {
		t.Errorf("session days: %d", got)
	}

	f = newFixture(t)
	f.answer("", host, email, "", "wrong-token")
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), "listed permissions") || strings.Contains(err.Error(), "wrong-token") {
		t.Errorf("wrong token: %v", err)
	}
	f.answer("", "bear.example.net", email, "", cftest.Token)
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), "add the domain") {
		t.Errorf("unknown domain: %v", err)
	}
	f.answer("", "a.b.example.com", email, "", cftest.Token)
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), "one level below") {
		t.Errorf("too deep: %v", err)
	}
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("changes: %v", w)
	}
}

func TestTokenAddAndRemove(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	f.answer("My Bot", "my-bot", cftest.Token)
	if err := f.env.TokenAdd(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	f.record("token-add.txt")
	f.shows("CF-Access-Client-Id\n    made-up-client-1.access\n", "CF-Access-Client-Secret\n    "+cftest.Secret+"\n", "https://"+host+"/mcp", "Use small letters")
	f.showsPermissions(TokenPermissions)
	if n := strings.Count(f.out.String(), cftest.Secret); n != 1 {
		t.Errorf("secret shown %d times", n)
	}
	c := f.config()
	if len(c.ServiceTokens) != 1 || c.ServiceTokens[0].Name != "my-bot" || c.ServiceTokens[0].ClientID != "made-up-client-1.access" || time.Until(c.ServiceTokens[0].Expires) < 364*24*time.Hour {
		t.Errorf("config: %+v", c.ServiceTokens)
	}
	if data, _ := os.ReadFile(f.env.Dir.Config()); bytes.Contains(data, []byte(cftest.Secret)) {
		t.Error("the secret is in the config")
	}
	f.api.Edit(func() {
		if f.api.Tokens[0]["duration"] != "8760h" {
			t.Errorf("token: %v", f.api.Tokens[0])
		}
		policy := mustJSON(f.api.Policies[c.Cloudflare.AppID][1])
		if !strings.Contains(policy, `"decision":"non_identity"`) || !strings.Contains(policy, `{"service_token":{"token_id":"`+f.api.Tokens[0]["id"].(string)+`"}}`) {
			t.Errorf("policy: %s", policy)
		}
	})
	f.answer("")
	if err := f.env.TokenAdd(t.Context(), "my-bot"); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("same name again: %v", err)
	}

	// Setup keeps the bot.
	f.api.Writes()
	f.setup("", "", "", cftest.Token)
	if w := f.api.Writes(); len(w) != 0 || len(f.config().ServiceTokens) != 1 {
		t.Errorf("setup after token add: %v", w)
	}

	f.answer(cftest.Token)
	if err := f.env.TokenRemove(t.Context(), "my-bot"); err != nil {
		t.Fatal(err)
	}
	f.api.Edit(func() {
		if len(f.api.Tokens) != 0 || len(f.api.Policies[c.Cloudflare.AppID]) != 1 {
			t.Errorf("left behind: %v %v", f.api.Tokens, f.api.Policies)
		}
	})
	if len(f.config().ServiceTokens) != 0 {
		t.Error("the bridge still lets the bot in")
	}
}

func TestTokenAddCleansUpAfterAFailure(t *testing.T) {
	f := newFixture(t)
	f.setup("", host, email, "", cftest.Token)
	f.api.Edit(func() { f.api.Fail["POST /policies"] = 403 })
	f.answer(cftest.Token)
	if err := f.env.TokenAdd(t.Context(), "my-bot"); err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(f.out.String(), cftest.Secret) {
		t.Error("the secret of a useless token was shown")
	}
	f.api.Edit(func() {
		if len(f.api.Tokens) != 0 {
			t.Errorf("token left behind: %v", f.api.Tokens)
		}
	})
	if len(f.config().ServiceTokens) != 0 {
		t.Error("config has the token")
	}
}

func TestDoctor(t *testing.T) {
	f := newFixture(t)
	f.answer()
	if err := f.env.Doctor(t.Context(), false); !errors.Is(err, ErrProblems) {
		t.Errorf("before setup: %v", err)
	}
	f.shows("✗ Settings", "bear-bridge setup")

	f.setup("", host, email, "", cftest.Token)
	f.answer(cftest.Token)
	if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
		t.Fatal(err)
	}
	f.api.Writes()
	f.answer(cftest.Token)
	if err := f.env.Doctor(t.Context(), true); err != nil {
		t.Errorf("healthy: %v\n%s", err, f.out)
	}
	f.record("doctor.txt")
	f.shows("Everything works", "stays off: publish_note, read_note_content.futureArg")

	for name, tt := range map[string]struct {
		breakIt func()
		want    string
	}{
		"Bear not running":    {func() { f.noBear = true }, "✗ Bear is running"},
		"job missing":         {func() { delete(f.loaded, "bear-bridge.tunnel") }, "✗ Background job: the tunnel"},
		"old version running": {func() { f.running = "1.0.0" }, "bear-bridge restart"},
		"readable secrets":    {func() { os.Chmod(f.env.Dir.TunnelToken(), 0o644) }, "✗ Secrets"},
		"guide in the trash":  {func() { n := f.bear.Get(f.config().GuideNoteID); n.Location = "trash"; f.bear.Put(n) }, "✗ The Agent guide"},
		"history damaged":     {func() { os.RemoveAll(filepath.Join(f.env.Dir.History(), ".git")) }, "✗ History"},
		"login switched off":  {func() { f.api.Edit(func() { f.api.Apps = nil }) }, "does not ask for a login"},
		"no noindex rule":     {func() { f.api.Edit(func() { f.api.Ruleset = nil }) }, "✗ Cloudflare: search engines"},
		"policy added": {func() {
			f.api.Edit(func() {
				p := f.api.Policies
				for k := range p {
					p[k] = append(p[k], map[string]any{"id": "x", "name": "Friends", "decision": "allow"})
				}
			})
		}, "Friends"},
		"token about to expire": {func() { c := f.config(); c.ServiceTokens[0].Expires = time.Now().Add(time.Hour); f.env.Dir.Save(c) }, "✗ Token my-bot"},
	} {
		t.Run(name, func(t *testing.T) {
			tt.breakIt()
			f.answer(cftest.Token)
			if err := f.env.Doctor(t.Context(), true); !errors.Is(err, ErrProblems) {
				t.Errorf("not noticed: %v", err)
			}
			if !strings.Contains(f.out.String(), tt.want) {
				t.Errorf("output lacks %q:\n%s", tt.want, f.out)
			}
		})
	}
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("doctor changed something: %v", w)
	}
}

func TestKeepBear(t *testing.T) {
	f := newFixture(t)
	c := config.Config{}
	if err := f.env.KeepBear(t.Context(), c); err != nil || len(f.ran) != 1 {
		t.Errorf("running already: %v %v", err, f.ran)
	}
	f.ran, f.noBear = nil, true
	if err := f.env.KeepBear(t.Context(), c); err != nil || f.ran[1] != "open -g -j -a /Applications/Bear.app" {
		t.Errorf("not running: %v %v", err, f.ran)
	}
}

func TestStablePath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "Cellar", "bear-bridge", "0.1.0", "bin", "bear-bridge")
	link := filepath.Join(root, "bin", "bear-bridge")
	for _, d := range []string{filepath.Dir(real), filepath.Dir(link)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(real, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if got, want := stablePath(link), filepath.Join(root, "opt", "bear-bridge", "bin", "bear-bridge"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
