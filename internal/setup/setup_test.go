package setup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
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
	"sync"
	"testing"
	"time"

	files "github.com/TobiasPrt/bear-bridge"
	"github.com/TobiasPrt/bear-bridge/internal/bear/beartest"
	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/history"
	"github.com/TobiasPrt/bear-bridge/internal/ui"
)

func TestMain(m *testing.M) {
	beartest.Main()
	os.Exit(m.Run())
}

const (
	host  = "bear.example.com"
	free  = "bear." + cftest.Subdomain + ".workers.dev"
	email = "owner@example.com"
)

// What is typed in a whole run of setup.
var (
	onOwnDomain   = []string{"", "2", "", "", ""} // sign in, own domain, "bear", email, days
	onFreeAddress = []string{"", "", "", "", ""}
	keepAll       = []string{"", "", "", ""} // sign in, address, email, days
	withToken     = []string{"2", cftest.Token, "2", "", "", ""}
)

// The labels of the background jobs.
const (
	serverLabel = "bear-bridge.server"
	tunnelLabel = "bear-bridge.tunnel"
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
	noBear  bool           // Bear is not running
	pages   sync.WaitGroup // that are still loading
	opened  []string
	running string            // version of the running bridge
	foreign map[string]bool   // addresses that another program holds
	ports   map[string]string // the address that each job was started with

	stopTakes time.Duration            // how long a job needs to stop
	stopping  map[string]time.Duration // what is left of it
	broken    map[string]bool          // jobs that launchd never starts
	noUDP     bool                     // the network lets no QUIC through
	sleeps    string                   // minutes until this Mac sleeps
	versions  map[string]string        // of the programs on this Mac
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, api: cftest.New(t), bear: beartest.New(t), out: &bytes.Buffer{}, loaded: map[string]bool{}, running: "1.2.3",
		foreign: map[string]bool{}, ports: map[string]string{}, stopping: map[string]time.Duration{}, broken: map[string]bool{}}
	f.env = &Env{
		Dir: config.Dir(filepath.Join(t.TempDir(), "Application Support")), Version: "1.2.3", Guide: "# Agent guide\n\nTemplate.",
		UI: ui.Plain(f.out), OpenURL: f.browse,
		API: f.api.URL, Dash: f.api.URL, HTTP: &http.Client{Transport: f, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		Instance: config.Instance{Name: config.DefaultName}, Worker: files.Worker,
		Run: f.run, Look: func(string) (string, error) { return "/opt/homebrew/bin/cloudflared", nil },
		InUse: func(addr string) bool { return f.holder(addr) != "" },
		Sleep: f.sleep, Home: t.TempDir(), AgentsDir: filepath.Join(t.TempDir(), "LaunchAgents"), UID: 501,
		Bridge: "/opt/homebrew/opt/bear-bridge/bin/bear-bridge", ReadSettings: true,
	}
	f.env.ReadSecret = func() (string, error) { return readSecretLine(f.env.In) }
	f.api.Origin, f.sleeps = f.mac, "0"
	f.prefers(bearPreferences, map[string]any{keyProduct: "made-up-product", keyUntil: time.Now().Add(time.Hour), keySynced: time.Now().Add(-time.Hour)})
	f.prefers(bearGroupPreferences, map[string]any{keyLock: false})
	// The config names the fake bearcli before setup runs.
	if err := f.env.Dir.Save(config.Config{BearCLI: f.bear.Path}); err != nil {
		t.Fatal(err)
	}
	return f
}

// prefers writes settings of Bear.
func (f *fixture) prefers(file string, values map[string]any) {
	f.t.Helper()
	file = filepath.Join(f.env.Home, file)
	var b strings.Builder
	b.WriteString("<plist version=\"1.0\"><dict><key>Lists</key><array><string>of no interest</string><true/></array>")
	for k, v := range values {
		b.WriteString("<key>" + k + "</key>")
		switch v := v.(type) {
		case bool:
			b.WriteString("<" + strconv.FormatBool(v) + "/>")
		case time.Time:
			b.WriteString("<date>" + v.UTC().Format(time.RFC3339) + "</date>")
		default:
			b.WriteString("<string>" + v.(string) + "</string>")
		}
	}
	b.WriteString("</dict></plist>")
	if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(b.String()), 0o600)); err != nil {
		f.t.Fatal(err)
	}
}

// browse is the browser of the owner, who clicks on Allow. The owner looks only
// at pages on this Mac here.
func (f *fixture) browse(u string) error {
	if !strings.HasPrefix(u, "http://localhost:") {
		f.opened = append(f.opened, u)
		return nil
	}
	res, err := http.Get(u)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	page, err := io.ReadAll(res.Body)
	f.opened = append(f.opened, "sign-in: "+string(regexp.MustCompile(`<h1>(.*)</h1>`).FindSubmatch(append(page, "<h1></h1>"...))[1]))
	return err
}

// mac is what Cloudflare reaches through the tunnel.
func (f *fixture) mac(port int, r *http.Request) (*http.Response, error) {
	if f.holder("127.0.0.1:"+strconv.Itoa(port)) != serverLabel || !f.tunnelUp() {
		return nil, errors.New("no connection")
	}
	status := 401
	if r.Header.Get("Cf-Access-Jwt-Assertion") != "" {
		status = 403
	}
	return &http.Response{StatusCode: status, Header: http.Header{bridge.VersionHeader: {f.running}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// tunnelUp says whether cloudflared reaches Cloudflare. Without QUIC it does
// only when it may use something else.
func (f *fixture) tunnelUp() bool {
	plist, _ := os.ReadFile(f.env.agentFile(tunnelJob))
	return f.loaded[tunnelLabel] && !(f.noUDP && bytes.Contains(plist, []byte("<string>quic</string>")))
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

func (f *fixture) run(ctx context.Context, name string, args ...string) ([]byte, error) {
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
			store := history.Store{Dir: f.env.Dir.History()} // as "bear-bridge serve" does
			if err := store.Init(ctx); err != nil {
				return nil, err
			}
			_, _ = store.Import(ctx)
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
	case strings.HasPrefix(line, "plutil"):
		return os.ReadFile(args[len(args)-1])
	case len(args) == 1 && args[0] == "version":
		if v := f.versions[name]; v != "" {
			return []byte(v + "\n"), nil
		}
		return nil, failed
	case strings.HasPrefix(line, "pmset"):
		return []byte("Battery Power:\n sleep                1\nAC Power:\n displaysleep         10\n sleep                " + f.sleeps + "\n"), nil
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
	case tunnelLabel:
		if !f.tunnelUp() {
			return answer(503)
		}
		return answer(200)
	case "another program":
		return answer(200)
	}
	return f.api.RoundTrip(r)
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
	f.closed()
}

// closed checks what has to be true after every command: no address led to the
// Mac without a login, and the access to Cloudflare was given back.
func (f *fixture) closed() {
	f.t.Helper()
	if n := f.api.Valid(); n != 0 {
		f.t.Errorf("%d sign-ins still work", n)
	}
	f.api.Edit(func() {
		if len(f.api.Exposed) != 0 {
			f.t.Errorf("open without a login: %v", f.api.Exposed)
		}
		for _, x := range f.api.Tokens {
			if strings.Contains(x["name"].(string), "setup test") {
				f.t.Errorf("the login of the test is left: %v", x)
			}
		}
	})
}

// wrote returns the changes, without the login that the test of the whole way
// makes and removes again.
func (f *fixture) wrote() []string {
	all := f.api.Writes()
	i := slices.IndexFunc(all, func(s string) bool {
		return strings.HasPrefix(s, "POST ") && strings.HasSuffix(s, "/access/service_tokens")
	})
	if n := len(all); i >= 0 && n >= i+4 && strings.HasPrefix(all[n-2], "DELETE ") && strings.HasPrefix(all[n-1], "DELETE ") {
		all = slices.Delete(all[:n-2], i, i+2)
	}
	return all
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
		data, _ := json.MarshalIndent([]any{f.api.IDPs, f.api.Apps, f.api.Policies, f.api.Tunnels, f.api.Configs, f.api.Records, f.api.Ruleset, f.api.Tokens, f.api.Scripts, f.api.Routes, f.api.Services}, "", " ")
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
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() { // the owner's own rule must survive
		f.api.Ruleset = map[string]any{"id": "ruleset-0", "rules": []any{map[string]any{"id": "rule-0", "ref": "mine", "expression": "true", "action": "rewrite"}}}
	})
	f.setup(onOwnDomain...)
	f.record("setup-first-run.txt")
	f.shows("https://"+host+"/mcp", "Done.", "Days until you have to sign in again (such as 30 or 180) [30]", "After the login, the address leads to this Mac")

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
		if got, want := mustJSON(f.api.Records[0]), `{"comment":"bear-bridge","content":"100::",`; len(f.api.Records) != 1 || !strings.HasPrefix(got, want) || !strings.Contains(got, `"name":"`+host+`","proxied":true`) {
			t.Errorf("record: %s", got)
		}
		if got := mustJSON(f.api.Services); !strings.Contains(got, `{"ipv4":"127.0.0.1","network":{"tunnel_id":"`+c.Cloudflare.TunnelID+`"}},"http_port":8377,`) {
			t.Errorf("private line: %s", got)
		}
		if got := mustJSON(f.api.Routes); !strings.Contains(got, `"pattern":"bear.example.com/*","script":"bear-bridge-bear-example-com"`) {
			t.Errorf("route: %s", got)
		}
		door := f.api.Scripts["bear-bridge-bear-example-com"]
		if len(f.api.Scripts) != 1 || door.Source != files.Worker || door.Enabled || door.Previews || !strings.Contains(mustJSON(door.Meta), `"service_id":"`+c.Cloudflare.ServiceID+`"`) {
			t.Errorf("front door: %+v", door)
		}
		if len(f.api.Configs) != 0 {
			t.Errorf("the tunnel has an address: %v", f.api.Configs)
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
	writes := f.wrote()
	if last := writes[len(writes)-1]; !strings.HasPrefix(last, "POST /zones/") || !strings.HasSuffix(last, "/workers/routes") {
		t.Errorf("last change: %s", last)
	}

	if c.TeamDomain != "https://"+cftest.Team || c.Audience != "made-up-audience" || c.SessionDays != 30 ||
		!slices.Equal(c.AllowedEmails, []string{email}) || !slices.Equal(c.Excluded(), []string{"private"}) || c.Listen != config.DefaultListen {
		t.Errorf("config: %+v", c)
	}
	if got := f.bear.Get(c.GuideNoteID).Content; got != f.env.Guide {
		t.Errorf("guide note: %q", got)
	}
	if !slices.Equal(f.opened, []string{"sign-in: You are signed in"}) {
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
		path := f.env.agentFile(a.job)
		if !f.loaded[f.env.label(a.job)] {
			f.t.Errorf("%s is not loaded", f.env.label(a.job))
		}
		if out, err := exec.Command("/usr/bin/plutil", "-lint", path).CombinedOutput(); err != nil {
			f.t.Errorf("%s", out)
		}
		data, _ := os.ReadFile(path)
		if bytes.Contains(data, []byte("{{")) || !bytes.Contains(data, []byte("<string>"+f.env.label(a.job)+"</string>")) {
			f.t.Errorf("%s: %s", path, data)
		}
	}
}

func TestSetupTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup("", "2", "", "", "180")
	f.api.Writes()
	before, config1, notes := f.snapshot(), f.config(), len(f.bear.Notes())

	f.setup(keepAll...)
	if w := f.wrote(); len(w) != 0 {
		t.Errorf("the second run changed: %v", w)
	}
	f.record("setup-second-run.txt")
	f.shows(`Note "Agent guide" in Bear`, "already right", "again (such as 30 or 180) [180]")
	if !strings.Contains(before, `"session_duration": "4320h"`) || f.snapshot() != before {
		t.Error("the 180 days were lost")
	}
	if a, b := mustJSON(config1), mustJSON(f.config()); a != b {
		t.Errorf("config changed:\n%s\n%s", a, b)
	}
	if got := len(f.bear.Notes()); got != notes {
		t.Errorf("%d notes, want %d", got, notes)
	}

	// Without the config file everything is found again, also the guide.
	if err := f.env.Dir.Save(config.Config{BearCLI: f.bear.Path}); err != nil {
		t.Fatal(err)
	}
	f.setup("", "2", "", "", "", "180") // it asks whether to take over the earlier one
	if w := f.wrote(); len(w) != 0 {
		t.Errorf("without the config file it changed: %v", w)
	}
	if got := f.config().GuideNoteID; got != config1.GuideNoteID || len(f.bear.Notes()) != notes {
		t.Errorf("guide %q, %d notes; want %q and %d", got, len(f.bear.Notes()), config1.GuideNoteID, notes)
	}
}

func TestGuideThatIsThereAlready(t *testing.T) {
	t.Parallel()
	const text = "# Agent guide\n\nThe owner's own text."
	note := func(id, created, content string) beartest.Note {
		return beartest.Note{ID: id, Created: created, Content: content}
	}
	old, newer := note("OLD", "2026-02-01T10:00:00Z", text), note("NEWER", "2026-03-01T10:00:00Z", text)
	trash, archive, locked := note("TRASH", "2025-01-01T10:00:00Z", text), note("ARCHIVE", "2025-01-01T10:00:00Z", text), note("LOCKED", "2025-01-01T10:00:00Z", text)
	trash.Location, archive.Location, locked.Locked = "trash", "archive", true
	hidden := note("HIDDEN", "2025-01-01T10:00:00Z", text+" #private")
	others := []beartest.Note{note("LONGER", "2025-01-01T10:00:00Z", "# Agent guide for work"), note("SMALL", "2025-01-01T10:00:00Z", "# agent guide")}
	for name, tt := range map[string]struct {
		notes []beartest.Note
		want  string
	}{
		"one":                     {[]beartest.Note{old}, "OLD"},
		"the oldest of several":   {[]beartest.Note{newer, old}, "OLD"},
		"not what agents may not": {[]beartest.Note{trash, archive, locked, hidden, newer}, "NEWER"},
		"none that fits":          {append([]beartest.Note{trash, archive, locked, hidden}, others...), "NEW-1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.bear.Put(tt.notes...)
			f.setup(onOwnDomain...)
			if got := f.config().GuideNoteID; got != tt.want {
				t.Errorf("the guide is %s, want %s", got, tt.want)
			}
			want := len(tt.notes)
			if tt.want == "NEW-1" {
				want++
			}
			if got := len(f.bear.Notes()); got != want {
				t.Errorf("%d notes, want %d", got, want)
			}
			for _, n := range tt.notes {
				if f.bear.Get(n.ID).Content != n.Content {
					t.Errorf("%s changed", n.ID)
				}
			}
		})
	}
}

// A guide that is gone makes room for another note with its title.
func TestGuideGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	first := f.bear.Get(f.config().GuideNoteID)
	first.Location = "trash"
	f.bear.Put(first, beartest.Note{ID: "OTHER", Content: first.Content})
	f.setup(keepAll...)
	f.shows("Another note with its title is used")
	if got := f.config().GuideNoteID; got != "OTHER" {
		t.Errorf("the guide is %s", got)
	}
}

func TestLoginDesign(t *testing.T) {
	t.Parallel()
	type object = map[string]any
	blank := object{"logo_path": "", "background_color": "", "text_color": "", "header_text": "", "footer_text": ""}
	old := object{"logo_path": cloudflare.LoginLogo, "background_color": "#000000", "text_color": "", "header_text": "Old", "footer_text": ""}
	mine := object{"logo_path": "", "background_color": "", "text_color": "", "header_text": "Mine", "footer_text": ""}
	for name, tt := range map[string]struct {
		design any
		ours   bool // after the setup
		other  bool // another application is there
		refuse bool
	}{
		"never set":           {design: nil, ours: true},
		"empty":               {design: blank, ours: true},
		"ours, older":         {design: old, ours: true},
		"another application": {design: blank, ours: true, other: true},
		"the owner's":         {design: mine},
		"refused":             {design: blank, refuse: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			var rest string
			state := func() (logo, design, others string) {
				f.api.Edit(func() {
					org := maps.Clone(f.api.Org)
					d, _ := org["login_design"].(object)
					logo, _ = d["logo_path"].(string)
					design = mustJSON(org["login_design"])
					delete(org, "login_design")
					others = mustJSON(org)
				})
				return
			}
			f.api.Edit(func() {
				f.api.Org["login_design"] = tt.design
				f.api.Org["user_seat_expiration_inactive_time"] = "730h"
				if tt.other {
					f.api.Apps = append(f.api.Apps, object{"id": "other", "name": "other", "domain": "other.example.com"})
				}
				if tt.refuse {
					f.api.Fail["PUT /access/organizations"] = http.StatusForbidden
				}
			})
			_, before, rest := state()

			f.setup(onOwnDomain...)
			// Only a refusal is worth a word.
			if warned := strings.Contains(f.out.String(), "login page keeps its plain look"); warned != tt.refuse {
				t.Errorf("a warning about the login page: %v\n%s", warned, f.out)
			}
			logo, design, others := state()
			if (logo == cloudflare.LoginLogo) != tt.ours || !tt.ours && design != before || others != rest {
				t.Errorf("after the setup: %s %s", design, others)
			}
			if tt.ours && !strings.Contains(design, `"header_text": "Your Bear notes"`) && !strings.Contains(design, `"header_text":"Your Bear notes"`) {
				t.Errorf("not ours: %s", design)
			}
			f.api.Writes()
			f.setup(keepAll...)
			if w := f.api.Writes(); slices.Contains(w, "PUT /accounts/"+cftest.AccountID+"/access/organizations") {
				t.Errorf("a second run sets it again: %v", w)
			}

			f.answer("2", "")
			if err := f.env.Remove(t.Context()); err != nil {
				t.Fatal(err)
			}
			logo, after, others := state()
			if stays := tt.ours && tt.other; (logo == cloudflare.LoginLogo) != stays || !tt.ours && after != before || others != rest {
				t.Errorf("after the removal: %s %s", after, others)
			}
		})
	}
}

func TestGuideOutsideOnlyTags(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	c, notes := f.config(), len(f.bear.Notes())
	c.OnlyTags = []string{"agents"}
	if err := f.env.Dir.Save(c); err != nil {
		t.Fatal(err)
	}

	f.setup(keepAll...)
	f.shows(`Note "Agent guide" in Bear`)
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
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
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
		f.api.Services[0]["http_port"] = float64(1)
		f.api.Routes = nil
		f.api.Scripts["bear-bridge-bear-example-com"].Enabled = true
	})
	f.api.Writes()
	f.answer(keepAll...)
	if err := f.env.Setup(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.api.Edit(func() { f.api.Exposed = nil }) // that was this test, until setup closed it
	if w := f.wrote(); len(w) != 7 {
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
	if s := f.snapshot(); strings.Contains(s, `"http_port": 1,`) || strings.Contains(s, `"Enabled": true`) {
		t.Error("the private line or the front door was not repaired")
	}
}

// Who installed an older version gets the new return addresses with the next
// run of setup. What the owner added stays, and nothing is listed twice.
func TestSetupAddsReturnAddresses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	registration := func() map[string]any {
		return f.api.Apps[0]["oauth_configuration"].(map[string]any)["dynamic_client_registration"].(map[string]any)
	}
	old := []any{
		"https://claude.ai/api/mcp/auth_callback", "https://bot.example.com/callback",
		"https://claude.com/api/mcp/auth_callback", "https://grok.com/connectors-oauth-exchange-code/",
	}
	f.api.Edit(func() { registration()["allowed_uris"] = old })
	f.api.Writes()
	f.answer("")
	if err := f.env.Doctor(t.Context(), true); !errors.Is(err, ErrProblems) {
		t.Errorf("doctor does not see that addresses are missing: %v", err)
	}
	f.setup(keepAll...)
	if w := f.wrote(); len(w) != 1 {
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
	f.setup(keepAll...)
	if w := f.wrote(); len(w) != 0 {
		t.Errorf("a further run changes something: %v", w)
	}
}

var exitTimeOut = regexp.MustCompile(`<key>ExitTimeOut</key>\s*<integer>(\d+)</integer>`)

// launchd starts a job again only when the old one has ended, or when it ended
// it after the job's ExitTimeOut.
func TestRestartWaitsForTheLongestStop(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	longest := time.Duration(0)
	for _, label := range []string{serverJob, tunnelJob} { // the jobs that keep running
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
	f.setup(keepAll...)
	f.checkAgents()
}

func TestRestartGoesOnAfterAFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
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
	f.answer(keepAll...)
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), serverLabel) {
		t.Errorf("setup: %v", err)
	}
	if got := started(); !slices.Equal(got, all) {
		t.Errorf("setup started %v", got)
	}

	// Without all files there is nothing to restart, and nothing is stopped.
	if err := os.Remove(f.env.agentFile(tunnelJob)); err != nil {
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
	t.Parallel()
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
	t.Parallel()
	own := map[string]any{"id": "x0"}
	with := func(more map[string]any) []map[string]any { maps.Copy(more, own); return []map[string]any{more} }
	for name, tt := range map[string]struct {
		put  func(a *cftest.API)
		says string
		way  string
	}{
		"login": {func(a *cftest.API) { a.Apps = with(map[string]any{"name": "Old thing", "domain": host + "/mcp"}) }, `the Access application "Old thing"`, "2"},
		"DNS record": {func(a *cftest.API) {
			a.Records = with(map[string]any{"type": "A", "name": host, "content": "192.0.2.1"})
		}, "a DNS record (A)", "2"},
		"route": {func(a *cftest.API) { a.Routes = with(map[string]any{"pattern": host + "/blog*", "script": "blog"}) }, `the Worker route "bear.example.com/blog*"`, "2"},
		"Worker, own": {func(a *cftest.API) {
			a.Scripts["bear-bridge-bear-example-com"] = &cftest.Script{Meta: map[string]any{}}
		}, `the Worker "bear-bridge-bear-example-com"`, "2"},
		"Worker, free": {func(a *cftest.API) { a.Scripts["bear"] = &cftest.Script{Meta: map[string]any{}, Enabled: true} }, `the Worker "bear"`, "1"},
		"login, free":  {func(a *cftest.API) { a.Apps = with(map[string]any{"name": "Old thing", "domain": free}) }, `the Access application "Old thing"`, "1"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.api.Edit(func() { tt.put(f.api) })
			before := f.snapshot()
			f.answer("", tt.way, "bear") // and nothing more: the owner gives up
			if err := f.env.Setup(t.Context()); !errors.Is(err, ErrStopped) {
				t.Fatalf("got %v\n%s", err, f.out)
			}
			f.shows("Already used. Try another word. (It is " + tt.says + ".)")
			if w := f.api.Writes(); len(w) != 0 || f.snapshot() != before {
				t.Errorf("changed %v", w)
			}
			if len(f.loaded) != 0 {
				t.Error("installed although setup stopped")
			}
			f.setup("", tt.way, "bear", "notes", "", "") // another word
			f.record("setup-word-taken-" + strings.NewReplacer(" ", "-", ",", "").Replace(name) + ".txt")
			f.shows("Done.", "https://notes.")
			if !strings.HasPrefix(name, "Worker") {
				return
			}
			f.api.Edit(func() {
				if len(f.api.Scripts) != 2 {
					t.Errorf("Workers: %v", f.api.Scripts)
				}
			})
		})
	}
}

// Something takes the address between the question and the work.
func TestSetupConflictMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.answer(append(slices.Clone(onOwnDomain), "")...)
	block := true
	f.env.Sleep = func(d time.Duration) { f.sleep(d) }
	run := f.env.Run
	f.env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "bootstrap") && block { // the jobs start before the address opens
			block = false
			f.api.Edit(func() {
				f.api.Records = []map[string]any{{"id": "r0", "type": "A", "name": host, "content": "192.0.2.1"}}
			})
		}
		return run(ctx, name, args...)
	}
	if err := f.env.Setup(t.Context()); !errors.Is(err, ErrStopped) { // Enter did not help, then the input ends
		t.Fatalf("got %v\n%s", err, f.out)
	}
	f.closed()
	f.shows("A DNS record (A) already uses " + host + ". bear-bridge did not create it and leaves it alone.")
	f.api.Edit(func() {
		if len(f.api.Records) != 1 || f.api.Records[0]["content"] != "192.0.2.1" {
			t.Errorf("records: %v", f.api.Records)
		}
		f.api.Records = nil
	})
	f.setup(keepAll...) // goes on where it stopped
	f.shows("Done.")
	f.api.Edit(func() {
		if len(f.api.Apps) != 1 || len(f.api.Tunnels) != 1 || len(f.api.Services) != 1 || len(f.api.Scripts) != 1 {
			t.Errorf("made twice: %v", f.api.Apps)
		}
	})
}

func TestSetupGuidesThroughProblems(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.noBear = true
	// Only Bear in an app can be started.
	cli := filepath.Join(t.TempDir(), "Bear.app", "Contents", "MacOS", "bearcli")
	if err := os.MkdirAll(filepath.Dir(cli), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.bear.Path, cli); err != nil {
		t.Fatal(err)
	}
	if err := f.env.Dir.Save(config.Config{BearCLI: cli}); err != nil {
		t.Fatal(err)
	}
	f.sleeps = "10"
	f.api.Edit(func() { f.api.ZeroTrust = false })
	f.env.OpenURL = func(u string) error {
		if strings.Contains(u, "one.dash") {
			f.api.Edit(func() { f.api.ZeroTrust = true })
		}
		return f.browse(u)
	}
	f.setup("", "", "9", "2", "My Notes", "a.b", host, "not an address", email, "0", "ten", "7")
	f.record("setup-with-problems.txt")
	f.shows("goes to sleep after 10 minutes", "Enter a number from 1 to 2", "Use small letters, digits and hyphens", "exactly one level below example.com",
		"That is not an email address", "Enter a number from 1 to 365", "Zero Trust is not switched on", "Zero Trust is on", "Done.")
	if !slices.ContainsFunc(f.ran, func(s string) bool { return strings.HasPrefix(s, "open -g -j -a ") }) {
		t.Errorf("Bear was not started in the background: %v", f.ran)
	}
	if got := f.config().SessionDays; got != 7 {
		t.Errorf("session days: %d", got)
	}
}

func TestSetupWithAPIToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(withToken...)
	f.record("setup-api-token.txt")
	f.showsPermissions(SetupPermissions)
	f.shows("Done.", "You can delete the Cloudflare API token now.")
	if !slices.Equal(f.opened, []string{"https://dash.cloudflare.com/profile/api-tokens"}) {
		t.Errorf("opened %v", f.opened)
	}
	f.checkSecrets()

	// Without the permissions for a domain there is still the free address.
	f = newFixture(t)
	f.api.Edit(func() { f.api.Fail["GET /zones"] = 403 })
	f.setup("2", cftest.Token, "", "", "", "")
	f.shows("Done.", "https://"+free+"/mcp")

	f = newFixture(t)
	f.answer("2", "wrong-token")
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), "listed permissions") || strings.Contains(err.Error(), "wrong-token") {
		t.Errorf("wrong token: %v", err)
	}
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("changes: %v", w)
	}
}

func TestTokenAddAndRemove(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	f.answer("My Bot", "my-bot", "2", cftest.Token)
	if err := f.env.TokenAdd(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	f.record("token-add.txt")
	f.shows("CF-Access-Client-Id\n    made-up-client-", "CF-Access-Client-Secret\n    "+cftest.Secret+"\n", "https://"+host+"/mcp", "Use small letters")
	f.showsPermissions(TokenPermissions)
	if n := strings.Count(f.out.String(), cftest.Secret); n != 1 {
		t.Errorf("secret shown %d times", n)
	}
	c := f.config()
	if len(c.ServiceTokens) != 1 || c.ServiceTokens[0].Name != "my-bot" || !strings.HasPrefix(c.ServiceTokens[0].ClientID, "made-up-client-") || time.Until(c.ServiceTokens[0].Expires) < 364*24*time.Hour {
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
	f.setup(keepAll...)
	if w := f.wrote(); len(w) != 0 || len(f.config().ServiceTokens) != 1 {
		t.Errorf("setup after token add: %v", w)
	}

	f.answer("")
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
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	f.api.Edit(func() { f.api.Fail["POST /policies"] = 403 })
	f.answer("")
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
	t.Parallel()
	f := newFixture(t)
	f.answer()
	if err := f.env.Doctor(t.Context(), false); !errors.Is(err, ErrProblems) {
		t.Errorf("before setup: %v", err)
	}
	f.shows("✗ Settings", "bear-bridge setup")

	healthy := func(t *testing.T) *fixture {
		f := newFixture(t)
		f.setup(onOwnDomain...)
		f.answer("")
		if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
			t.Fatal(err)
		}
		f.api.Writes()
		return f
	}
	f = healthy(t)
	f.answer("")
	if err := f.env.Doctor(t.Context(), true); err != nil {
		t.Errorf("healthy: %v\n%s", err, f.out)
	}
	f.record("doctor.txt")
	f.shows("Everything works", "stays off: publish_note, read_note_content.futureArg")

	for name, tt := range map[string]struct {
		breakIt func()
		want    string
	}{
		"Bear not running":      {func() { f.noBear = true }, "✗ Bear is running"},
		"job missing":           {func() { delete(f.loaded, "bear-bridge.tunnel") }, "✗ Background job: the tunnel"},
		"old version running":   {func() { f.running = "1.0.0" }, "bear-bridge restart"},
		"readable secrets":      {func() { os.Chmod(f.env.Dir.TunnelToken(), 0o644) }, "✗ Secrets"},
		"guide in the trash":    {func() { n := f.bear.Get(f.config().GuideNoteID); n.Location = "trash"; f.bear.Put(n) }, "✗ The Agent guide"},
		"history damaged":       {func() { os.RemoveAll(filepath.Join(f.env.Dir.History(), "versions")) }, "✗ History"},
		"login switched off":    {func() { f.api.Edit(func() { f.api.Apps = nil }) }, "does not ask for a login"},
		"line points elsewhere": {func() { f.api.Edit(func() { f.api.Services[0]["http_port"] = float64(1) }) }, "✗ Cloudflare: private line"},
		"tunnel is public": {func() {
			f.api.Edit(func() {
				f.api.Configs[f.config().Cloudflare.TunnelID] = map[string]any{"config": map[string]any{"ingress": []any{map[string]any{"hostname": host, "service": "http://127.0.0.1:8377"}}}}
			})
		}, "the tunnel has an address of its own"},
		"front door changed": {func() {
			f.api.Edit(func() { f.api.Scripts["bear-bridge-bear-example-com"].Meta["tags"] = []any{"bear-bridge"} })
		}, "✗ Cloudflare: front door"},
		"second address":  {func() { f.api.Edit(func() { f.api.Scripts["bear-bridge-bear-example-com"].Enabled = true }) }, "✗ Cloudflare: address"},
		"no route":        {func() { f.api.Edit(func() { f.api.Routes = nil }) }, "✗ Cloudflare: address"},
		"no QUIC":         {func() { f.noUDP = true }, "allows outgoing UDP traffic to port 7844"},
		"no noindex rule": {func() { f.api.Edit(func() { f.api.Ruleset = nil }) }, "the rule that keeps the address out of search engines"},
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
			f = healthy(t)
			tt.breakIt()
			f.answer("")
			if err := f.env.Doctor(t.Context(), true); !errors.Is(err, ErrProblems) {
				t.Errorf("not noticed: %v", err)
			}
			if !strings.Contains(f.out.String(), tt.want) {
				t.Errorf("output lacks %q:\n%s", tt.want, f.out)
			}
			if w := f.api.Writes(); len(w) != 0 {
				t.Errorf("doctor changed something: %v", w)
			}
			if f.api.Valid() != 0 {
				t.Error("the sign-in still works")
			}
		})
	}
}

func TestKeepBear(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
