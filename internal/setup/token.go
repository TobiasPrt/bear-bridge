package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	c, err := e.Dir.Load()
	if err != nil {
		return err
	}
	if c.Cloudflare.AppID == "" {
		return errors.New("the setup is not complete, run: bear-bridge setup")
	}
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
		name, err = e.askUntil("Name of the bot (it appears in the log)", "", check)
	} else {
		err = check(name)
	}
	if err != nil {
		return err
	}
	cf, err := e.apiToken("bear-bridge token", TokenPermissions)
	if err != nil {
		return err
	}
	account, app := c.Cloudflare.AccountID, c.Cloudflare.AppID
	stop := e.UI.Wait("Create the token at Cloudflare")
	defer stop()
	t, err := cf.CreateToken(ctx, account, name)
	if err != nil {
		return explain("Service token", err)
	}
	err = cf.EnsureToken(ctx, account, app, name, t.ID)
	if err == nil {
		c.ServiceTokens = append(c.ServiceTokens, config.ServiceToken{Name: name, ID: t.ID, ClientID: t.ClientID, Expires: t.ExpiresAt})
		err = e.Dir.Save(c)
	}
	if err != nil {
		// A token that nobody has seen must not stay behind.
		if gone := cf.RemoveToken(ctx, account, app, name, t.ID); gone != nil {
			e.UI.Warn("A token \"bear-bridge %s\" is left at Cloudflare. Delete it under Zero Trust > Access controls > Service credentials.", name)
		}
		return explain("Access policy for the token", err)
	}
	stop()
	e.UI.Done("%q may now use your notes until %s", name, t.ExpiresAt.Format("2 January 2006"))
	e.UI.Section("Enter this in the bot")
	e.UI.Text("The secret is shown only now and opens all your notes, so keep it like a password.")
	e.UI.Gap()
	e.UI.Copy("Address", address(c))
	e.UI.Copy("HTTP header CF-Access-Client-Id", t.ClientID)
	e.UI.Copy("HTTP header CF-Access-Client-Secret", t.ClientSecret)
	e.UI.Gap()
	e.UI.Text("To shut the bot out again: bear-bridge token remove %s", name)
	e.UI.End()
	return nil
}

// TokenRemove shuts a bot out: first here, at once, then at Cloudflare.
func (e *Env) TokenRemove(ctx context.Context, name string) error {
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
	t := c.ServiceTokens[i]
	c.ServiceTokens = without(c.ServiceTokens, name)
	if err := e.Dir.Save(c); err != nil {
		return err
	}
	e.UI.Gap()
	e.UI.Done("The bridge refuses %q from now on", name)
	cf, err := e.apiToken("bear-bridge token", TokenPermissions)
	if err == nil {
		err = e.waiting("Delete the token at Cloudflare", func() error {
			return cf.RemoveToken(ctx, c.Cloudflare.AccountID, c.Cloudflare.AppID, name, t.ID)
		})
	}
	if err != nil {
		e.UI.Warn("The token is still at Cloudflare. Delete \"bear-bridge %s\" under Zero Trust > Access controls > Service credentials.", name)
		return explain("Service token", err)
	}
	e.UI.Done("Its token is deleted at Cloudflare")
	e.UI.End()
	return nil
}
