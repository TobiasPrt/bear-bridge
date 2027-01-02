package setup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear"
	"github.com/TobiasPrt/bear-bridge/internal/bear/beartest"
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
		app       map[string]any
		pro, sync string
	}{
		"all fine":                {fine, "done", "done"},
		"Bear says nothing":       {map[string]any{}, "unknown missing", "unknown missing"},
		"Pro has ended":           {with(keyUntil, in(-time.Hour)), "failed", "done"},
		"Pro of no product":       {with(keyProduct, nil), "unknown missing", "done"},
		"Pro without an end":      {with(keyUntil, nil), "unknown missing", "done"},
		"another kind of value":   {with(keyUntil, "soon"), "unknown missing", "done"},
		"sync switched off":       {with(keyNoSync, true), "done", "failed"},
		"sync switched on again":  {with(keyNoSync, false), "done", "done"},
		"no sync for a long time": {with(keySynced, in(-30*24*time.Hour)), "done", "unknown missing"},
		"never synced":            {with(keySynced, nil), "done", "unknown missing"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.prefers(bearPreferences, tt.app)
			for i, s := range f.env.bearSettings(t.Context(), now) {
				if got, want := said(s), []string{tt.pro, tt.sync}[i]; got != want {
					t.Errorf("%s: %s, want %s", s.id, got, want)
				}
			}
		})
	}
}

func said(s bearSetting) string {
	if s.reason != "" {
		return s.state + " " + s.reason
	}
	return s.state
}

// Notes that can be read prove that the lock is off. Bear's settings count only
// when reading failed for another reason than the lock.
func TestAppLock(t *testing.T) {
	t.Parallel()
	other := errors.New("too old")
	for name, tt := range map[string]struct {
		read  error
		group map[string]any
		look  bool
		want  string
	}{
		"read":                               {nil, map[string]any{keyLock: true}, true, "done"},
		"read, not asked":                    {nil, nil, false, "done"},
		"Bear names the lock":                {bear.ErrAppLock, map[string]any{keyLock: false}, true, "failed"},
		"Bear names the lock, not asked":     {bear.ErrAppLock, nil, false, "failed"},
		"another error, not asked":           {other, map[string]any{keyLock: true}, false, "unknown not_asked"},
		"another error, locked":              {other, map[string]any{keyLock: true}, true, "failed"},
		"another error, not locked":          {other, map[string]any{keyLock: false}, true, "done"},
		"another error, nothing in settings": {other, map[string]any{}, true, "unknown missing"},
		"another error, strange settings":    {other, map[string]any{keyLock: "no"}, true, "unknown missing"},
		"another error, no settings":         {other, nil, true, "unknown missing"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.env.ReadSettings = tt.look
			if f.prefers(bearGroupPreferences, tt.group); tt.group == nil {
				os.Remove(filepath.Join(f.env.Home, bearGroupPreferences))
			}
			if got := said(f.env.appLock(t.Context(), tt.read)); got != tt.want {
				t.Errorf("%s, want %s", got, tt.want)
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
	events := f.program("check-not-asked", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
	f.ended(events, "")
	for _, id := range []string{"bear_pro", "icloud"} {
		if e := lastCheck(events, id); e["state"] != stateUnknown || e["reason"] != reasonNotAsked || e["fix"] == "" {
			t.Errorf("%s: %v", id, e)
		}
	}
	if e := lastCheck(events, "bear_lock"); e["state"] != stateDone {
		t.Errorf("lock: %v", e)
	}
	f.setup(append([]string{""}, onFreeAddress...)...)
	f.shows("✓ Bear's app lock is off", "Check in Bear's settings: Bear Pro is active and iCloud sync is on.", "Done.")
	events = f.program("doctor-not-asked", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(nil))
	f.ended(events, "")
	if e := lastCheck(events, "bear_lock"); e["state"] != stateDone {
		t.Errorf("lock: %v", e)
	}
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
	for _, id := range []string{"bear_pro", "icloud"} {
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
	f.prefers(bearPreferences, map[string]any{keyNoSync: true})
	events := f.program("check-no-sync", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
	f.ended(events, "problems")
	if e := lastCheck(events, "icloud"); e["state"] != stateFailed {
		t.Errorf("sync: %v", e)
	}
	events = f.program("setup-no-sync", func() error { return f.env.Setup(t.Context()) }, f.clicks(nil))
	f.ended(events, "")
	if got := questions(events); got[0] != "bear_settings" {
		t.Errorf("questions: %v", got)
	}
	events = f.program("doctor-no-sync", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(nil))
	f.ended(events, "problems")
}

// Bear itself says that its app lock is on, so nobody has to look for it.
func TestAppLockIsOn(t *testing.T) {
	t.Parallel()
	for _, how := range []beartest.AppLock{beartest.LockedAtStart, beartest.LockedAnswers} {
		t.Run(string(how), func(t *testing.T) {
			f := newFixture(t)
			f.env.ReadSettings = false
			locked := func(events []object) {
				t.Helper()
				if e := lastCheck(events, "bear_lock"); e["state"] != stateFailed || e["error"] != "it is on" || e["fix"] == "" {
					t.Errorf("lock: %v", e)
				}
				if e := lastCheck(events, "bear_readable"); e["state"] != stateFailed || e["error"] != "Bear's app lock is on" {
					t.Errorf("readable: %v", e)
				}
			}
			f.bear.LockApp(how)
			events := f.program("check-locked", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
			f.ended(events, "problems")
			locked(events)
			f.answer()
			if err := f.env.Check(t.Context()); !errors.Is(err, ErrProblems) {
				t.Errorf("check: %v", err)
			}
			f.shows("✗ Bear's notes can be read: Bear's app lock is on", "✗ Bear's app lock is off: it is on")

			// Setup waits until it is off.
			clicks := f.clicks(nil)
			events = f.program("setup-locked", func() error { return f.env.Setup(t.Context()) }, func(e object) []any {
				if e["event"] == "question" && e["id"] == "bear_readable" {
					f.bear.LockApp(beartest.Unlocked)
				}
				return clicks(e)
			})
			f.ended(events, "")
			if got := questions(events); got[0] != "bear_readable" {
				t.Errorf("questions: %v", got)
			}
			if e := lastCheck(events, "bear_lock"); e["state"] != stateDone {
				t.Errorf("lock after setup: %v", e)
			}

			f.bear.LockApp(how)
			events = f.program("doctor-locked", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(nil))
			f.ended(events, "problems")
			locked(events)
		})
	}
}

// When Bear cannot be read for another reason, the lock may still be why.
func TestUnreadableBearMayBeLocked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.env.ReadSettings = false
	if err := os.WriteFile(f.bear.Path, []byte("#!/bin/sh\necho 'something else' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	events := f.program("check-unreadable", func() error { return f.env.Check(t.Context()) }, f.clicks(nil))
	f.ended(events, "problems")
	if e := lastCheck(events, "bear_lock"); e["state"] != stateUnknown || e["reason"] != reasonNotAsked || e["fix"] == "" {
		t.Errorf("lock: %v", e)
	}
	if e := lastCheck(events, "bear_readable"); e["state"] != stateFailed || !strings.Contains(e["fix"].(string), "app lock") {
		t.Errorf("readable: %v", e)
	}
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
