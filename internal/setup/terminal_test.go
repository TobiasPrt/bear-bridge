package setup

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/ui"
	"github.com/TobiasPrt/bear-bridge/internal/ui/uitest"
)

// In a terminal the commands do and say the same as in a pipe.
func TestTerminalSaysTheSame(t *testing.T) {
	t.Parallel()
	words := func(terminal bool) []string {
		f := newFixture(t)
		if terminal {
			f.env.UI = ui.Terminal(f.out, true, func() int { return 80 })
		}
		var all []string
		took := func() {
			f.checkSecrets()
			text := f.out.String()
			if terminal {
				if !strings.Contains(text, "\x1b[") {
					t.Error("no control codes in a terminal")
				}
				text = uitest.Screen(t, text)
			} else if strings.ContainsAny(text, "\x1b\r") {
				t.Errorf("control codes in a pipe: %q", text)
			}
			// A question ends with : in a pipe and has › on the next line in a
			// terminal.
			text = strings.NewReplacer(" › ", " ", ": ", " ", "[30]", "").Replace(text)
			text = regexp.MustCompile(`localhost:\d+`).ReplaceAllString(text, "localhost:8976")
			all = append(all, strings.Fields(text)...)
		}
		f.setup("", "", "2", "", "not an address", email, "")
		took()
		f.answer("")
		if err := f.env.Doctor(t.Context(), true); err != nil {
			t.Error(err)
		}
		took()
		f.answer("")
		if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
			t.Error(err)
		}
		took()
		f.answer("")
		if err := f.env.TokenRemove(t.Context(), "my-bot"); err != nil {
			t.Error(err)
		}
		took()
		f.answer()
		if err := f.env.Restart(t.Context()); err != nil {
			t.Error(err)
		}
		took()
		return all
	}
	plain, terminal := words(false), words(true)
	plain = slices.DeleteFunc(plain, func(s string) bool { return strings.Contains(s, "/Application") || strings.Contains(s, t.Name()) })
	terminal = slices.DeleteFunc(terminal, func(s string) bool { return strings.Contains(s, "/Application") || strings.Contains(s, t.Name()) })
	for i := range min(len(plain), len(terminal)) {
		if plain[i] != terminal[i] {
			t.Fatalf("different at:\n plain:    %q\n terminal: %q", plain[i:min(i+12, len(plain))], terminal[i:min(i+12, len(terminal))])
		}
	}
	if len(plain) != len(terminal) {
		t.Errorf("%d words in a pipe, %d in a terminal", len(plain), len(terminal))
	}
}

// slow is a network that takes its time, for the demo.
type slow struct{ http.RoundTripper }

func (s slow) RoundTrip(r *http.Request) (*http.Response, error) {
	time.Sleep(250 * time.Millisecond)
	return s.RoundTripper.RoundTrip(r)
}

// TestDemo runs a command in this terminal with the fakes, to see how it looks:
//
//	go test -c -o /tmp/demo ./internal/setup
//	BEAR_DEMO=setup /tmp/demo -test.run TestDemo
//
// BEAR_DEMO is check, setup, upgrade (from version 0.2.1), doctor, problems,
// token, restart or remove. The browser signs in by itself. The API token is
// made-up-api-token.
func TestDemo(t *testing.T) {
	command := os.Getenv("BEAR_DEMO")
	if command == "" {
		t.Skip("BEAR_DEMO is not set")
	}
	f := newFixture(t)
	if command == "upgrade" {
		f = oldFixture(t)
	}
	f.env.Version, f.running = "1.0.0", "1.0.0"
	f.api.Sub = "yourname"
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("HOME", home)
	dir, err := config.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(string(dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(string(f.env.Dir), string(dir)); err != nil {
		t.Fatal(err)
	}
	f.env.Dir = dir
	switch command {
	case "check", "setup", "upgrade":
	default:
		f.setup(onFreeAddress...)
	}
	if command == "problems" {
		f.foreign[config.DefaultMetrics], f.noBear = true, true
	}

	f.out = &bytes.Buffer{}
	f.env.UI, f.env.In = ui.New(os.Stdout), bufio.NewReader(os.Stdin)
	f.env.ReadSecret = func() (string, error) { return readSecret(f.env.In) }
	f.env.HTTP.Transport = slow{f}
	f.env.Sleep = time.Sleep
	f.env.OpenURL = func(u string) error { go func() { time.Sleep(time.Second); _ = f.browse(u) }(); return nil }
	run := f.env.Run
	f.env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if filepath.Base(name) == "launchctl" && args[0] == "bootstrap" {
			time.Sleep(400 * time.Millisecond)
		}
		return run(ctx, name, args...)
	}
	err = map[string]func() error{
		"check":    func() error { return f.env.Check(t.Context()) },
		"setup":    func() error { return f.env.Setup(t.Context()) },
		"upgrade":  func() error { return f.env.Setup(t.Context()) },
		"doctor":   func() error { return f.env.Doctor(t.Context(), false) },
		"problems": func() error { return f.env.Doctor(t.Context(), false) },
		"token":    func() error { return f.env.TokenAdd(t.Context(), "") },
		"restart":  func() error { return f.env.Restart(t.Context()) },
		"remove":   func() error { return f.env.Remove(t.Context()) },
	}[command]()
	if err != nil {
		u := ui.New(os.Stderr)
		u.Error(err)
		u.End()
	}
}
