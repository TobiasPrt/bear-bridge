package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear"
	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// How long a sign-in can last. The README says the same.
const (
	DefaultSessionDays = 30
	MaxSessionDays     = 365
)

// SetupPermissions is what the API token of setup and remove needs. The README
// lists the same.
var SetupPermissions = []string{
	"Account · Workers Scripts · Edit",
	"Account · Connectivity Directory · Admin",
	"Account · Cloudflare Tunnel · Edit",
	"Account · Access: Apps and Policies · Edit",
	"Account · Access: Organizations, Identity Providers, and Groups · Edit",
	"Account · Access: Service Tokens · Edit",
	"Account · Account Settings · Read",
	"Zone · Zone · Read",
	"Zone · DNS · Edit",
	"Zone · Workers Routes · Edit",
	"Zone · Transform Rules · Edit",
}

// doctorPermissions is the same without the right to change anything.
func doctorPermissions() []string {
	var list []string
	for _, p := range SetupPermissions {
		p = strings.Replace(p, "· Edit", "· Read", 1)
		list = append(list, strings.Replace(p, "· Admin", "· Read", 1))
	}
	return list
}

// ErrMovedBack means that an address from before version 1.0 could not be moved
// behind the front door, and works as before.
var ErrMovedBack = errors.New("the new way to this Mac did not work, so your address works as before")

// Help says where to ask when something goes wrong.
const Help = "Need help? Write to bear-bridge@grzzly-enterprises.com or open github.com/TobiasPrt/bear-bridge/issues"

// settingsVersion names what this version sets at Cloudflare beyond the
// owner's choices.
func (e *Env) settingsVersion() string {
	sum := sha256.Sum256([]byte(e.Worker + strings.Join(cloudflare.RedirectURIs, "\n")))
	return hex.EncodeToString(sum[:6])
}

// Setup installs the bridge. It can run again at any time: it keeps what is
// right and repairs the rest.
func (e *Env) Setup(ctx context.Context) error {
	defer e.Close()
	before, err := e.read()
	again := before.Host != ""
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	c := before
	if c.Listen == "" {
		c.Listen = config.DefaultListen
		if e.Instance.Listen != "" {
			c.Listen = e.Instance.Listen
		}
	}
	if c.TunnelMetrics == "" {
		c.TunnelMetrics = config.DefaultMetrics
		if e.Instance.Metrics != "" {
			c.TunnelMetrics = e.Instance.Metrics
		}
	}
	if c.ExcludeTags == nil {
		c.ExcludeTags = &[]string{config.PrivateTag}
	}
	if err := config.CheckLoopback(c.Listen); err != nil {
		return err
	}

	e.start("setup", "Put your Bear notes online for your agents, behind a login.", object{"again": again})
	if again {
		e.UI.Text("There is a setup on this Mac already. Press Enter to keep a value.")
	}

	e.step(1, 5, "mac", "This Mac")
	cloudflared, err := e.checkMac(ctx, c, again)
	if err != nil {
		return err
	}
	if err := e.pickPorts(ctx, &c); err != nil {
		return err
	}

	e.step(2, 5, "cloudflare", "Cloudflare")
	cf, err := e.connect(ctx, "bear-bridge setup", SetupPermissions)
	if err != nil {
		return err
	}
	account, email, err := e.account(ctx, cf, before.Cloudflare.AccountID)
	if err != nil {
		return err
	}
	c.Cloudflare.AccountID = account.ID
	if c.TeamDomain, err = e.zeroTrust(ctx, cf, account.ID); err != nil {
		return err
	}

	e.step(3, 5, "choices", "Your choices")
	fresh, err := e.choices(ctx, cf, &c, before, email)
	if err != nil {
		return err
	}

	e.step(4, 5, "install", "Set up")
	job := &installation{e: e, cf: cf, c: &c, before: before, cloudflared: cloudflared}
	if err := job.run(ctx); err != nil {
		return err
	}

	e.step(5, 5, "test", "Try it")
	works, err := job.try(ctx, fresh)
	if err != nil {
		return err
	}
	e.Close()

	e.UI.Gap()
	if err := errors.Join(e.taken(ctx, serverJob, c.Listen), e.taken(ctx, tunnelJob, c.TunnelMetrics)); err != nil {
		works = false
		e.UI.Strong("Everything is installed, but another program took a port of bear-bridge meanwhile.")
		e.UI.Text("Run this again, it picks a free port: bear-bridge setup")
	} else if !works {
		e.UI.Strong("Everything is installed, but the address does not answer as expected yet.")
		e.UI.Text("Wait two minutes and run: bear-bridge doctor")
		e.UI.Text(Help)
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
	if !e.signedIn {
		e.UI.Text("You can delete the Cloudflare API token now.")
	}
	e.finish(object{"address": address(c), "works": works})
	return nil
}

func address(c config.Config) string { return "https://" + c.Host + "/mcp" }

// checkMac checks what setup cannot install by itself.
func (e *Env) checkMac(ctx context.Context, c config.Config, again bool) (cloudflared string, err error) {
	for {
		if _, err := os.Stat(c.CLI()); err == nil {
			break
		}
		e.warn("bear_installed", "Bear is not installed on this Mac (version 3.0.8 or newer is needed).")
		e.open("bear_installed", appStore)
		if err := e.pause(ctx, "bear_installed", "Install Bear and open it once."); err != nil {
			return "", err
		}
	}
	e.tell("bear_installed", stateDone, "Bear is installed", nil)
	if err := e.KeepBear(ctx, c); err != nil {
		return "", err
	}
	for {
		err := e.waiting("bear_readable", "Read from Bear", func() error { return e.readBear(ctx, c) })
		if err == nil {
			break
		}
		e.warn("bear_readable", "Bear does not let its notes be read: %s", err)
		e.checkLock(ctx, err)
		if err := e.pause(ctx, "bear_readable", "Open Bear, switch its app lock off and update it."); err != nil {
			return "", err
		}
	}
	e.done("bear_readable", "Bear is running and can be read")
	e.checkLock(ctx, nil)
	// What Bear's settings say is not documented, so it stops nobody.
	failed, unknown := e.checkBearSettings(ctx, !again)
	if failed > 0 || unknown > 0 && !again {
		if err := e.pause(ctx, "bear_settings", "Without these, agents see old notes or none."); err != nil {
			return "", err
		}
		if failed > 0 {
			e.checkBearSettings(ctx, false)
		}
	}
	e.checkAwake(ctx)
	if cloudflared, err = e.Look("cloudflared"); err != nil {
		return "", errors.New("cloudflared is not installed, run: brew install cloudflared")
	}
	e.done("cloudflared", "cloudflared is installed")
	return cloudflared, nil
}

const appStore = "https://apps.apple.com/app/bear-markdown-notes/id1091189122"

// readBear asks for a number of notes only, never for their text.
func (e *Env) readBear(ctx context.Context, c config.Config) (err error) {
	defer func() {
		if errors.Is(err, bear.ErrAppLock) {
			err = bear.ErrAppLock // that says it all
		}
	}()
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

// zeroTrust waits until the account has a login service.
func (e *Env) zeroTrust(ctx context.Context, cf *cloudflare.Client, account string) (team string, err error) {
	for {
		err = e.waiting("zero_trust", "Look for Zero Trust", func() error { team, err = cf.TeamDomain(ctx, account); return err })
		if !errors.Is(err, cloudflare.ErrNoOrganization) {
			break
		}
		e.warn("zero_trust", "Zero Trust is not switched on for this Cloudflare account. The free plan is enough.")
		e.open("zero_trust", "https://one.dash.cloudflare.com/")
		if err := e.pause(ctx, "zero_trust", "Click Get started there, choose the Free plan and add a way to pay, then click Continue to Zero Trust. Cloudflare charges nothing."); err != nil {
			return "", err
		}
	}
	if err != nil {
		return "", e.explain("Zero Trust", err)
	}
	e.done("zero_trust", "Zero Trust is on, so the login can be set up")
	return team, nil
}

// choices asks for the address, the email address and the days. fresh says
// that the account got its name below workers.dev just now.
func (e *Env) choices(ctx context.Context, cf *cloudflare.Client, c *config.Config, before config.Config, email string) (fresh bool, err error) {
	if c.SessionDays == 0 {
		c.SessionDays = DefaultSessionDays
	}
	if len(c.AllowedEmails) > 0 {
		email = c.AllowedEmails[0]
	}
	questions := []func() error{
		func() error {
			made, err := e.chooseAddress(ctx, cf, c, before)
			fresh = fresh || made
			return err
		},
		func() error {
			answer, err := e.ask(ctx, question{
				ID: "email", Kind: kindText, Text: "Your email address. Only it may sign in, with a code sent to it", Preset: email, Back: true,
				Check: func(s string) error {
					if a, err := mail.ParseAddress(s); err != nil || a.Address != s {
						return errors.New("That is not an email address")
					}
					return nil
				},
			})
			if err == nil {
				email, c.AllowedEmails = answer, []string{answer}
			}
			return err
		},
		func() error {
			answer, err := e.ask(ctx, question{
				ID: "session_days", Kind: kindText, Text: "Days until you have to sign in again (such as 30 or 180)", Preset: strconv.Itoa(c.SessionDays), Back: true,
				Check: func(s string) error {
					if n, err := strconv.Atoi(s); err != nil || n < 1 || n > MaxSessionDays {
						return fmt.Errorf("Enter a number from 1 to %d", MaxSessionDays)
					}
					return nil
				},
			})
			if err == nil {
				c.SessionDays, _ = strconv.Atoi(answer)
			}
			return err
		},
	}
	for i := 0; i < len(questions); {
		switch err := questions[i](); {
		case errors.Is(err, errBack):
			i = max(i-1, 0)
		case err != nil:
			return fresh, err
		default:
			i++
		}
	}
	return fresh, nil
}

func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// guideTitle is the title of the guide note, as in agent-guide.md.
const guideTitle = "Agent guide"

// ensureGuide makes sure that there is a guide note: the one in the config, or
// else one with its title, such as from an earlier setup, or else a new one.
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
	}
	found, err := findGuide(ctx, s)
	if err != nil {
		return false, fmt.Errorf("the guide note could not be looked for: %w", err)
	}
	if found != "" {
		if c.GuideNoteID != "" {
			e.warn("guide", "The old guide note is in the trash, hidden or gone. Another note with its title is used.")
		}
		c.GuideNoteID = found
		return false, nil
	}
	if c.GuideNoteID != "" {
		e.warn("guide", "The old guide note is in the trash, hidden or gone. A new one is created.")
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

// findGuide returns the oldest note with the title of the guide that agents can
// read: not hidden, not locked, not in the trash or archive.
func findGuide(ctx context.Context, s *bear.Session) (id string, err error) {
	type note struct{ ID, Title, Location, Created string }
	var all struct{ Metadata []note }
	if err := s.Do(ctx, "list_notes", map[string]any{}, &all); err != nil {
		return "", err
	}
	same := slices.DeleteFunc(all.Metadata, func(n note) bool { return n.Title != guideTitle || n.Location != "notes" })
	slices.SortStableFunc(same, func(a, b note) int { return strings.Compare(a.Created, b.Created) })
	for _, n := range same {
		_, err := s.Get(ctx, n.ID, "")
		if err == nil {
			return n.ID, nil
		}
		if errors.Is(err, bear.ErrUnavailable) {
			return "", err
		}
	}
	return "", nil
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

// probeWay asks with a login that the bridge does not know. When the bridge
// itself refuses it, everything between the internet and this Mac works.
func (e *Env) probeWay(ctx context.Context, c config.Config, login cloudflare.ServiceToken) error {
	res, err := e.fetch(ctx, address(c), "CF-Access-Client-Id", login.ClientID, "CF-Access-Client-Secret", login.ClientSecret)
	switch {
	case err != nil:
		return errors.New("the address cannot be reached")
	case res.Header.Get(bridge.VersionHeader) != "":
		return nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return errors.New("the login refuses the test")
	case res.StatusCode == http.StatusBadGateway:
		return errors.New("the front door does not reach this Mac")
	}
	return fmt.Errorf("the address answers %d instead of this Mac", res.StatusCode)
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
	// Cloudflare's own login answers for a free address, and nothing can be added
	// to that.
	if !cloudflare.IsFree(c.Host) && !strings.Contains(res.Header.Get("X-Robots-Tag"), "noindex") {
		bad = append(bad, errors.New("the answer does not tell search engines to stay away"))
	}
	return bad
}

func (e *Env) fetch(ctx context.Context, url string, header ...string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "bear-bridge")
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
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
