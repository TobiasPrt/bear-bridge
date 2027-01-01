package setup

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
)

// Check looks whether this Mac is ready for a setup. It changes nothing, except
// that it starts Bear in the background.
func (e *Env) Check(ctx context.Context) error {
	c, err := e.Dir.Read()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	e.start("check", "", object{"installed": c.Host != ""})
	e.UI.Section("Is this Mac ready?")
	r := &report{e: e}
	installed := r.check("bear_installed", "Bear is installed", func() error {
		if _, err := os.Stat(c.CLI()); err != nil {
			return errors.New("not found")
		}
		return nil
	}, "install Bear 3.0.8 or newer and open it once: "+appStore)
	if installed {
		r.check("bear_readable", "Bear is not locked", func() error {
			if err := e.KeepBear(ctx, c); err != nil {
				return err
			}
			return e.readBear(ctx, c)
		}, "open Bear, switch its app lock off and update it")
	}
	e.checkAwake(ctx)
	r.check("cloudflared", "cloudflared is installed", func() error {
		if _, err := e.Look("cloudflared"); err != nil {
			return errors.New("not found")
		}
		return nil
	}, "run: brew install cloudflared")
	// Bear tells nobody about these, and its own settings are private to it.
	for _, u := range []struct{ id, text string }{{"bear_pro", "Bear Pro is active"}, {"icloud", "iCloud sync is on"}} {
		e.UI.Warn("Please look in Bear's settings: %s", u.text)
		e.tell(u.id, stateUnknown, u.text, nil)
	}
	if r.problems > 0 {
		return ErrProblems
	}
	e.finish(nil)
	return nil
}

var sleepMinutes = regexp.MustCompile(`(?m)^\s*sleep\s+(\d+)`)

// checkAwake says whether this Mac goes to sleep by itself while it has power.
// That stops nothing: another program may keep it awake.
func (e *Env) checkAwake(ctx context.Context) {
	out, err := e.Run(ctx, "/usr/bin/pmset", "-g", "custom")
	if err != nil {
		return
	}
	_, power, ok := strings.Cut(string(out), "AC Power:")
	if !ok {
		return
	}
	if m := sleepMinutes.FindStringSubmatch(power); m != nil && m[1] != "0" {
		e.warn("awake", "This Mac goes to sleep after %s minutes, and your agents cannot reach it then. Switch that off in System Settings, under Energy or Battery.", m[1])
		return
	}
	e.done("awake", "This Mac stays awake")
}
