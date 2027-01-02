package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
)

const notConnected = "Not connected. Nothing was changed at Cloudflare."

// connect gets access to Cloudflare for this one command: by signing in with
// the browser, or with an API token. Neither is stored, and the sign-in is
// given back at the end.
func (e *Env) connect(ctx context.Context, command string, permissions []string) (*cloudflare.Client, error) {
	e.UI.Gap()
	e.UI.Text("This needs access to your Cloudflare account. It is used now and not stored.")
	for {
		way, err := e.ask(ctx, question{
			ID: "sign_in", Kind: kindChoice, Text: "How do you want to connect?", Preset: "browser",
			Options: []option{{"browser", "Sign in with Cloudflare in the browser"}, {"token", "With a Cloudflare API token that you create"}},
		})
		if err != nil {
			return nil, err
		}
		if way == "token" {
			return e.apiToken(ctx, command, permissions)
		}
		cf, err := e.signIn(ctx)
		if err == nil {
			return cf, nil
		}
		if errors.Is(err, ErrStopped) && e.App == nil {
			return nil, err
		}
		why := err
		if errors.Is(err, ErrStopped) {
			why = errors.New("stopped")
		}
		e.UI.Warn("%s %s.", notConnected, upper(why.Error()))
		e.tell("sign_in", stateFailed, notConnected, object{"error": why.Error()})
	}
}

func (e *Env) client(token string) *cloudflare.Client {
	return &cloudflare.Client{API: e.API, Token: token, HTTP: e.HTTP, Name: e.Instance.Name}
}

func (e *Env) signIn(ctx context.Context) (*cloudflare.Client, error) {
	s := &cloudflare.SignIn{Dash: e.Dash, HTTP: e.HTTP, Port: e.SignIn}
	page, err := s.Start()
	if err != nil {
		return nil, err
	}
	defer s.Stop()
	e.UI.Gap()
	e.UI.Text("Sign in on the page that opens, and click on Authorize.")
	e.open("sign_in", page)

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if e.App != nil {
		// A program can stop the waiting.
		finished, listening := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(listening)
			for {
				select {
				case m, ok := <-e.App.in:
					if !ok || m.Cancel {
						cancel(ErrStopped)
						return
					}
				case <-finished:
					return
				}
			}
		}()
		defer func() { close(finished); <-listening }()
	}
	var token string
	err = e.waiting("sign_in", "Waiting for your browser", func() error { token, err = s.Wait(ctx); return err })
	if err != nil {
		return nil, err
	}
	e.atEnd(func(ctx context.Context) {
		if s.Revoke(ctx, token) != nil {
			e.UI.Warn("The access to Cloudflare could not be given back. It ends by itself.")
		}
	})
	e.signedIn = true
	e.done("sign_in", "Signed in to Cloudflare")
	return e.client(token), nil
}

// apiToken asks for a Cloudflare API token.
func (e *Env) apiToken(ctx context.Context, command string, permissions []string) (*cloudflare.Client, error) {
	e.UI.Gap()
	e.UI.Number(1, "Create a custom token named %q on the page that opens.", command)
	e.UI.Number(2, "Give it exactly these permissions:")
	var rows [][]string
	for _, p := range permissions {
		rows = append(rows, strings.Split(p, " · "))
	}
	e.UI.Table(rows)
	e.UI.Number(3, "Limit it to your account and your domain. Without a domain, leave that part out.")
	e.UI.Number(4, "Under Token expiration, pick \"7 days\".")
	e.UI.Gap()
	e.open("api_token", "https://dash.cloudflare.com/profile/api-tokens")
	token, err := e.ask(ctx, question{
		ID: "api_token", Kind: kindSecret, Text: "Paste the token (it stays invisible)", More: object{"permissions": permissions},
		Check: func(s string) error {
			if s == "" || strings.ContainsAny(s, " \t\"'") {
				return errors.New("That is not a token.")
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	e.signedIn = false
	return e.client(token), nil
}

// why says what a refusal means when Cloudflare's own words do not. It stays on
// one line, for the app.
func (e *Env) why(err error) error {
	if e.signedIn && cloudflare.Forbidden(err) {
		return fmt.Errorf("The Cloudflare sign-in is missing a permission for this. Please report it. (%w)", err)
	}
	return err
}

// explain adds what to do to an error of the API.
func (e *Env) explain(what string, err error) error {
	switch {
	case !cloudflare.Forbidden(err):
		return fmt.Errorf("%s: %w", what, err)
	case e.signedIn:
		return fmt.Errorf("%s: %w\nIf you are not an administrator of this Cloudflare account, that may be why. Until it is fixed, you can use an API token", what, e.why(err))
	}
	return fmt.Errorf("%s: %w\nThe token was not accepted for this. Check that it is copied completely, has all listed permissions, covers this account and domain, and that its start date is not in the future", what, err)
}

// account finds the Cloudflare account. An installation stays in the one that
// it is in.
func (e *Env) account(ctx context.Context, cf *cloudflare.Client, known string) (account cloudflare.Account, email string, err error) {
	var all []cloudflare.Account
	err = e.waiting("account", "Look for your account", func() (err error) {
		if all, err = cf.Accounts(ctx); err == nil {
			email = cf.Email(ctx)
		}
		return err
	})
	if err != nil {
		return account, "", e.explain("Account", err)
	}
	if len(all) == 0 {
		return account, "", errors.New("no Cloudflare account is visible to this access")
	}
	chosen := all[0]
	if known != "" {
		i := -1
		for j, a := range all {
			if a.ID == known {
				i = j
			}
		}
		if i < 0 {
			return account, "", errors.New("this is another Cloudflare account than the one that bear-bridge uses. Sign in to the right one. To move to another account, run: bear-bridge remove")
		}
		chosen = all[i]
	} else if len(all) > 1 {
		q := question{ID: "account", Kind: kindChoice, Text: "Which account?", Preset: chosen.ID}
		for _, a := range all {
			q.Options = append(q.Options, option{a.ID, a.Name})
		}
		id, err := e.ask(ctx, q)
		if err != nil {
			return account, "", err
		}
		for _, a := range all {
			if a.ID == id {
				chosen = a
			}
		}
	}
	e.UI.Done("Account %q", chosen.Name)
	e.tell("account", stateDone, chosen.Name, object{"account": chosen.Name, "email": email})
	return chosen, email, nil
}
