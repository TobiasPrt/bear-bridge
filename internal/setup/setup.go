package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/history"
)

// How long a sign-in can last. The README says the same.
const (
	DefaultSessionDays = 30
	MaxSessionDays     = 365
)

// SetupPermissions is what the API token of setup needs. The README lists the
// same.
var SetupPermissions = []string{
	"Account · Cloudflare Tunnel · Edit",
	"Account · Access: Apps and Policies · Edit",
	"Account · Access: Organizations, Identity Providers, and Groups · Edit",
	"Zone · Zone · Read",
	"Zone · DNS · Edit",
	"Zone · Transform Rules · Edit",
}

// doctorPermissions is the same without the right to change anything.
func doctorPermissions() []string {
	var list []string
	for _, p := range SetupPermissions {
		list = append(list, strings.Replace(p, "· Edit", "· Read", 1))
	}
	return list
}

// Setup installs the bridge. It can run again at any time: it keeps what is
// right and repairs the rest.
func (e *Env) Setup(ctx context.Context) error {
	c, err := e.Dir.Read()
	again := c.Host != ""
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if c.Listen == "" {
		c.Listen = config.DefaultListen
	}
	if c.TunnelMetrics == "" {
		c.TunnelMetrics = config.DefaultMetrics
	}
	if c.ExcludeTags == nil {
		c.ExcludeTags = &[]string{config.PrivateTag}
	}
	if err := config.CheckLoopback(c.Listen); err != nil {
		return err
	}

	e.UI.Title("bear-bridge", e.Version, "Put your Bear notes online for your agents, behind a login.")
	if again {
		e.UI.Text("There is a setup on this Mac already. Press Enter to keep a value.")
	}

	e.UI.Step(1, 5, "This Mac")
	cloudflared, err := e.checkMac(ctx, c, again)
	if err != nil {
		return err
	}

	if err := e.pickPorts(ctx, &c); err != nil {
		return err
	}

	e.UI.Step(2, 5, "Your choices")
	if err := e.questions(&c); err != nil {
		return err
	}

	e.UI.Step(3, 5, "Cloudflare")
	cf, err := e.apiToken("bear-bridge setup", SetupPermissions)
	if err != nil {
		return err
	}
	if err := e.cloudflare(ctx, cf, &c); err != nil {
		return err
	}

	e.UI.Step(4, 5, "Install on this Mac")
	if err := e.install(ctx, &c, cloudflared); err != nil {
		return err
	}

	e.UI.Step(5, 5, "Try it")
	works := e.tryOut(ctx, c)

	e.UI.Gap()
	if err := errors.Join(e.taken(ctx, serverLabel, c.Listen), e.taken(ctx, tunnelLabel, c.TunnelMetrics)); err != nil {
		e.UI.Strong("Everything is installed, but another program took a port of bear-bridge meanwhile.")
		e.UI.Text("Run this again, it picks a free port: bear-bridge setup")
	} else if !works {
		e.UI.Strong("Everything is installed, but the address does not answer as expected yet.")
		e.UI.Text("Wait two minutes and run: bear-bridge doctor")
	} else {
		e.UI.Strong("Done. Your notes are at this address:")
	}
	e.UI.Gap()
	e.UI.Copy("", address(c))
	e.UI.Section("Connect your agents")
	e.UI.Item("Claude (web, phone)", "Open Connectors, add a custom connector and paste the address")
	e.UI.Copy("Claude Code", "claude mcp add --transport http bear "+address(c))
	e.UI.Item("Grok (web, phone)", "Add a custom connector with the address")
	e.UI.Copy("Unattended bots", "bear-bridge token add")
	e.UI.Section("Next")
	e.UI.Text("Edit the note \"Agent guide\" in Bear. Every agent gets its text.")
	e.UI.Text("You can delete the Cloudflare API token now.")
	e.UI.End()
	return nil
}

func address(c config.Config) string { return "https://" + c.Host + "/mcp" }

// checkMac checks what setup cannot install by itself.
func (e *Env) checkMac(ctx context.Context, c config.Config, again bool) (cloudflared string, err error) {
	for {
		if _, err := os.Stat(c.CLI()); err == nil {
			break
		}
		e.UI.Warn("Bear is not installed on this Mac (version 3.0.8 or newer is needed).")
		e.open("https://apps.apple.com/app/bear-markdown-notes/id1091189122")
		if err := e.pause("Install Bear and open it once."); err != nil {
			return "", err
		}
	}
	if !again {
		e.UI.Text("Check in Bear's settings: Bear Pro is active, iCloud sync is on, and the app lock is off.")
		if err := e.pause("Without these, agents see old notes or none."); err != nil {
			return "", err
		}
	}
	if err := e.KeepBear(ctx, c); err != nil {
		return "", err
	}
	for {
		err := e.waiting("Read from Bear", func() error { return e.readBear(ctx, c) })
		if err == nil {
			break
		}
		e.UI.Warn("Bear does not let its notes be read: %s", err)
		if err := e.pause("Open Bear, switch its app lock off and update it."); err != nil {
			return "", err
		}
	}
	e.UI.Done("Bear is running and can be read")
	if cloudflared, err = e.Look("cloudflared"); err != nil {
		return "", errors.New("cloudflared is not installed, run: brew install cloudflared")
	}
	e.UI.Done("cloudflared is installed")
	if _, err := e.Run(ctx, "git", "--version"); err != nil {
		return "", errors.New("git is not installed, run: xcode-select --install")
	}
	e.UI.Done("git is installed")
	return cloudflared, nil
}

// readBear asks for a number of notes only, never for their text.
func (e *Env) readBear(ctx context.Context, c config.Config) error {
	s, err := e.bear(c).Open(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	tools, err := s.Tools(ctx)
	if err != nil {
		return err
	}
	if missing, _ := bridge.Review(tools); len(missing) > 0 {
		return fmt.Errorf("this version of Bear lacks %s", strings.Join(missing, ", "))
	}
	return s.Do(ctx, "list_notes", map[string]any{"limit": 0}, nil)
}

var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func (e *Env) questions(c *config.Config) error {
	host, err := e.askUntil("Address for your notes, on a domain you have at Cloudflare (such as bear.example.com)", c.Host, func(s string) error {
		s = strings.ToLower(s)
		if !hostName.MatchString(s) || strings.Count(s, ".") < 2 {
			return errors.New("Enter a name below your domain, without https://, such as bear.example.com")
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.Host = strings.ToLower(host)

	preset := ""
	if len(c.AllowedEmails) > 0 {
		preset = c.AllowedEmails[0]
	}
	email, err := e.askUntil("Your email address. Only it may sign in, with a code sent to it", preset, func(s string) error {
		if a, err := mail.ParseAddress(s); err != nil || a.Address != s {
			return errors.New("That is not an email address")
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.AllowedEmails = []string{email}

	if c.SessionDays == 0 {
		c.SessionDays = DefaultSessionDays
	}
	days, err := e.askUntil("Days until you have to sign in again (such as 30 or 180)", strconv.Itoa(c.SessionDays), func(s string) error {
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > MaxSessionDays {
			return fmt.Errorf("Enter a number from 1 to %d", MaxSessionDays)
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.SessionDays, _ = strconv.Atoi(days)
	return nil
}

// cloudflare creates everything at Cloudflare. The login comes before the DNS
// record, so that the address is never reachable without it.
func (e *Env) cloudflare(ctx context.Context, cf *cloudflare.Client, c *config.Config) error {
	stop := e.UI.Wait("Find the domain")
	zone, err := cf.FindZone(ctx, c.Host)
	stop()
	if errors.Is(err, cloudflare.ErrNoZone) {
		return fmt.Errorf("%w: add the domain to Cloudflare first, or let the token cover it", err)
	}
	if err != nil {
		return explain("Domain", err)
	}
	if c.Host == zone.Name || strings.Count(strings.TrimSuffix(c.Host, "."+zone.Name), ".") > 0 {
		return fmt.Errorf("the address must be exactly one level below %s: Cloudflare's free certificate covers only that", zone.Name)
	}
	if c.Cloudflare.ZoneID != zone.ID {
		c.Cloudflare = config.Cloudflare{}
	}
	c.Cloudflare.AccountID, c.Cloudflare.ZoneID = zone.AccountID, zone.ID
	account := zone.AccountID
	e.UI.Done("Domain %s found", zone.Name)

	for {
		stop := e.UI.Wait("Look for Zero Trust")
		c.TeamDomain, err = cf.TeamDomain(ctx, account)
		stop()
		if !errors.Is(err, cloudflare.ErrNoOrganization) {
			break
		}
		e.UI.Warn("Zero Trust is not switched on for this Cloudflare account. The free plan is enough.")
		e.open("https://one.dash.cloudflare.com/")
		if err := e.pause("Choose a team name and the Free plan there."); err != nil {
			return err
		}
	}
	if err != nil {
		return explain("Zero Trust", err)
	}
	e.UI.Done("Zero Trust is on")

	// step runs one Ensure function and says what it did. When something else
	// uses the address, the owner decides: bear-bridge never replaces it.
	step := func(what string, run func() error) error {
		for {
			before := cf.Changes
			err := e.waiting(what, run)
			var conflict *cloudflare.Conflict
			if errors.As(err, &conflict) {
				e.UI.Warn("%s %s. bear-bridge did not create it and leaves it alone.", upper(conflict.What), "already uses "+c.Host)
				if err := e.pause("Delete it in the Cloudflare dashboard, or stop with Ctrl-C and choose another address."); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return explain(what, err)
			}
			if cf.Changes > before {
				e.UI.Done("%s: set up", what)
			} else {
				e.UI.Done("%s: already right", what)
			}
			return nil
		}
	}

	var pin, tunnel string
	var others []string
	steps := []struct {
		what string
		run  func() error
	}{
		{"Login with a one-time code", func() (err error) { pin, err = cf.EnsureOneTimePIN(ctx, account); return }},
		{"Access application with sign-in for agents", func() (err error) {
			c.Cloudflare.AppID, c.Audience, err = cf.EnsureApp(ctx, account, c.Host, c.Cloudflare.AppID, pin, c.SessionDays)
			return
		}},
		{"Only your email address may sign in", func() (err error) {
			others, err = cf.EnsureOwner(ctx, account, c.Cloudflare.AppID, c.AllowedEmails[0])
			return
		}},
		{"Tunnel to this Mac", func() (err error) {
			tunnel, err = cf.EnsureTunnel(ctx, account, c.Host, c.Cloudflare.TunnelID, "http://"+c.Listen)
			return
		}},
		{"Address kept out of search engines", func() error { return cf.EnsureNoIndex(ctx, zone.ID, c.Host) }},
		{"DNS record", func() error { return cf.EnsureDNS(ctx, zone.ID, c.Host, tunnel) }},
	}
	for _, s := range steps {
		if err := step(s.what, s.run); err != nil {
			return err
		}
	}
	c.Cloudflare.TunnelID = tunnel
	for _, p := range others {
		e.UI.Warn("The Access policy %q is not from bear-bridge. It may let others in; check it in the dashboard.", p)
	}
	for _, t := range c.ServiceTokens {
		if err := cf.EnsureToken(ctx, account, c.Cloudflare.AppID, t.Name, t.ID); err != nil {
			e.UI.Warn("The token %q could not be checked. If its bot is refused, run: bear-bridge token remove %s, then add it again.", t.Name, t.Name)
		}
	}

	stop = e.UI.Wait("Get the key of the tunnel")
	key, err := cf.TunnelToken(ctx, account, tunnel)
	stop()
	if err != nil {
		return explain("Tunnel key", err)
	}
	return e.Dir.WriteSecret(e.Dir.TunnelToken(), []byte(key+"\n"))
}

func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func (e *Env) install(ctx context.Context, c *config.Config, cloudflared string) error {
	stop := e.UI.Wait("Note \"Agent guide\"")
	made, err := e.ensureGuide(ctx, c)
	stop()
	if err != nil {
		return err
	}
	if made {
		e.UI.Done("Note \"Agent guide\" created in Bear")
	} else {
		e.UI.Done("Note \"Agent guide\" is there")
	}
	if err := e.Dir.Save(*c); err != nil {
		return err
	}
	if _, err := e.Dir.Load(); err != nil {
		return err
	}
	e.UI.Done("Settings saved in %s", short(e.Dir.Config()))
	if err := (history.Store{Dir: e.Dir.History()}).Init(ctx); err != nil {
		return err
	}
	// cloudflared would otherwise read a config of the owner's other tunnels.
	if err := e.Dir.WriteSecret(e.Dir.TunnelConfig(), []byte("# Written by bear-bridge. The tunnel's settings are at Cloudflare.\nno-autoupdate: true\n")); err != nil {
		return err
	}
	err = e.waiting("Start bridge, tunnel and Bear", func() error { return e.installAgents(ctx, *c, cloudflared) })
	if err != nil {
		return err
	}
	e.UI.Done("Bridge, tunnel and Bear start by themselves from now on")
	return nil
}

// ensureGuide creates the guide note, unless the one in the config is still
// readable. It never takes over another note with the same title.
func (e *Env) ensureGuide(ctx context.Context, c *config.Config) (made bool, err error) {
	s, err := bridge.GuideClient(*c).Open(ctx)
	if err != nil {
		return false, err
	}
	defer s.Close()
	if c.GuideNoteID != "" {
		if n, err := s.Get(ctx, c.GuideNoteID, ""); err == nil && n.Location == "notes" {
			return false, nil
		}
		e.UI.Warn("The old guide note is in the trash, hidden or gone. A new one is created.")
	}
	var note struct{ ID string }
	if err := s.Do(ctx, "create_note", map[string]any{"content": e.Guide}, &note); err != nil {
		return false, fmt.Errorf("the guide note could not be created: %w", err)
	}
	if note.ID == "" {
		return false, errors.New("the guide note could not be created")
	}
	c.GuideNoteID = note.ID
	return true, nil
}

func (e *Env) tryOut(ctx context.Context, c config.Config) bool {
	local := func() error { return e.probeLocal(ctx, c) }
	public := func() error { return errors.Join(e.probePublic(ctx, c)...) }
	ok := true
	for _, p := range []struct {
		what  string
		tries int
		check func() error
	}{
		{"The bridge answers on this Mac and refuses strangers", 20, local},
		{"The address answers and asks for a login", 60, public},
	} {
		var err error
		stop := e.UI.Wait(p.what)
		for range p.tries {
			if err = p.check(); err == nil {
				break
			}
			e.Sleep(2 * time.Second)
		}
		stop()
		if err != nil {
			ok = false
			e.UI.Warn("%s: %s", p.what, strings.ReplaceAll(err.Error(), "\n", "; "))
			continue
		}
		e.UI.Done("%s", p.what)
	}
	return ok
}

// probeLocal asks the bridge without a login. It must refuse.
func (e *Env) probeLocal(ctx context.Context, c config.Config) error {
	res, err := e.fetch(ctx, "http://"+c.Listen+"/mcp")
	if err != nil {
		return errors.New("it does not answer")
	}
	version := res.Header.Get(bridge.VersionHeader)
	switch {
	case version == "":
		return fmt.Errorf("another program answers on %s", c.Listen)
	case res.StatusCode != http.StatusUnauthorized:
		return fmt.Errorf("it answers %d instead of refusing", res.StatusCode)
	case version != e.Version:
		return fmt.Errorf("version %s is running, but %s is installed; run: bear-bridge restart", version, e.Version)
	}
	return nil
}

// probePublic asks the public address without a login, like a stranger.
func (e *Env) probePublic(ctx context.Context, c config.Config) []error {
	res, err := e.fetch(ctx, address(c))
	if err != nil {
		return []error{errors.New("it cannot be reached")}
	}
	var bad []error
	challenge := strings.Join(res.Header.Values("WWW-Authenticate"), " ")
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(challenge, `realm="OAuth"`) || res.Header.Get(bridge.VersionHeader) != "" {
		bad = append(bad, fmt.Errorf("Cloudflare does not ask for a login there (answer %d)", res.StatusCode))
	}
	if !strings.Contains(res.Header.Get("X-Robots-Tag"), "noindex") {
		bad = append(bad, errors.New("the answer does not tell search engines to stay away"))
	}
	return bad
}

func (e *Env) fetch(ctx context.Context, url string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "bear-bridge")
	res, err := e.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	return res, nil
}

func without(tokens []config.ServiceToken, name string) []config.ServiceToken {
	return slices.DeleteFunc(slices.Clone(tokens), func(t config.ServiceToken) bool { return t.Name == name })
}
