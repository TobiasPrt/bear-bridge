package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// TokenPermissions is what the API token of "token add" and "token remove"
// needs.
var TokenPermissions = []string{
	"Account · Access: Apps and Policies · Edit",
	"Account · Access: Service Tokens · Edit",
}

var errTokenName = errors.New("Use small letters, digits and hyphens, such as my-bot")

// TokenAdd lets an unattended bot in and shows its secret once.
func (e *Env) TokenAdd(ctx context.Context, name string) error {
	defer e.Close()
	c, err := e.Dir.Load()
	if err != nil {
		return err
	}
	if c.Cloudflare.AppID == "" {
		return errors.New("the setup is not complete, run: bear-bridge setup")
	}
	e.start("token add", "", nil)
	check := func(s string) error {
		if !config.TokenName.MatchString(s) {
			return errTokenName
		}
		if slices.ContainsFunc(c.ServiceTokens, func(t config.ServiceToken) bool { return t.Name == s }) {
			return fmt.Errorf("There is a token %q already. To replace it, run: bear-bridge token remove %s", s, s)
		}
		return nil
	}
	if name == "" {
		name, err = e.ask(ctx, question{ID: "bot", Kind: kindText, Text: "Name of the bot (it appears in the log)", Check: check})
	} else {
		err = check(name)
	}
	if err != nil {
		return err
	}
	cf, err := e.connectAgain(ctx, c, "bear-bridge token")
	if err != nil {
		return err
	}
	account, app := c.Cloudflare.AccountID, c.Cloudflare.AppID
	t, err := e.createToken(ctx, cf, &c, account, app, name)
	if err != nil {
		e.tell("token", stateFailed, "Create the token at Cloudflare", object{"error": err.Error()})
		return err
	}
	until := t.ExpiresAt.Format("2 January 2006")
	e.done("token", "%q may now use your notes until %s", name, until)
	e.UI.Section("Enter this in the bot")
	e.UI.Text("The secret is shown only now and opens all your notes, so keep it like a password.")
	e.UI.Gap()
	e.UI.Copy("Address", address(c))
	e.UI.Copy("HTTP header CF-Access-Client-Id", t.ClientID)
	e.UI.Copy("HTTP header CF-Access-Client-Secret", t.ClientSecret)
	e.UI.Gap()
	e.UI.Text("To shut the bot out again: bear-bridge token remove %s", name)
	e.finish(object{"name": name, "address": address(c), "client_id": t.ClientID, "client_secret": t.ClientSecret, "expires": t.ExpiresAt})
	return nil
}

func (e *Env) createToken(ctx context.Context, cf *cloudflare.Client, c *config.Config, account, app, name string) (t cloudflare.ServiceToken, err error) {
	e.tell("token", stateRunning, "Create the token at Cloudflare", nil)
	defer e.UI.Wait("Create the token at Cloudflare")()
	if t, err = cf.CreateToken(ctx, account, name); err != nil {
		return t, e.explain("Service token", err)
	}
	err = cf.EnsureToken(ctx, account, app, name, t.ID)
	if err == nil {
		c.ServiceTokens = append(slices.Clone(c.ServiceTokens), config.ServiceToken{Name: name, ID: t.ID, ClientID: t.ClientID, Expires: t.ExpiresAt})
		err = e.Dir.Save(*c)
	}
	if err != nil {
		// A token that nobody has seen must not stay behind.
		if gone := cf.RemoveToken(ctx, account, app, name, t.ID); gone != nil {
			e.warn("token", "A token \"bear-bridge %s\" is left at Cloudflare. Delete it under Zero Trust > Access controls > Service credentials.", name)
		}
		return t, e.explain("Access policy for the token", err)
	}
	return t, nil
}

// connectAgain connects to the account that the installation is in.
func (e *Env) connectAgain(ctx context.Context, c config.Config, command string) (*cloudflare.Client, error) {
	cf, err := e.connect(ctx, command, TokenPermissions)
	if err != nil || !e.signedIn {
		return cf, err // an API token for bots may not list accounts
	}
	_, _, err = e.account(ctx, cf, c.Cloudflare.AccountID)
	return cf, err
}

// TokenRemove shuts a bot out: first here, at once, then at Cloudflare.
func (e *Env) TokenRemove(ctx context.Context, name string) error {
	defer e.Close()
	c, err := e.Dir.Load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(c.ServiceTokens, func(t config.ServiceToken) bool { return t.Name == name })
	if i < 0 {
		names := []string{}
		for _, t := range c.ServiceTokens {
			names = append(names, t.Name)
		}
		return fmt.Errorf("there is no token %q; the tokens are: %v", name, names)
	}
	e.start("token remove", "", nil)
	t := c.ServiceTokens[i]
	c.ServiceTokens = without(c.ServiceTokens, name)
	if err := e.Dir.Save(c); err != nil {
		return err
	}
	e.UI.Gap()
	e.done("bridge", "The bridge refuses %q from now on", name)
	cf, err := e.connectAgain(ctx, c, "bear-bridge token")
	if err == nil {
		err = e.waiting("token", "Delete the token at Cloudflare", func() error {
			return cf.RemoveToken(ctx, c.Cloudflare.AccountID, c.Cloudflare.AppID, name, t.ID)
		})
	}
	if err != nil {
		e.warn("token", "The token is still at Cloudflare. Delete \"bear-bridge %s\" under Zero Trust > Access controls > Service credentials.", name)
		return e.explain("Service token", err)
	}
	e.done("token", "Its token is deleted at Cloudflare")
	e.finish(object{"name": name})
	return nil
}

// TokenList shows the bots.
func (e *Env) TokenList(context.Context) error {
	c, err := e.Dir.Load()
	if err != nil {
		return err
	}
	e.start("token list", "", nil)
	e.UI.Section("Bots")
	bots := []object{}
	for _, t := range c.ServiceTokens {
		soon := endsSoon(t)
		note := ""
		if soon {
			note = ", ends soon"
		}
		e.UI.Item(t.Name, "until "+t.Expires.Format("2 January 2006")+note)
		bots = append(bots, object{"name": t.Name, "expires": t.Expires, "ends_soon": soon})
	}
	if len(bots) == 0 {
		e.UI.Text("None. To let one in: bear-bridge token add")
	}
	e.finish(object{"bots": bots, "address": address(c)})
	return nil
}

func endsSoon(t config.ServiceToken) bool { return time.Until(t.Expires) < 30*24*time.Hour }
