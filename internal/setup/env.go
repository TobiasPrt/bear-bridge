// Package setup has the commands that the owner runs, such as setup, doctor,
// token and remove.
package setup

import (
	"bufio"
	"context"
	"fmt"
	"io"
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
	Dir      config.Dir
	Instance config.Instance
	Version  string
	Guide    string // template of the guide note
	Worker   string // source of the front door
	App      *Wire  // set when a program runs the command instead of a person

	In         *bufio.Reader
	UI         *ui.UI
	ReadSecret func() (string, error) // without showing what is typed
	OpenURL    func(string) error

	API    string
	Dash   string // where people sign in to Cloudflare
	SignIn int    // port for the way back from there
	HTTP   *http.Client

	Run       func(ctx context.Context, name string, args ...string) ([]byte, error)
	Look      func(name string) (string, error)
	InUse     func(addr string) bool // whether a program listens there
	Sleep     func(time.Duration)
	AgentsDir string // ~/Library/LaunchAgents
	UID       int
	Bridge    string // path of this program that survives an update

	endings  endings
	signedIn bool // with the browser, not with an API token
}

// NewEnv returns the real environment.
func NewEnv(instance config.Instance, dir config.Dir, version, guide, worker string) (*Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	e := &Env{
		Dir: dir, Instance: instance, Version: version, Guide: guide, Worker: worker,
		In: bufio.NewReader(os.Stdin), UI: ui.New(os.Stdout),
		API: cloudflare.DefaultAPI, Dash: cloudflare.DefaultDash, SignIn: cloudflare.SignInPort,
		HTTP: instance.HTTP(30 * time.Second),
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
		Look: func(name string) (string, error) { return look(self, name) }, InUse: inUse, Sleep: time.Sleep,
		AgentsDir: filepath.Join(home, "Library", "LaunchAgents"), UID: os.Getuid(),
		Bridge: stablePath(self),
	}
	if instance.Cloudflare != "" {
		e.Dash, e.SignIn = instance.Cloudflare, 0
		if instance.Cloudflared != "" {
			e.Look = func(string) (string, error) { return instance.Cloudflared, nil }
		}
	}
	e.ReadSecret = func() (string, error) { return readSecret(e.In) }
	e.OpenURL = func(u string) error { _, err := e.Run(context.Background(), "/usr/bin/open", u); return err }
	return e, nil
}

// Talk makes the command talk to a program instead of a person.
func (e *Env) Talk(w *Wire) { e.App, e.UI = w, ui.Plain(io.Discard) }

// look finds a program that is next to this one, such as in the app, or one of
// Homebrew. An app does not get the PATH of the terminal.
func look(self, name string) (string, error) {
	real, err := filepath.EvalSymlinks(self)
	if err != nil {
		real = self
	}
	for _, dir := range []string{filepath.Dir(real), "/opt/homebrew/bin", "/usr/local/bin"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path, nil
		}
	}
	return exec.LookPath(name)
}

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
	before, _, ok := strings.Cut(c.CLI(), ".app/")
	if !ok {
		return nil // not the one in the app, so there is nothing to start
	}
	app := before + ".app"
	if out, err := e.Run(ctx, "/usr/bin/open", "-g", "-j", "-a", app); err != nil {
		return fmt.Errorf("Bear could not be started: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
