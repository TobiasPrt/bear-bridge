package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/history"
)

// installation is the part of setup that changes things. It goes from the
// inside to the outside: the address is opened last, when the login is there and
// the Mac answers.
type installation struct {
	e           *Env
	cf          *cloudflare.Client
	c           *config.Config
	before      config.Config // what was there
	cloudflared string

	door   cloudflare.Door
	direct bool        // the address leads straight into the tunnel, as before 1.0
	moved  bool        // there was another address before
	safe   atomic.Bool // the address works, on the one way or on the other
}

func (j *installation) run(ctx context.Context) error {
	id := &j.c.Cloudflare
	j.door = j.cf.DoorOf(id.AccountID, id.ZoneID, j.c.Host)
	for _, s := range []struct {
		id, what string
		run      func(context.Context) error
	}{
		{"line", "Private line to this Mac", j.line},
		{"login", "Login, for your email address only", j.login},
		{"guide", "Note \"Agent guide\" in Bear", j.guide},
		{"start", "Start with this Mac", j.startJobs},
		{"door", "Front door", j.open},
	} {
		if err := j.part(ctx, s.id, s.what, s.run); err != nil {
			if s.id == "door" && j.direct {
				return j.moveBack(ctx, err)
			}
			return err
		}
	}
	return nil
}

// part runs one part and says how it went. When something else uses the
// address, the owner decides: bear-bridge never replaces it.
func (j *installation) part(ctx context.Context, id, what string, run func(context.Context) error) error {
	e := j.e
	for {
		changes := j.cf.Changes
		err := e.waiting(id, what, func() error { return run(ctx) })
		var conflict *cloudflare.Conflict
		if errors.As(err, &conflict) {
			e.warn(id, "%s already uses %s. bear-bridge did not create it and leaves it alone.", upper(conflict.What), j.c.Host)
			if err := e.pause(ctx, "conflict", "Delete it in the Cloudflare dashboard, or stop with Ctrl-C and choose another address."); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			e.tell(id, stateFailed, what, object{"error": e.why(err).Error()})
			return e.explain(what, err)
		}
		switch {
		case id == "guide" || id == "start":
			e.done(id, "%s", what)
		case j.cf.Changes > changes:
			e.done(id, "%s: set up", what)
		default:
			e.done(id, "%s: already right", what)
		}
		return nil
	}
}

// keep saves what is known so far, when there was no setup before. So a run that
// is cut off leaves nothing behind that the next one does not know.
func (j *installation) keep() error {
	if j.before.Audience != "" {
		return nil
	}
	return j.e.Dir.Save(*j.c)
}

// line makes the private way from the front door to this Mac.
func (j *installation) line(ctx context.Context) (err error) {
	id := &j.c.Cloudflare
	if err := j.keep(); err != nil {
		return err
	}
	if id.TunnelID, err = j.cf.EnsureTunnel(ctx, id.AccountID, j.c.Host, j.before.Cloudflare.TunnelID); err != nil {
		return err
	}
	public, err := j.cf.TunnelIsPublic(ctx, id.AccountID, id.TunnelID)
	if err != nil {
		return err
	}
	j.moved = j.before.Host != "" && j.before.Host != j.c.Host
	if j.direct = public && !j.moved; j.direct {
		// The old way keeps working until the new one is tested.
		if err := j.cf.PointTunnel(ctx, id.AccountID, id.TunnelID, j.c.Host, "http://"+j.c.Listen); err != nil {
			return err
		}
	}
	_, port, err := net.SplitHostPort(j.c.Listen)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return err
	}
	if id.ServiceID, err = j.cf.EnsureService(ctx, id.AccountID, j.c.Host, j.before.Cloudflare.ServiceID, id.TunnelID, n); err != nil {
		return err
	}
	if j.moved {
		// The login moves to the new address next, so the old one closes first.
		old := j.before.Cloudflare
		if err := j.cf.CloseDoor(ctx, j.cf.DoorOf(id.AccountID, old.ZoneID, j.before.Host), old.ServiceID, old.TunnelID); err != nil {
			return err
		}
		if public {
			if err := j.cf.CloseTunnel(ctx, id.AccountID, id.TunnelID); err != nil {
				return err
			}
		}
	}
	key, err := j.cf.TunnelToken(ctx, id.AccountID, id.TunnelID)
	if err != nil {
		return err
	}
	if err := j.e.Dir.WriteSecret(j.e.Dir.TunnelToken(), []byte(key+"\n")); err != nil {
		return err
	}
	return j.keep()
}

// login makes the login that asks everybody at the address.
func (j *installation) login(ctx context.Context) error {
	id := &j.c.Cloudflare
	pin, err := j.cf.EnsureOneTimePIN(ctx, id.AccountID)
	if err != nil {
		return err
	}
	if id.AppID, j.c.Audience, err = j.cf.EnsureApp(ctx, id.AccountID, j.c.Host, j.before.Cloudflare.AppID, pin, j.c.SessionDays); err != nil {
		return err
	}
	if old := j.before; j.moved && old.Cloudflare.AppID != "" && old.Cloudflare.AppID != id.AppID {
		// The new address had a login already. The old one has nothing to guard.
		if err := j.cf.RemoveApp(ctx, id.AccountID, old.Host, old.Cloudflare.AppID); err != nil {
			return err
		}
	}
	others, err := j.cf.EnsureOwner(ctx, id.AccountID, id.AppID, j.c.AllowedEmails[0])
	if err != nil {
		return err
	}
	for _, p := range others {
		j.e.warn("policy", "The Access policy %q is not from bear-bridge. It may let others in; check it in the dashboard.", p)
	}
	for _, t := range j.c.ServiceTokens {
		if err := j.cf.EnsureToken(ctx, id.AccountID, id.AppID, t.Name, t.ID); err != nil {
			j.e.warn("bot", "The token %q could not be checked. If its bot is refused, run: bear-bridge token remove %s, then add it again.", t.Name, t.Name)
		}
	}
	// Only the look of the login page: without it, everything works.
	if err := j.cf.EnsureLoginDesign(ctx, id.AccountID); err != nil {
		j.e.warn("login_design", "The login page keeps its plain look, which changes nothing else: %s", oneLine(err))
	}
	return nil
}

func (j *installation) guide(ctx context.Context) error {
	_, err := j.e.ensureGuide(ctx, j.c)
	return err
}

// startJobs saves the settings and starts the background jobs.
func (j *installation) startJobs(ctx context.Context) error {
	e := j.e
	if !j.direct {
		j.behindDoor()
	}
	if err := e.Dir.Save(*j.c); err != nil {
		return err
	}
	if _, err := e.Dir.Load(); err != nil {
		return err
	}
	store := history.Store{Dir: e.Dir.History()}
	if err := store.Init(ctx); err != nil {
		return err
	}
	// The bridge tries it at each start too, so this stops nothing.
	if n, err := store.Import(ctx); err != nil {
		e.warn("history", "The undo history of the older version is not copied completely: %s", err)
	} else if n > 0 {
		e.done("history", "Undo history of the older version copied: %d versions", n)
	}
	// cloudflared would otherwise read a config of the owner's other tunnels.
	if j.direct {
		// Ctrl-C must not leave the address on half of the way.
		e.atEnd(func(ctx context.Context) {
			if !j.safe.Load() {
				_ = j.goBack(ctx)
			}
		})
	}
	if err := e.Dir.WriteSecret(e.Dir.TunnelConfig(), []byte("# Written by bear-bridge. The tunnel's settings are at Cloudflare.\nno-autoupdate: true\n")); err != nil {
		return err
	}
	return e.installAgents(ctx, *j.c, j.cloudflared, true)
}

// behindDoor notes that the address leads to the front door.
func (j *installation) behindDoor() {
	j.c.Cloudflare.Worker, j.c.Cloudflare.Version = j.door.Script, j.e.settingsVersion()
}

var errLine = errors.New("the tunnel does not connect. Your network has to allow outgoing UDP traffic to port 7844")

// open makes the address reachable, behind the login.
func (j *installation) open(ctx context.Context) error {
	if j.direct {
		// Without a line the new way cannot work, and the old one still might.
		if err := j.connected(ctx); err != nil {
			return err
		}
	}
	if err := j.cf.EnsureWorker(ctx, j.door, j.c.Cloudflare.ServiceID, j.e.Worker); err != nil {
		return err
	}
	return j.cf.OpenDoor(ctx, j.door, j.c.Cloudflare.TunnelID)
}

func (j *installation) connected(ctx context.Context) error {
	for range 30 {
		if j.e.probe(ctx, "http://"+j.c.TunnelMetrics+"/ready", "") == nil {
			return nil
		}
		j.e.Sleep(time.Second)
	}
	return errLine
}

// try tests everything like a stranger, and the whole way with a login that
// only the test has.
func (j *installation) try(ctx context.Context, fresh bool) (works bool, err error) {
	e, id := j.e, j.c.Cloudflare
	var login cloudflare.ServiceToken
	e.atEnd(func(ctx context.Context) {
		if err := j.cf.EndTest(ctx, id.AccountID, id.AppID, j.c.Host); err != nil {
			e.UI.Warn("The login of the test is still at Cloudflare. It opens nothing and ends within an hour.")
		}
	})
	tries := 60
	if fresh {
		tries = 180 // Cloudflare makes the certificate for a new name first
	}
	works = true
	var last error
	for _, p := range []struct {
		id, what string
		tries    int
		check    func() error
	}{
		{"local", "The bridge answers on this Mac and refuses strangers", 20, func() error { return e.probeLocal(ctx, *j.c) }},
		{"line_test", "The private line is connected", 1, func() error { return j.connected(ctx) }},
		{"public", "The address answers and asks for a login", tries, func() error { return errors.Join(e.probePublic(ctx, *j.c)...) }},
		{"way", "After the login, the address leads to this Mac", tries, func() (err error) {
			if login.ID == "" {
				if login, err = j.cf.StartTest(ctx, id.AccountID, id.AppID, j.c.Host); err != nil {
					return problem{e.explain("Test login", err)}
				}
			}
			return e.probeWay(ctx, *j.c, login)
		}},
	} {
		err := e.waiting(p.id, p.what, func() (err error) {
			for range p.tries {
				if err = p.check(); err == nil || !invalid(err) {
					return err
				}
				e.Sleep(2 * time.Second)
			}
			return err
		})
		if err != nil {
			works, last = false, err
			e.warn(p.id, "%s: %s", p.what, oneLine(err))
			break // what comes after it cannot work either
		}
		e.done(p.id, "%s", p.what)
	}
	if !j.direct {
		return works, nil
	}
	if !works {
		return false, j.moveBack(ctx, last)
	}
	// The new way works, so the old one is closed.
	j.safe.Store(true)
	if err := e.waiting("old_way", "Close the old way", func() error { return j.cf.CloseTunnel(ctx, id.AccountID, id.TunnelID) }); err != nil {
		e.warn("old_way", "The old way into the tunnel is still there, behind the same login. Run bear-bridge setup again to close it.")
		return true, nil
	}
	e.done("old_way", "Your address is behind the new front door")
	j.behindDoor()
	return true, e.Dir.Save(*j.c)
}

func (j *installation) goBack(ctx context.Context) error {
	return errors.Join(
		j.cf.RemoveRoute(ctx, j.door),
		// The old way also works without QUIC.
		j.e.writeAgent(tunnelJob, *j.c, j.cloudflared, false),
		j.e.startAgent(ctx, tunnelJob),
	)
}

// moveBack lets an address from before version 1.0 lead into the tunnel again.
func (j *installation) moveBack(ctx context.Context, why error) error {
	e := j.e
	j.safe.Store(true) // whatever comes out of it, once is enough
	err := e.waiting("old_way", "Go back to the old way", func() error { return j.goBack(ctx) })
	if err != nil {
		e.warn("old_way", "%s", oneLine(err))
		return fmt.Errorf("the new way to this Mac did not work, and going back failed too; run \"bear-bridge setup\" again: %w", why)
	}
	return fmt.Errorf("%w. Your notes, bots and history are unchanged. Reason: %w. Run \"bear-bridge setup\" to try again", ErrMovedBack, why)
}
