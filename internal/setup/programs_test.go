package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// inApp makes the command run from an app of the given version.
func (f *fixture) inApp(version string) {
	f.t.Helper()
	bundle := filepath.Join(f.t.TempDir(), "bear-bridge.app", "Contents", "Helpers")
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		f.t.Fatal(err)
	}
	for _, name := range []string{"bear-bridge", "cloudflared"} {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(name+" "+version), 0o700); err != nil {
			f.t.Fatal(err)
		}
	}
	e := f.env
	e.Version, e.Bundle, e.Bridge = version, bundle, filepath.Join(e.Dir.Programs(), "bear-bridge")
	e.Look = func(name string) (string, error) { return filepath.Join(bundle, name), nil }
	f.versions = map[string]string{}
}

func (f *fixture) state() object {
	f.t.Helper()
	events := f.program("jobs", func() error { return f.env.Jobs(f.t.Context()) }, f.clicks(nil))
	f.ended(events, "")
	return last(events)["result"].(object)
}

const homebrew = "/opt/homebrew/opt/bear-bridge/bin/bear-bridge"

func (f *fixture) copied(name string) string {
	data, _ := os.ReadFile(filepath.Join(f.env.Dir.Programs(), name))
	return string(data)
}

func TestTheAppTakesOverFromHomebrewAndUpdates(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if got := f.state(); got["installed"] != false {
		t.Errorf("nothing there: %v", got)
	}
	f.setup(onFreeAddress...)
	f.versions = map[string]string{homebrew: "1.2.3"}
	if got := f.state(); got["by"] != "homebrew" || got["same"] != true || got["address"] != "https://"+free+"/mcp" {
		t.Errorf("Homebrew: %v", got)
	}

	f.inApp("1.3.0")
	f.versions[homebrew] = "1.2.3"
	if got := f.state(); got["by"] != "homebrew" || got["same"] != false || got["version"] != "1.2.3" {
		t.Errorf("the app sees: %v", got)
	}
	settings, _ := os.ReadFile(f.env.Dir.Config())
	takeOver := func() []object {
		return f.program("take-over", func() error { return f.env.TakeOver(t.Context()) }, f.clicks(nil))
	}
	f.running = "1.3.0"
	f.ended(takeOver(), "")
	for _, a := range agents {
		plist, _ := os.ReadFile(f.env.agentFile(a.job))
		if strings.Contains(string(plist), "/opt/bear-bridge/") || !strings.Contains(string(plist), "<string>"+f.env.Dir.Programs()) || !strings.Contains(string(plist), AppID) {
			t.Errorf("%s does not run the copy:\n%s", a.job, plist)
		}
		if !f.loaded["bear-bridge."+a.job] {
			t.Errorf("%s does not run", a.job)
		}
	}
	if len(f.loaded) != len(agents) {
		t.Errorf("more jobs than one set: %v", f.loaded)
	}
	f.versions[f.env.Bridge] = "1.3.0"
	if got := f.state(); got["by"] != "app" || got["same"] != true {
		t.Errorf("after it: %v", got)
	}
	if now, _ := os.ReadFile(f.env.Dir.Config()); string(now) != string(settings) {
		t.Error("the settings changed")
	}

	// The next version of the app.
	f.inApp("1.4.0")
	f.versions[f.env.Bridge] = "1.3.0"
	if got := f.state(); got["same"] != false || got["version"] != "1.3.0" {
		t.Errorf("before the update: %v", got)
	}
	f.ended(takeOver(), "error") // 1.4.0 does not answer: 1.3.0 comes back
	if got := f.copied("bear-bridge"); got != "bear-bridge 1.3.0" {
		t.Errorf("runs %q", got)
	}
	f.checkPrograms(2)
	f.running = "1.4.0"
	f.ended(takeOver(), "")
	if got := f.copied("bear-bridge") + ", " + f.copied("cloudflared"); got != "bear-bridge 1.4.0, cloudflared 1.4.0" {
		t.Errorf("runs %q", got)
	}
	f.checkPrograms(2)

	// Setup from the app uses the copies too, and remove takes them away.
	f.setup(keepAll...)
	f.answer("3", "")
	if err := f.env.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.env.Dir.Programs()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the programs are left: %v", err)
	}
}

// checkPrograms looks for leftovers of the copying.
func (f *fixture) checkPrograms(want int) {
	f.t.Helper()
	list, _ := os.ReadDir(f.env.Dir.Programs())
	if len(list) != want {
		f.t.Errorf("programs: %v", list)
	}
}

func TestTakeOverGoesBackToHomebrew(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onFreeAddress...)
	before, _ := os.ReadFile(f.env.agentFile(serverJob))
	f.inApp("1.3.0")
	events := f.program("take-over-fails", func() error { return f.env.TakeOver(t.Context()) }, f.clicks(nil)) // 1.2.3 still answers
	f.ended(events, "error")
	if text := last(events)["error"].(object)["text"].(string); !strings.Contains(text, "as it was before") {
		t.Errorf("says %q", text)
	}
	if now, _ := os.ReadFile(f.env.agentFile(serverJob)); string(now) != string(before) {
		t.Errorf("the job changed:\n%s", now)
	}
	if !f.loaded[serverLabel] || !f.loaded[tunnelLabel] {
		t.Errorf("not running: %v", f.loaded)
	}
	f.checkPrograms(0)
}

// A tunnel from before the front door keeps the way that it has.
func TestTakeOverOfAnOldSetup(t *testing.T) {
	t.Parallel()
	f := oldFixture(t)
	f.inApp("1.3.0")
	f.running = "1.3.0"
	writes := len(f.api.Writes())
	f.ended(f.program("take-over-old", func() error { return f.env.TakeOver(t.Context()) }, f.clicks(nil)), "")
	if plist, _ := os.ReadFile(f.env.agentFile(tunnelJob)); strings.Contains(string(plist), "quic") {
		t.Errorf("the tunnel changed its way:\n%s", plist)
	}
	if len(f.api.Writes()) != writes {
		t.Error("something changed at Cloudflare")
	}
	f.botReaches("after the app took over")
}

func TestTakeOverWithoutASetup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.env.Dir += "-none"
	f.ended(f.program("take-over-none", func() error { return f.env.TakeOver(t.Context()) }, f.clicks(nil)), "not_installed")
}

// A failed check names the command that repairs it.
func TestProgramGetsTheCommand(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onFreeAddress...)
	f.noBear = true
	delete(f.loaded, serverLabel)
	events := f.program("doctor-do", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(nil))
	f.ended(events, "problems")
	for id, want := range map[string]string{"bear_running": "restart", "job_server": "setup", "local": "restart"} {
		if e := lastCheck(events, id); e["state"] != stateFailed || e["do"] != want {
			t.Errorf("%s: %v", id, e)
		}
	}
}
