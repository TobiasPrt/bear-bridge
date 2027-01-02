package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// AppID is the bundle identifier of the app. System Settings shows the app's
// name for background jobs that have it.
const AppID = "io.github.tobiasprt.bear-bridge"

// The background jobs of the app do not run the programs inside it: these would
// be gone while the app is moved, updated or in the Trash. They run copies in
// the settings folder. This is the copying, which can be undone until keep.
type programs struct {
	dir  string
	done []string // replaced so far
}

func (e *Env) installPrograms() (*programs, error) {
	p := &programs{dir: e.Dir.Programs()}
	if e.Bundle == "" {
		return p, nil
	}
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return p, err
	}
	for _, name := range e.bundled() {
		from, to := filepath.Join(e.Bundle, name), filepath.Join(p.dir, name)
		if sameFile(from, to) {
			continue
		}
		if err := copyProgram(from, to+".new"); err != nil {
			return p, err
		}
		// A running program keeps its file, also when the name leads to another.
		if err := os.Rename(to, to+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return p, err
		}
		p.done = append(p.done, name)
		if err := os.Rename(to+".new", to); err != nil {
			return p, err
		}
	}
	return p, nil
}

// keep ends the copying.
func (p *programs) keep() {
	for _, name := range p.done {
		_ = os.Remove(filepath.Join(p.dir, name+".old"))
	}
}

// back brings the programs from before the copying back.
func (p *programs) back() {
	for _, name := range p.done {
		path := filepath.Join(p.dir, name)
		if os.Rename(path+".old", path) != nil {
			_ = os.Remove(path)
		}
	}
	_ = os.Remove(p.dir) // only when it is empty
}

// bundled are the programs in the app.
func (e *Env) bundled() []string { return []string{filepath.Base(e.Bridge), "cloudflared"} }

// jobPath is where a background job finds a program.
func (e *Env) jobPath(path string) string {
	if e.Bundle != "" && filepath.Dir(path) == e.Bundle {
		return filepath.Join(e.Dir.Programs(), filepath.Base(path))
	}
	return path
}

func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.Remove(to)
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	if err != nil || x.Size() != y.Size() {
		return false
	}
	return bytes.Equal(sum(a), sum(b))
}

func sum(path string) []byte {
	h := sha256.New()
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return nil
	}
	return h.Sum(nil)
}

var firstArgument = regexp.MustCompile(`<key>ProgramArguments</key>\s*<array>\s*<string>([^<]*)</string>`)

// jobs says which program the background jobs run: whose it is, its version, and
// whether it is the one that runs now.
func (e *Env) jobs(ctx context.Context) (path, by, version string, same bool) {
	plist, err := os.ReadFile(e.agentFile(serverJob))
	if err != nil {
		return "", "", "", false
	}
	m := firstArgument.FindSubmatch(plist)
	if m == nil {
		return "", "", "", false
	}
	path, by = html.UnescapeString(string(m[1])), "other"
	switch {
	case filepath.Dir(path) == e.Dir.Programs():
		by = "app"
	case strings.Contains(path, "/Cellar/") || strings.Contains(path, "/opt/"+config.DefaultName+"/"):
		by = "homebrew"
	}
	if out, err := e.Run(ctx, path, "version"); err == nil {
		version = strings.TrimSpace(string(out))
	}
	same = path == e.Bridge && version == e.Version
	for _, name := range e.bundled() {
		same = same && (e.Bundle == "" || sameFile(filepath.Join(e.Bundle, name), filepath.Join(e.Dir.Programs(), name)))
	}
	return path, by, version, same
}

// Jobs tells what is installed on this Mac. It is quick and looks at nothing
// online, so a program can ask it first.
func (e *Env) Jobs(ctx context.Context) error {
	c, err := e.Dir.Load()
	e.start("jobs", "", nil)
	if err != nil {
		e.UI.Text("There is no setup on this Mac.")
		e.finish(object{"installed": false})
		return nil
	}
	path, by, version, same := e.jobs(ctx)
	e.UI.Section("Background jobs")
	if path == "" {
		e.UI.Text("They are missing. Run: bear-bridge setup")
	} else {
		if version == "" {
			version = "missing"
		}
		e.UI.Item(version, short(path))
		if !same {
			e.UI.Text("That is another one than this (%s, version %s). To change that, run: bear-bridge take-over", short(e.Bridge), e.Version)
		}
	}
	e.finish(object{"installed": true, "address": address(c), "by": by, "version": version, "same": same})
	return nil
}

// TakeOver lets the background jobs run this program instead of the one they
// run: a newer version in the app, or the app instead of Homebrew. There is only
// one set of jobs, so the two never run at once. When the new ones do not work,
// the old ones come back.
func (e *Env) TakeOver(ctx context.Context) error {
	c, err := e.Dir.Load()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errNotInstalled
		}
		return err
	}
	e.start("take-over", "", nil)
	cloudflared, err := e.Look("cloudflared")
	if err != nil {
		return errors.New("cloudflared is not installed, run: brew install cloudflared")
	}
	before := map[string][]byte{}
	for _, a := range agents {
		if before[a.job], err = os.ReadFile(e.agentFile(a.job)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	e.UI.Gap()
	const what = "The background jobs run this version"
	err = e.waiting("jobs", "Change the background jobs", func() error {
		p, err := e.installPrograms()
		if err == nil {
			err = e.writeAndStart(ctx, c, cloudflared, c.Cloudflare.Worker != "")
		}
		if err == nil {
			err = e.answers(ctx, c)
		}
		if err == nil {
			p.keep()
			return nil
		}
		p.back()
		var failed []error
		for _, a := range agents {
			if before[a.job] == nil {
				e.stopAgent(ctx, a.job)
				failed = append(failed, os.Remove(e.agentFile(a.job)))
				continue
			}
			failed = append(failed, os.WriteFile(e.agentFile(a.job), before[a.job], 0o600), e.startAgent(ctx, a.job))
		}
		if back := errors.Join(failed...); back != nil {
			return fmt.Errorf("%w. Going back failed too, run: bear-bridge setup", err)
		}
		return fmt.Errorf("%w. Everything is as it was before", err)
	})
	if err != nil {
		e.tell("jobs", stateFailed, what, object{"error": err.Error()})
		return err
	}
	e.done("jobs", "%s", what)
	e.finish(object{"version": e.Version})
	return nil
}

// answers waits until the bridge of this version answers.
func (e *Env) answers(ctx context.Context, c config.Config) (err error) {
	for range 20 {
		if err = e.probeLocal(ctx, c); err == nil {
			return nil
		}
		e.Sleep(time.Second)
	}
	return fmt.Errorf("the new version does not answer: %w", err)
}
