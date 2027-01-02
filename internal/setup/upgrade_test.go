package setup

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear/beartest"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
	"github.com/TobiasPrt/bear-bridge/internal/history"
)

const oldTunnel = "tunnel-4"

// oldFixture is a Mac with a complete setup of version 0.2.1: testdata/v0.2.1
// is what that version wrote, on the Mac and at Cloudflare. The program is
// updated already, as after "brew upgrade".
func oldFixture(t *testing.T) *fixture {
	f := newFixture(t)
	const saved = "testdata/v0.2.1"
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(saved, name))
		if err != nil {
			t.Fatal(err)
		}
		return []byte(strings.NewReplacer("/DIR", string(f.env.Dir), "/BEARCLI", f.bear.Path).Replace(string(data)))
	}
	write := func(path string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"config.json", "cloudflared.yml", "tunnel-token"} {
		write(filepath.Join(string(f.env.Dir), name), read(name))
	}
	for _, name := range []string{"bear-bridge.bear", serverLabel, tunnelLabel} {
		write(filepath.Join(f.env.AgentsDir, name+".plist"), read(name+".plist"))
		f.loaded[name] = true
	}
	if err := f.api.Load(read("cloudflare.json")); err != nil {
		t.Fatal(err)
	}
	c := f.config()
	f.ports = map[string]string{serverLabel: c.Listen, tunnelLabel: c.TunnelMetrics}
	f.bear.Put(beartest.Note{ID: c.GuideNoteID, Location: "notes", Content: "# Agent guide\n\nThe owner's own text."})

	// Its history was a git repository.
	note := filepath.Join(f.env.Dir.History(), "notes", "NOTE-1")
	f.git("init", "--quiet", "--initial-branch=main")
	for _, text := range []string{"one", "two"} {
		write(filepath.Join(note, "note.md"), []byte(text))
		write(filepath.Join(note, "state.json"), []byte("{\n  \"title\": \"A note\",\n  \"location\": \"notes\",\n  \"pins\": []\n}\n"))
		f.git("add", "--force", "--", "notes")
		f.git("commit", "--quiet", "--message", "before edit_note\n\nCaller: user", "--", "notes")
	}
	return f
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	if err := os.MkdirAll(f.env.Dir.History(), 0o700); err != nil {
		f.t.Fatal(err)
	}
	cmd := exec.Command("git", append([]string{"-C", f.env.Dir.History(), "-c", "commit.gpgSign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=bear-bridge", "GIT_AUTHOR_EMAIL=bear-bridge@localhost", "GIT_COMMITTER_NAME=bear-bridge", "GIT_COMMITTER_EMAIL=bear-bridge@localhost")
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// botReaches asks the address like the bot that was there before.
func (f *fixture) botReaches(what string) {
	f.t.Helper()
	req, err := http.NewRequest(http.MethodGet, "https://"+host+"/mcp", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("CF-Access-Client-Id", "made-up-client-1.access")
	req.Header.Set("CF-Access-Client-Secret", cftest.Secret)
	res, err := f.api.RoundTrip(req)
	if err != nil || res.StatusCode != 403 { // 403 is the answer of the fake Mac
		f.t.Errorf("%s: the address does not lead to this Mac: %v %v", what, res, err)
	}
}

func (f *fixture) tunnelFile() string {
	data, err := os.ReadFile(f.env.agentFile(tunnelJob))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

// After the update everything works as before, until the owner runs setup.
func TestOldSetupKeepsWorking(t *testing.T) {
	t.Parallel()
	f := oldFixture(t)
	before, settings, tunnel := f.snapshot(), mustJSON(f.config()), f.tunnelFile()
	f.answer()
	if err := f.env.Restart(t.Context()); err != nil {
		t.Errorf("restart: %v", err)
	}
	f.answer()
	if err := f.env.Doctor(t.Context(), false); err != nil {
		t.Errorf("doctor: %v\n%s", err, f.out)
	}
	f.record("upgrade-1-doctor-before.txt")
	f.shows("Everything works", "! Your address still leads into the tunnel as before version 1.0. That works.")
	f.answer("")
	if err := f.env.Doctor(t.Context(), true); err != nil {
		t.Errorf("doctor at Cloudflare: %v\n%s", err, f.out)
	}
	f.botReaches("after the update")
	if w := f.api.Writes(); len(w) != 0 || f.snapshot() != before || mustJSON(f.config()) != settings || f.tunnelFile() != tunnel {
		t.Errorf("something changed: %v", w)
	}

	// Bots can come and go.
	f.answer("")
	if err := f.env.TokenAdd(t.Context(), "second"); err != nil {
		t.Errorf("token add: %v", err)
	}
	f.answer("")
	if err := f.env.TokenRemove(t.Context(), "second"); err != nil {
		t.Errorf("token remove: %v", err)
	}
	if f.snapshot() != before || mustJSON(f.config()) != settings {
		t.Error("a bot left something behind")
	}
	f.closed()
}

func (f *fixture) checkMoved() {
	f.t.Helper()
	f.botReaches("after the move")
	f.closed()
	c := f.config()
	if c.Host != host || c.Listen != "127.0.0.1:8379" || c.TunnelMetrics != "127.0.0.1:8378" || c.SessionDays != 180 || c.GuideNoteID != "NEW-1" ||
		c.Audience != "made-up-audience" || !slices.Equal(c.AllowedEmails, []string{email}) || len(c.ServiceTokens) != 1 || c.ServiceTokens[0].Name != "my-bot" ||
		c.Cloudflare.AppID != "app-2" || c.Cloudflare.TunnelID != oldTunnel || c.Cloudflare.Worker != "bear-bridge-bear-example-com" || c.Cloudflare.ServiceID == "" {
		f.t.Errorf("config: %+v", c)
	}
	if !strings.Contains(f.tunnelFile(), "<string>quic</string>") {
		f.t.Error("the tunnel may leave QUIC")
	}
	f.api.Edit(func() {
		if got := mustJSON(f.api.Configs[oldTunnel]); got != `{"config":{"ingress":[{"service":"http_status:404"}]}}` {
			f.t.Errorf("tunnel: %s", got)
		}
		if len(f.api.Routes) != 1 || len(f.api.Scripts) != 1 || len(f.api.Services) != 1 || len(f.api.Apps) != 1 || len(f.api.Tunnels) != 1 || len(f.api.Records) != 1 {
			f.t.Error("something is there twice or missing")
		}
	})
	store := history.Store{Dir: f.env.Dir.History()}
	versions, err := store.List(f.t.Context(), "NOTE-1", 10)
	if err != nil || len(versions) != 2 || store.Pending() {
		f.t.Errorf("history: %v %v", versions, err)
	}
}

func TestUpgrade(t *testing.T) {
	t.Parallel()
	f := oldFixture(t)
	same := func() (s string) {
		f.api.Edit(func() {
			s = mustJSON([]any{f.api.IDPs, f.api.Apps, f.api.Policies, f.api.Tunnels, f.api.Records, f.api.Ruleset, f.api.Tokens})
		})
		return s
	}
	before, head, guide := same(), f.git("rev-parse", "HEAD"), f.bear.Get("NEW-1").Content

	f.setup(keepAll...)
	f.record("upgrade-2-setup.txt")
	f.shows("Undo history of the older version copied: 2 versions", "Your address is behind the new front door", "Done.")
	f.checkMoved()
	want := []string{
		"POST /accounts/acc1/connectivity/directory/services",
		"PUT /accounts/acc1/access/organizations",
		"PUT /accounts/acc1/workers/scripts/bear-bridge-bear-example-com",
		"POST /accounts/acc1/workers/scripts/bear-bridge-bear-example-com/subdomain",
		"PUT /accounts/acc1/workers/scripts/bear-bridge-bear-example-com",
		"POST /zones/zone1/workers/routes",
		"PUT /accounts/acc1/cfd_tunnel/tunnel-4/configurations",
	}
	if w := f.wrote(); !slices.Equal(w, want) {
		t.Errorf("changes:\n got %s\nwant %s", strings.Join(w, "\n     "), strings.Join(want, "\n     "))
	}
	if same() != before {
		t.Error("the login, the bots, the DNS record or the rule changed")
	}
	if f.git("rev-parse", "HEAD") != head || f.bear.Get("NEW-1").Content != guide {
		t.Error("the old history or the guide changed")
	}

	f.setup(keepAll...)
	if w := f.wrote(); len(w) != 0 {
		t.Errorf("the second run changed %v", w)
	}
	f.checkMoved()
	f.answer("")
	if err := f.env.Doctor(t.Context(), true); err != nil || strings.Contains(f.out.String(), "older version") || strings.Contains(f.out.String(), "before version 1.0") {
		t.Errorf("doctor: %v\n%s", err, f.out)
	}
	f.record("upgrade-3-doctor-after.txt")
}

// When the new way does not work, the old one comes back.
func TestUpgradeGoesBack(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		set  func(f *fixture, broken bool)
		says string
	}{
		"no QUIC": {func(f *fixture, broken bool) { f.noUDP = broken }, "UDP"},
		"front door does not answer": {func(f *fixture, broken bool) {
			f.api.Edit(func() { f.api.Slow = map[bool]int{true: 1 << 20}[broken] })
		}, "404"},
		"no right for Workers": {func(f *fixture, broken bool) {
			f.api.Edit(func() {
				f.api.Refuse = nil
				if broken {
					f.api.Refuse = func(call string) int {
						if strings.Contains(call, "PUT /accounts/acc1/workers/") {
							return 403
						}
						return 0
					}
				}
			})
		}, "administrator"},
	} {
		t.Run(name, func(t *testing.T) {
			f := oldFixture(t)
			tt.set(f, true)
			f.answer(keepAll...)
			err := f.env.Setup(t.Context())
			if !errors.Is(err, ErrMovedBack) || !strings.Contains(err.Error(), tt.says) {
				t.Fatalf("got %v\n%s", err, f.out)
			}
			f.out.WriteString("\n" + err.Error() + "\n")
			f.record("upgrade-goes-back-" + strings.ReplaceAll(name, " ", "-") + ".txt")
			f.botReaches("after the way back")
			f.closed()
			if c := f.config(); c.Cloudflare.Worker != "" || len(c.ServiceTokens) != 1 {
				t.Errorf("config: %+v", c.Cloudflare)
			}
			f.api.Edit(func() {
				if len(f.api.Routes) != 0 || !strings.Contains(mustJSON(f.api.Configs[oldTunnel]), host) {
					t.Error("the old way is not complete")
				}
			})
			if strings.Contains(f.tunnelFile(), "quic") {
				t.Error("the tunnel needs QUIC although the old way does not")
			}
			f.answer()
			if err := f.env.Doctor(t.Context(), false); err != nil {
				t.Errorf("doctor: %v\n%s", err, f.out)
			}

			tt.set(f, false)
			f.setup(keepAll...)
			f.checkMoved()
		})
	}
}

// Ctrl-C in the middle must not leave the address on half of the way. The signal
// runs Close while setup is still busy, and then the program ends.
func TestUpgradeStopped(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		noUDP bool
		at    string
	}{
		"while the line connects": {true, "line"},
		"while the address opens": {false, "door"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := oldFixture(t)
			f.noUDP = tt.noUDP
			if tt.at == "door" {
				f.api.Edit(func() { f.api.Slow = 1 << 20 })
			}
			f.env.Sleep = func(d time.Duration) {
				f.sleep(d)
				if strings.Contains(f.tunnelFile(), "quic") && f.loaded[tunnelLabel] {
					f.env.Close()
					runtime.Goexit()
				}
			}
			f.answer(keepAll...)
			ended := make(chan struct{})
			go func() { defer close(ended); err := f.env.Setup(t.Context()); t.Errorf("it was not stopped: %v", err) }()
			<-ended
			f.botReaches("after Ctrl-C")
			f.closed()
			f.noUDP, f.env.Sleep = false, f.sleep
			f.api.Edit(func() { f.api.Slow = 0 })
			f.setup(keepAll...)
			f.checkMoved()
		})
	}
}

// cutOff lets a command fail at every change that it makes at Cloudflare: once
// only that change fails, once Cloudflare is gone from then on. check runs after
// each failure, and again runs the command a second time.
func cutOff(t *testing.T, prepare func(*testing.T) *fixture, run func(*fixture) error, check, again func(*fixture)) {
	// try returns the change that failed, or nothing when there were fewer.
	try := func(t *testing.T, n int, gone bool) (failed string, changes int) {
		f := prepare(t)
		f.api.Edit(func() {
			f.api.Refuse = func(call string) int {
				if !strings.HasPrefix(call, "GET ") {
					changes++
				}
				if changes == n && failed == "" || gone && changes >= n {
					if failed == "" {
						failed = call
					}
					return 500
				}
				return 0
			}
		})
		err := run(f)
		if failed == "" {
			if err != nil {
				t.Errorf("without a failure: %v", err)
			}
			return "", changes
		}
		check(f)
		f.api.Edit(func() {
			if len(f.api.Exposed) != 0 {
				t.Errorf("open without a login: %v", f.api.Exposed)
			}
			f.api.Refuse = nil
		})
		if f.api.Valid() != 0 {
			t.Error("the sign-in still works")
		}
		again(f)
		if t.Failed() {
			t.Logf("failed at %s: %v", failed, err)
		}
		return failed, changes
	}
	_, all := try(t, 1<<20, false)
	if all < 4 {
		t.Fatalf("only %d changes", all)
	}
	for n := 1; n <= all; n++ {
		for name, gone := range map[string]bool{"once": false, "gone": true} {
			t.Run(fmt.Sprintf("%d %s", n, name), func(t *testing.T) {
				t.Parallel()
				if failed, _ := try(t, n, gone); failed == "" {
					t.Error("nothing failed")
				}
			})
		}
	}
}

func TestUpgradeCutOff(t *testing.T) {
	t.Parallel()
	cutOff(t, oldFixture,
		func(f *fixture) error { f.answer(keepAll...); return f.env.Setup(f.t.Context()) },
		func(f *fixture) { f.botReaches("after the failure") },
		func(f *fixture) { f.setup(keepAll...); f.checkMoved() })
}
