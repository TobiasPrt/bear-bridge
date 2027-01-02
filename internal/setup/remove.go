package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

var errNotInstalled = errors.New("there is no setup on this Mac")

// Remove takes bear-bridge away from this Mac and from Cloudflare. The saved
// versions of notes stay, unless the owner wants them gone too.
func (e *Env) Remove(ctx context.Context) error {
	defer e.Close()
	c, err := e.Dir.Read()
	if errors.Is(err, os.ErrNotExist) {
		return errNotInstalled
	}
	if err != nil {
		return err
	}
	e.start("remove", "Take bear-bridge away from this Mac and from Cloudflare.", object{"host": c.Host})
	e.UI.Text("Your notes in Bear stay. Your agents and bots can no longer reach them.")
	answer, err := e.ask(ctx, question{
		ID: "remove", Kind: kindChoice, Text: "What should go?", Preset: "nothing",
		Options: []option{
			{"nothing", "Nothing, stop here"},
			{"keep_history", "bear-bridge, but keep the saved versions of notes"},
			{"everything", "bear-bridge and all saved versions of notes. Undo is gone then"},
		},
	})
	if err != nil {
		return err
	}
	if answer == "nothing" {
		return ErrStopped
	}

	id := c.Cloudflare
	online := c.Host != "" && id.AccountID != ""
	cloud := func() error { return nil }
	if online {
		cf, err := e.connect(ctx, "bear-bridge remove", SetupPermissions)
		if err != nil {
			return err
		}
		if _, _, err := e.account(ctx, cf, id.AccountID); err != nil {
			return err
		}
		door := cf.DoorOf(id.AccountID, id.ZoneID, c.Host)
		parts := []func() error{
			// From the outside to the inside. The login goes last, so that the
			// address is never open without it.
			func() error { return cf.CloseDoor(ctx, door, id.ServiceID, id.TunnelID) },
			func() error { return cf.RemoveService(ctx, id.AccountID, c.Host, id.ServiceID) },
			func() (err error) {
				for range 10 { // the connection needs a moment to end
					if err = cf.RemoveTunnel(ctx, id.AccountID, c.Host, id.TunnelID); err == nil {
						return nil
					}
					e.Sleep(2 * time.Second)
				}
				return err
			},
			func() error {
				var failed error
				for _, t := range c.ServiceTokens {
					failed = errors.Join(failed, cf.RemoveToken(ctx, id.AccountID, id.AppID, t.Name, t.ID))
				}
				return failed
			},
			func() error { return cf.EndTest(ctx, id.AccountID, id.AppID, c.Host) },
			func() error { return cf.RemoveApp(ctx, id.AccountID, c.Host, id.AppID) },
			func() error {
				_ = cf.RemoveLoginDesign(ctx, id.AccountID) // only the look of a page
				return nil
			},
		}
		cloud = func() error {
			for _, part := range parts {
				if err := part(); err != nil {
					return e.explain("Cloudflare", err)
				}
			}
			return nil
		}
	}

	// The jobs stop first: Cloudflare keeps a tunnel that is in use.
	err = e.waiting("jobs", "Stop the background jobs", func() error { return e.removeAgents(ctx) })
	if err != nil {
		return err
	}
	e.done("jobs", "The background jobs are gone")
	if online {
		if err := e.waiting("cloudflare", "Remove it from Cloudflare", cloud); err != nil {
			e.tell("cloudflare", stateFailed, "Remove it from Cloudflare", object{"error": err.Error()})
			return fmt.Errorf("%w\nYour agents are shut out already. Run this again to remove the rest: bear-bridge remove", err)
		}
		e.done("cloudflare", "The address, the login and the bots are gone at Cloudflare")
	}
	if err := e.removeFiles(answer == "everything"); err != nil {
		return err
	}
	e.done("files", "The settings are gone")
	kept := ""
	if answer == "everything" {
		e.done("history", "The saved versions are gone")
	} else if _, err := os.Stat(e.Dir.History()); err == nil {
		kept = e.Dir.History()
		e.UI.Text("The saved versions of notes are still in %s", short(kept))
	}
	e.Close()
	e.UI.Section("What is left")
	e.UI.Text("The note \"Agent guide\" in Bear. At Cloudflare: Zero Trust, its login with a code by email, and your name below workers.dev, because other things may use them.")
	e.UI.Text("If you installed it with Homebrew, run: brew uninstall bear-bridge")
	e.finish(object{"history": kept})
	return nil
}

func (e *Env) removeAgents(ctx context.Context) error {
	for _, a := range agents {
		e.stopAgent(ctx, a.job)
		if err := os.Remove(e.agentFile(a.job)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for range startTries {
		loaded := false
		for _, a := range agents {
			loaded = loaded || e.isLoaded(ctx, a.job)
		}
		if !loaded {
			return nil
		}
		e.Sleep(time.Second)
	}
	return errors.New("a background job does not stop; restart the Mac and run this again")
}

// removeFiles removes what bear-bridge wrote. It does not remove the folder when
// something else is in it.
func (e *Env) removeFiles(history bool) error {
	dir := e.Dir
	files := []string{dir.TunnelToken(), dir.TunnelConfig(), dir.Logs(), dir.Programs(), dir.Config()}
	if history {
		files = append(files, dir.History())
	}
	for _, f := range files {
		if err := os.RemoveAll(f); err != nil {
			return err
		}
	}
	_ = os.Remove(string(dir))
	return nil
}
