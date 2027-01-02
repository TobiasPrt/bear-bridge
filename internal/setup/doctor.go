package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/history"
)

// ErrProblems means that doctor found something to fix.
var ErrProblems = errors.New("there is something to fix, see above")

type report struct {
	e        *Env
	problems int
}

// check runs one check and prints its result.
func (r *report) check(id, what string, run func() error, fix string) bool {
	return r.result(id, what, r.e.waiting(id, what, run), fix)
}

// result prints one line, and what to do when it is not fine.
func (r *report) result(id, what string, err error, fix string) bool {
	if err == nil {
		r.e.done(id, "%s", what)
		return true
	}
	r.problems++
	r.e.fail(id, what, err, fix)
	return false
}

// checkJob is check for a job that listens on a port. When another program has
// the port, a restart does not help, but setup picks a new one.
func (r *report) checkJob(ctx context.Context, id, what, job, addr string, run func() error, fix string) {
	err := r.e.waiting(id, what, func() error {
		if taken := r.e.taken(ctx, job, addr); taken != nil {
			fix = "run: bear-bridge setup (it picks a free port)"
			return taken
		}
		return run()
	})
	r.result(id, what, err, fix)
}

// Doctor checks the whole chain. With atCloudflare it also compares the
// settings there, which needs an API token. It changes nothing.
func (e *Env) Doctor(ctx context.Context, atCloudflare bool) error {
	defer e.Close()
	r := &report{e: e}
	e.start("doctor", "", nil)
	e.UI.Section("This Mac")
	c, err := e.Dir.Load()
	if !r.result("settings", "Settings", err, "run: bear-bridge setup") {
		return ErrProblems
	}
	r.check("secrets", "Secrets are readable by you only", e.modes, "run: bear-bridge setup")
	store := history.Store{Dir: e.Dir.History()}
	if r.check("history", "History of changes", func() error { return store.Check(ctx) },
		"changes are refused until this works; free disk space, then run: bear-bridge restart") && store.Pending() {
		e.warn("old_history", "Changes from before version 1.0 cannot be undone yet, because they are not copied completely. They are still on this Mac. Install git with xcode-select --install, then run: bear-bridge restart")
	}
	for _, a := range agents {
		r.check("job_"+a.job, "Background job: "+a.what, func() error {
			if !e.isLoaded(ctx, a.job) {
				return errors.New("not loaded")
			}
			return nil
		}, "run: bear-bridge setup")
	}
	r.checkJob(ctx, "local", "The bridge answers on this Mac and refuses strangers", serverJob, c.Listen, func() error { return e.probeLocal(ctx, c) },
		"run: bear-bridge restart; if that does not help, look into "+short(e.Dir.Logs()))
	e.checkAwake(ctx)

	e.UI.Section("Bear")
	e.doctorBear(ctx, r, c)

	e.UI.Section("Online")
	r.checkJob(ctx, "line", "The private line is connected", tunnelJob, c.TunnelMetrics, func() error { return e.probe(ctx, "http://"+c.TunnelMetrics+"/ready", "not connected") },
		"check the internet connection, and that the network allows outgoing UDP traffic to port 7844; then run: bear-bridge restart; its log is in "+short(e.Dir.Logs()))
	r.check("keys", "Cloudflare's signing keys can be read", func() error { return e.probe(ctx, c.TeamDomain+"/cdn-cgi/access/certs", "no answer") },
		"check the internet connection; if the team name was changed at Cloudflare, run: bear-bridge setup")
	what := "The address asks for a login and stays out of search engines"
	if cloudflare.IsFree(c.Host) {
		what = "The address asks for a login"
	}
	r.check("login", what, func() error { return errors.Join(e.probePublic(ctx, c)...) }, "run: bear-bridge setup")

	old := false
	switch {
	case c.Cloudflare.Worker == "":
		old = true
		e.warn("update", "Your address still leads into the tunnel as before version 1.0. That works. To move it behind the new front door, run: bear-bridge setup")
	case c.Cloudflare.Version != e.settingsVersion():
		old = true
		e.warn("update", "The settings at Cloudflare are from an older version. To update them, run: bear-bridge setup")
	}

	if len(c.ServiceTokens) > 0 {
		e.UI.Section("Bots")
	}
	for _, t := range c.ServiceTokens {
		var err error
		if endsSoon(t) {
			err = fmt.Errorf("ends on %s", t.Expires.Format("2 January 2006"))
		}
		r.result("bot", "Token "+t.Name, err, fmt.Sprintf("run: bear-bridge token remove %s, then: bear-bridge token add %s", t.Name, t.Name))
	}
	if atCloudflare {
		if err := e.doctorCloudflare(ctx, r, c); err != nil {
			return err
		}
	}
	if r.problems > 0 {
		return ErrProblems
	}
	e.UI.Gap()
	e.UI.Strong("Everything works. Your notes are at this address:")
	e.UI.Gap()
	e.UI.Copy("", address(c))
	e.finish(object{"address": address(c), "update": old})
	return nil
}

func (e *Env) modes() error {
	for _, f := range []string{e.Dir.Config(), e.Dir.TunnelToken()} {
		info, err := os.Stat(f)
		if err != nil {
			return errors.New("a file is missing")
		}
		if info.Mode().Perm()&0o077 != 0 {
			return errors.New("others can read a file with secrets")
		}
	}
	return nil
}

func (e *Env) doctorBear(ctx context.Context, r *report, c config.Config) {
	if _, err := os.Stat(c.CLI()); err != nil {
		r.result("bear_installed", "Bear", errors.New("not installed"), "install Bear from the App Store, open it once and turn on sync")
		return
	}
	r.check("bear_running", "Bear is running", func() error {
		if !bearRunning(ctx, e) {
			return errors.New("not running, so notes do not sync")
		}
		return nil
	}, "run: bear-bridge restart")
	read := e.waiting("bear_readable", "Bear's notes can be read", func() error { return e.readBear(ctx, c) })
	r.result("bear_readable", "Bear's notes can be read", read, "open Bear, switch its app lock off, and update Bear and bear-bridge")
	e.checkLock(ctx, read)
	if read != nil {
		return
	}
	failed, _ := e.checkBearSettings(ctx, false)
	r.problems += failed
	s, err := e.bear(c).Open(ctx)
	if err != nil {
		return
	}
	defer s.Close()
	if tools, err := s.Tools(ctx); err == nil {
		if _, unknown := bridge.Review(tools); len(unknown) > 0 {
			e.warn("bear_new", "This Bear offers something new that stays off: %s", strings.Join(unknown, ", "))
		}
	}
	g, err := bridge.GuideClient(c).Open(ctx)
	if err != nil {
		return
	}
	defer g.Close()
	n, err := g.Get(ctx, c.GuideNoteID, "")
	if err == nil && n.Location != "notes" {
		err = errors.New("in the trash or archive")
	} else if err != nil {
		err = errors.New("hidden, locked or gone")
	}
	r.result("guide", "The Agent guide", err, "restore the note in Bear and remove a tag that hides it, or run bear-bridge setup, which uses another note with this title or makes a new one")
	if err == nil && len(n.Content) > 2000 {
		e.warn("guide", "The Agent guide is long. Some agents read only the first 2,000 characters.")
	}
}

func (e *Env) probe(ctx context.Context, url, problem string) error {
	res, err := e.fetch(ctx, url)
	if err != nil || res.StatusCode != 200 {
		return errors.New(problem)
	}
	return nil
}

// doctorCloudflare runs the steps of setup without changing anything.
func (e *Env) doctorCloudflare(ctx context.Context, r *report, c config.Config) error {
	cf, err := e.connect(ctx, "bear-bridge doctor", doctorPermissions())
	if err != nil {
		return err
	}
	cf.ReadOnly = true
	e.UI.Section("At Cloudflare")
	const fix = "run: bear-bridge setup"
	id := c.Cloudflare
	door := cf.DoorOf(id.AccountID, id.ZoneID, c.Host)
	var pin string
	if !r.check("cf_pin", "Cloudflare: login with a one-time code", func() (err error) { pin, err = cf.EnsureOneTimePIN(ctx, id.AccountID); return }, fix) {
		return nil
	}
	r.check("cf_login", "Cloudflare: Access application", func() error {
		_, audience, err := cf.EnsureApp(ctx, id.AccountID, c.Host, id.AppID, pin, c.SessionDays)
		if err == nil && audience != c.Audience {
			err = errors.New("it was created anew")
		}
		return err
	}, fix)
	if len(c.AllowedEmails) > 0 {
		r.check("cf_owner", "Cloudflare: only you may sign in", func() error {
			others, err := cf.EnsureOwner(ctx, id.AccountID, id.AppID, c.AllowedEmails[0])
			if err == nil && len(others) > 0 {
				err = fmt.Errorf("other policies let callers in: %s", strings.Join(others, ", "))
			}
			return err
		}, fix+", and remove policies you do not know")
	}
	for _, t := range c.ServiceTokens {
		r.check("cf_bot", "Cloudflare: token "+t.Name, func() error { return cf.EnsureToken(ctx, id.AccountID, id.AppID, t.Name, t.ID) }, fix)
	}
	r.check("cf_line", "Cloudflare: private line", func() error {
		if _, err := cf.EnsureTunnel(ctx, id.AccountID, c.Host, id.TunnelID); err != nil {
			return err
		}
		if id.Worker == "" {
			return cf.PointTunnel(ctx, id.AccountID, id.TunnelID, c.Host, "http://"+c.Listen)
		}
		_, port, err := net.SplitHostPort(c.Listen)
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(port)
		if err != nil {
			return err
		}
		if _, err := cf.EnsureService(ctx, id.AccountID, c.Host, id.ServiceID, id.TunnelID, n); err != nil {
			return err
		}
		if public, err := cf.TunnelIsPublic(ctx, id.AccountID, id.TunnelID); err != nil || !public {
			return err
		}
		return errors.New("the tunnel has an address of its own")
	}, fix)
	if id.Worker == "" {
		r.check("cf_noindex", "Cloudflare: search engines are told to stay away", func() error { return cf.EnsureNoIndex(ctx, id.ZoneID, c.Host) }, fix)
		return nil
	}
	r.check("cf_door", "Cloudflare: front door", func() error { return cf.EnsureWorker(ctx, door, id.ServiceID, e.Worker) }, fix)
	r.check("cf_address", "Cloudflare: address", func() error { return cf.OpenDoor(ctx, door, id.TunnelID) }, fix)
	return nil
}
