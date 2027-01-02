package setup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBearSettings(t *testing.T) {
	t.Parallel()
	now := time.Now()
	in := func(d time.Duration) time.Time { return now.Add(d) }
	fine := map[string]any{keyProduct: "made-up-product", keyUntil: in(time.Hour), keySynced: in(-time.Hour)}
	with := func(key string, value any) map[string]any {
		m := map[string]any{}
		for k, v := range fine {
			m[k] = v
		}
		if m[key] = value; value == nil {
			delete(m, key)
		}
		return m
	}
	for name, tt := range map[string]struct {
		app, group      map[string]any
		lock, pro, sync string
	}{
		"all fine":                 {fine, map[string]any{keyLock: false}, "done", "done", "done"},
		"locked":                   {fine, map[string]any{keyLock: true}, "failed", "done", "done"},
		"Bear says nothing":        {map[string]any{}, map[string]any{}, "unknown missing", "unknown missing", "unknown missing"},
		"Pro has ended":            {with(keyUntil, in(-time.Hour)), map[string]any{keyLock: false}, "done", "failed", "done"},
		"Pro of no product":        {with(keyProduct, nil), map[string]any{keyLock: false}, "done", "unknown missing", "done"},
		"Pro without an end":       {with(keyUntil, nil), map[string]any{keyLock: false}, "done", "unknown missing", "done"},
		"another kind of value":    {with(keyUntil, "soon"), map[string]any{keyLock: "no"}, "unknown missing", "unknown missing", "done"},
		"sync switched off":        {with(keyNoSync, true), map[string]any{keyLock: false}, "done", "done", "failed"},
		"sync switched on again":   {with(keyNoSync, false), map[string]any{keyLock: false}, "done", "done", "done"},
		"no sync for a long time":  {with(keySynced, in(-30*24*time.Hour)), map[string]any{keyLock: false}, "done", "done", "unknown missing"},
		"never synced":             {with(keySynced, nil), map[string]any{keyLock: false}, "done", "done", "unknown missing"},
		"no settings of the group": {fine, nil, "unknown missing", "done", "done"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.prefers(bearPreferences, tt.app)
			if f.prefers(bearGroupPreferences, tt.group); tt.group == nil {
				os.Remove(filepath.Join(f.env.Home, bearGroupPreferences))
			}
			for i, s := range f.env.bearSettings(t.Context(), now) {
				got := s.state
				if s.reason != "" {
					got += " " + s.reason
				}
				if want := []string{tt.lock, tt.pro, tt.sync}[i]; got != want {
					t.Errorf("%s: %s, want %s", s.id, got, want)
				}
			}
		})
	}
}

// Without the option nothing of it is touched, so macOS has nothing to ask.
func TestBearSettingsAreReadOnlyWhenWanted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.env.ReadSettings = false
	run := f.env.Run
	f.env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if filepath.Base(name) == "plutil" {
			t.Errorf("reads %v", args)
		}
		return run(ctx, name, args...)
	}
	f.prefers(bearGroupPreferences, map[string]any{keyLock: true})
	events := f.program("check-not-asked", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
	f.ended(events, "")
	for _, id := range []string{"bear_lock", "bear_pro", "icloud"} {
		if e := lastCheck(events, id); e["state"] != stateUnknown || e["reason"] != reasonNotAsked || e["fix"] == "" {
			t.Errorf("%s: %v", id, e)
		}
	}
	f.setup(append([]string{""}, onFreeAddress...)...)
	f.shows("Check in Bear's settings: Bear Pro is active, iCloud sync is on, and the app lock is off.", "Done.")
}

// When macOS does not let bear-bridge look, it never says that all is fine.
func TestBearSettingsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	closed := filepath.Join(f.env.Home, "Library")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(closed, 0o700) })
	events := f.program("check-refused", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
	f.ended(events, "")
	for _, id := range []string{"bear_lock", "bear_pro", "icloud"} {
		if e := lastCheck(events, id); e["state"] != stateUnknown || e["reason"] != reasonRefused || e["fix"] == "" {
			t.Errorf("%s: %v", id, e)
		}
	}
	// Setup says what to look at, then goes on.
	f.setup(append([]string{""}, onFreeAddress...)...)
	f.shows("Please check yourself: Bear Pro is active. macOS does not let bear-bridge look", "Then press Enter", "Done.")
}

func TestBearSettingsStopCheckAndWarnSetup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prefers(bearGroupPreferences, map[string]any{keyLock: true})
	events := f.program("check-locked", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
	f.ended(events, "problems")
	if e := lastCheck(events, "bear_lock"); e["state"] != stateFailed {
		t.Errorf("lock: %v", e)
	}
	events = f.program("setup-locked", func() error { return f.env.Setup(t.Context()) }, f.clicks(nil))
	f.ended(events, "")
	if got := questions(events); got[0] != "bear_settings" {
		t.Errorf("questions: %v", got)
	}
	events = f.program("doctor-locked", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(nil))
	f.ended(events, "problems")
}

// Bear's own files are binary. Reading them changes nothing.
func TestBearSettingsOfARealFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	file := filepath.Join(f.env.Home, bearPreferences)
	if out, err := exec.Command("/usr/bin/plutil", "-convert", "binary1", file).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	before, _ := os.ReadFile(file)
	stat, _ := os.Stat(file)
	f.env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).CombinedOutput()
	}
	for _, s := range f.env.bearSettings(t.Context(), time.Now()) {
		if s.state != stateDone {
			t.Errorf("%s: %s %s", s.id, s.state, s.reason)
		}
	}
	after, _ := os.ReadFile(file)
	if now, _ := os.Stat(file); string(before) != string(after) || !now.ModTime().Equal(stat.ModTime()) {
		t.Error("the file was changed")
	}
}

func lastCheck(events []object, id string) (last object) {
	for _, e := range events {
		if e["event"] == "check" && e["id"] == id {
			last = e
		}
	}
	return last
}
