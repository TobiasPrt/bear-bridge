// Package setup has the commands that the owner runs: setup, token and doctor.
package setup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/ui"
)

// Env is everything outside the program, so that tests can replace it.
type Env struct {
	Dir     config.Dir
	Version string
	Guide   string // template of the guide note

	In         *bufio.Reader
	UI         *ui.UI
	ReadSecret func() (string, error) // without showing what is typed
	OpenURL    func(string) error

	API  string
	HTTP *http.Client

	Run       func(ctx context.Context, name string, args ...string) ([]byte, error)
	Look      func(name string) (string, error)
	InUse     func(addr string) bool // whether a program listens there
	Sleep     func(time.Duration)
	AgentsDir string // ~/Library/LaunchAgents
	UID       int
	Bridge    string // path of this program that survives an update
}

// NewEnv returns the real environment.
func NewEnv(dir config.Dir, version, guide string) (*Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	e := &Env{
		Dir: dir, Version: version, Guide: guide,
		In: bufio.NewReader(os.Stdin), UI: ui.New(os.Stdout),
		API:  cloudflare.DefaultAPI,
		HTTP: &http.Client{Timeout: 30 * time.Second, CheckRedirect: noRedirect},
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
		Look: exec.LookPath, InUse: inUse, Sleep: time.Sleep,
		AgentsDir: filepath.Join(home, "Library", "LaunchAgents"), UID: os.Getuid(),
		Bridge: stablePath(self),
	}
	e.ReadSecret = func() (string, error) { return readSecret(e.In) }
	e.OpenURL = func(u string) error { _, err := e.Run(context.Background(), "/usr/bin/open", u); return err }
	return e, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// stablePath turns Homebrew's path of one version into the path that always
// points to the installed version.
func stablePath(self string) string {
	real, err := filepath.EvalSymlinks(self)
	if err != nil {
		return self
	}
	prefix, rest, ok := strings.Cut(real, "/Cellar/")
	if !ok {
		return real
	}
	parts := strings.SplitN(rest, "/", 3) // formula, version, path
	if len(parts) != 3 {
		return real
	}
	return filepath.Join(prefix, "opt", parts[0], parts[2])
}

// short writes a path like the shell does, with ~ for the home folder.
func short(path string) string {
	home, err := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(path, home+"/"); ok && err == nil {
		return "~/" + rest
	}
	return path
}

// ErrStopped means that the owner ended the dialog.
var ErrStopped = errors.New("stopped; run the command again to go on")

// waiting runs work and shows meanwhile that something is going on.
func (e *Env) waiting(what string, work func() error) error {
	defer e.UI.Wait(what)()
	return work()
}

func (e *Env) ask(question, preset string) (string, error) {
	e.UI.Ask(question, preset)
	return e.answer(preset)
}

func (e *Env) answer(preset string) (string, error) {
	line, err := e.In.ReadString('\n')
	if err != nil && line == "" {
		e.UI.EndLine()
		return "", ErrStopped
	}
	if line = strings.TrimSpace(line); line == "" {
		return preset, nil
	}
	return line, nil
}

// askUntil repeats the question until check accepts the answer.
func (e *Env) askUntil(question, preset string, check func(string) error) (string, error) {
	for {
		answer, err := e.ask(question, preset)
		if err != nil {
			return "", err
		}
		err = check(answer)
		if err == nil {
			return answer, nil
		}
		e.UI.Invalid(err)
	}
}

func (e *Env) pause(text string) error {
	e.UI.Text("%s", text)
	e.UI.Pause("Then press Enter")
	_, err := e.answer("")
	return err
}

func (e *Env) open(url string) {
	e.UI.Text("Opening %s", url)
	if err := e.OpenURL(url); err != nil {
		e.UI.Warn("That did not work. Open the address yourself.")
	}
}

// apiToken asks for the Cloudflare API token. It stays in memory only.
func (e *Env) apiToken(name string, permissions []string) (*cloudflare.Client, error) {
	e.UI.Gap()
	e.UI.Text("This needs a Cloudflare API token. It is used now and not stored.")
	e.UI.Gap()
	e.UI.Number(1, "Create a custom token named %q on the page that opens.", name)
	e.UI.Number(2, "Give it exactly these permissions:")
	var rows [][]string
	for _, p := range permissions {
		rows = append(rows, strings.Split(p, " · "))
	}
	e.UI.Table(rows)
	e.UI.Number(3, "Limit it to your account and your domain.")
	e.UI.Number(4, "Under Token expiration, pick \"7 days\".")
	e.UI.Gap()
	e.open("https://dash.cloudflare.com/profile/api-tokens")
	for {
		e.UI.Ask("Paste the token (it stays invisible)", "")
		token, err := e.ReadSecret()
		e.UI.EndLine()
		if err != nil {
			return nil, ErrStopped
		}
		if token = strings.TrimSpace(token); token == "" || strings.ContainsAny(token, " \t\"'") {
			e.UI.Invalid(errors.New("That is not a token."))
			continue
		}
		return &cloudflare.Client{API: e.API, Token: token, HTTP: e.HTTP}, nil
	}
}

// explain adds what to do to an error of the API.
func explain(what string, err error) error {
	if cloudflare.Forbidden(err) {
		return fmt.Errorf("%s: %w\nThe token was not accepted for this. Check that it is copied completely, has all listed permissions, covers this account and domain, and that its start date is not in the future", what, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (e *Env) bear(c config.Config) bear.Client {
	return bear.Client{Path: c.CLI(), Scope: bear.Scope{Exclude: c.Excluded(), Only: c.OnlyTags}}
}

func bearRunning(ctx context.Context, e *Env) bool {
	_, err := e.Run(ctx, "/usr/bin/pgrep", "-x", "-U", fmt.Sprint(e.UID), "Bear")
	return err == nil
}

// KeepBear starts Bear in the background when it is not running: hidden (-j)
// and without bringing it to the front (-g).
func (e *Env) KeepBear(ctx context.Context, c config.Config) error {
	if bearRunning(ctx, e) {
		return nil
	}
	app := c.CLI()
	if before, _, ok := strings.Cut(app, ".app/"); ok {
		app = before + ".app"
	}
	if out, err := e.Run(ctx, "/usr/bin/open", "-g", "-j", "-a", app); err != nil {
		return fmt.Errorf("Bear could not be started: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
