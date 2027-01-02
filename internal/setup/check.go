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
	c, err := e.read()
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
		read := e.waiting("bear_readable", "Bear's notes can be read", func() error {
			if err := e.KeepBear(ctx, c); err != nil {
				return err
			}
			return e.readBear(ctx, c)
		})
		r.result("bear_readable", "Bear's notes can be read", read, "open Bear, switch its app lock off and update it")
		e.checkLock(ctx, read)
		failed, _ := e.checkBearSettings(ctx, true)
		r.problems += failed
	}
	e.checkAwake(ctx)
	r.check("cloudflared", "cloudflared is installed", func() error {
		if _, err := e.Look("cloudflared"); err != nil {
			return errors.New("not found")
		}
		return nil
	}, "run: brew install cloudflared")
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
	_, power, _ := strings.Cut(string(out), "AC Power:")
	m := sleepMinutes.FindStringSubmatch(power)
	if err != nil || m == nil {
		e.tell("awake", stateUnknown, "This Mac stays awake", object{"reason": reasonMissing, "fix": "look in System Settings, under Energy or Battery"})
		return
	}
	if m[1] != "0" {
		e.warn("awake", "This Mac goes to sleep after %s minutes, and your agents cannot reach it then. Switch that off in System Settings, under Energy or Battery.", m[1])
		return
	}
	e.done("awake", "This Mac stays awake")
}
