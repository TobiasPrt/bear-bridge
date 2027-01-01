package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/bridge"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/history"
)

// ErrProblems means that doctor found something to fix.
var ErrProblems = errors.New("there is something to fix, see above")

type report struct {
	e        *Env
	problems int
}

// check prints one line, and what to do when it is not fine.
func (r *report) check(what string, err error, fix string) bool {
	if err == nil {
		r.e.done("%s", what)
		return true
	}
	r.problems++
	r.e.say("  ✗ %s: %s", what, err)
	r.e.say("      → %s", fix)
	return false
}

// checkJob is check for a job that listens on a port. When another program has
// the port, a restart does not help, but setup picks a new one.
func (r *report) checkJob(ctx context.Context, what, label, addr string, err error, fix string) {
	if taken := r.e.taken(ctx, label, addr); taken != nil {
		err, fix = taken, "run: bear-bridge setup (it picks a free port)"
	}
	r.check(what, err, fix)
}

// Doctor checks the whole chain. With atCloudflare it also compares the
// settings there, which needs an API token. It changes nothing.
func (e *Env) Doctor(ctx context.Context, atCloudflare bool) error {
	r := &report{e: e}
	e.say("bear-bridge %s", e.Version)
	c, err := e.Dir.Load()
	if !r.check("Settings", err, "run: bear-bridge setup") {
		return ErrProblems
	}
	r.check("Secrets are readable by you only", e.modes(), "run: bear-bridge setup")
	e.doctorBear(ctx, r, c)
	r.check("History of changes", (history.Store{Dir: e.Dir.History()}).Check(ctx),
		"changes are refused until this works; free disk space, check git (xcode-select --install), then run: bear-bridge restart")
	for _, a := range agents {
		_, err := e.Run(ctx, "/bin/launchctl", "print", fmt.Sprintf("gui/%d/%s", e.UID, a.label))
		if err != nil {
			err = errors.New("not loaded")
		}
		r.check("Background job: "+a.what, err, "run: bear-bridge setup")
	}
	r.checkJob(ctx, "The bridge answers on this Mac and refuses strangers", serverLabel, c.Listen, e.probeLocal(ctx, c),
		"run: bear-bridge restart; if that does not help, look into "+e.Dir.Logs())
	r.checkJob(ctx, "The tunnel is connected", tunnelLabel, c.TunnelMetrics, e.probe(ctx, "http://"+c.TunnelMetrics+"/ready", "not connected"),
		"check the internet connection, then run: bear-bridge restart; its log is in "+e.Dir.Logs())
	r.check("Cloudflare's signing keys can be read", e.probe(ctx, c.TeamDomain+"/cdn-cgi/access/certs", "no answer"),
		"check the internet connection; if the team name was changed at Cloudflare, run: bear-bridge setup")
	r.check("The address asks for a login and stays out of search engines", errors.Join(e.probePublic(ctx, c)...), "run: bear-bridge setup")
	for _, t := range c.ServiceTokens {
		var err error
		if left := time.Until(t.Expires); left < 30*24*time.Hour {
			err = fmt.Errorf("ends on %s", t.Expires.Format("2 January 2006"))
		}
		r.check("Token "+t.Name, err, fmt.Sprintf("run: bear-bridge token remove %s, then: bear-bridge token add %s", t.Name, t.Name))
	}
	if atCloudflare {
		if err := e.doctorCloudflare(ctx, r, c); err != nil {
			return err
		}
	}
	e.say("")
	if r.problems > 0 {
		return ErrProblems
	}
	e.say("Everything works. Address: %s", address(c))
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
		r.check("Bear", errors.New("not installed"), "install Bear from the App Store, open it once and turn on sync")
		return
	}
	var err error
	if !bearRunning(ctx, e) {
		err = errors.New("not running, so notes do not sync")
	}
	r.check("Bear is running", err, "run: bear-bridge restart")
	if !r.check("Bear's notes can be read", e.readBear(ctx, c), "open Bear, switch its app lock off, and update Bear and bear-bridge") {
		return
	}
	s, err := e.bear(c).Open(ctx)
	if err != nil {
		return
	}
	defer s.Close()
	if tools, err := s.Tools(ctx); err == nil {
		if _, unknown := bridge.Review(tools); len(unknown) > 0 {
			e.warn("This Bear offers something new that stays off: %s", strings.Join(unknown, ", "))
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
	r.check("The Agent guide", err, "restore the note in Bear and remove a tag that hides it, or run bear-bridge setup for a new one")
	if err == nil && len(n.Content) > 2000 {
		e.warn("The Agent guide is long. Some agents read only the first 2,000 characters.")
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
	cf, err := e.apiToken("bear-bridge doctor", doctorPermissions())
	if err != nil {
		return err
	}
	cf.ReadOnly = true
	const fix = "run: bear-bridge setup"
	id := c.Cloudflare
	pin, err := cf.EnsureOneTimePIN(ctx, id.AccountID)
	if !r.check("Cloudflare: login with a one-time code", err, fix) {
		return nil
	}
	_, audience, err := cf.EnsureApp(ctx, id.AccountID, c.Host, id.AppID, pin, c.SessionDays)
	if err == nil && audience != c.Audience {
		err = errors.New("it was created anew")
	}
	r.check("Cloudflare: Access application", err, fix)
	if len(c.AllowedEmails) > 0 {
		others, err := cf.EnsureOwner(ctx, id.AccountID, id.AppID, c.AllowedEmails[0])
		if err == nil && len(others) > 0 {
			err = fmt.Errorf("other policies let callers in: %s", strings.Join(others, ", "))
		}
		r.check("Cloudflare: only you may sign in", err, fix+", and remove policies you do not know")
	}
	for _, t := range c.ServiceTokens {
		r.check("Cloudflare: token "+t.Name, cf.EnsureToken(ctx, id.AccountID, id.AppID, t.Name, t.ID), fix)
	}
	_, err = cf.EnsureTunnel(ctx, id.AccountID, c.Host, id.TunnelID, "http://"+c.Listen)
	r.check("Cloudflare: tunnel", err, fix)
	r.check("Cloudflare: DNS record", cf.EnsureDNS(ctx, id.ZoneID, c.Host, id.TunnelID), fix)
	r.check("Cloudflare: search engines are told to stay away", cf.EnsureNoIndex(ctx, id.ZoneID, c.Host), fix)
	return nil
}
