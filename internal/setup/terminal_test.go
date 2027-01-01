package setup

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/ui"
	"github.com/TobiasPrt/bear-bridge/internal/ui/uitest"
)

// In a terminal the commands do and say the same as in a pipe.
func TestTerminalSaysTheSame(t *testing.T) {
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
			all = append(all, strings.Fields(text)...)
		}
		f.setup("", host, "not an address", email, "", cftest.Token)
		took()
		f.answer(cftest.Token)
		if err := f.env.Doctor(t.Context(), true); err != nil {
			t.Error(err)
		}
		took()
		f.answer(cftest.Token)
		if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
			t.Error(err)
		}
		took()
		f.answer(cftest.Token)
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
// BEAR_DEMO is setup, doctor, problems, token or restart. The API token is
// made-up-api-token.
func TestDemo(t *testing.T) {
	command := os.Getenv("BEAR_DEMO")
	if command == "" {
		t.Skip("BEAR_DEMO is not set")
	}
	f := newFixture(t)
	f.env.Version, f.running = "0.2.0", "0.2.0"
	t.Setenv("HOME", t.TempDir())
	dir, err := config.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	f.env.Dir = dir
	if err := f.env.Dir.Save(config.Config{BearCLI: f.bear.Path}); err != nil {
		t.Fatal(err)
	}
	if command != "setup" {
		f.setup("", host, email, "", cftest.Token)
	}
	if command == "problems" {
		f.foreign[config.DefaultMetrics], f.noBear = true, true
	}

	f.out = &bytes.Buffer{}
	f.env.UI, f.env.In = ui.New(os.Stdout), bufio.NewReader(os.Stdin)
	f.env.ReadSecret = func() (string, error) { return readSecret(f.env.In) }
	f.env.HTTP.Transport = slow{f}
	f.env.Sleep = time.Sleep
	run := f.env.Run
	f.env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if filepath.Base(name) == "launchctl" && args[0] == "bootstrap" {
			time.Sleep(400 * time.Millisecond)
		}
		return run(ctx, name, args...)
	}
	switch command {
	case "setup":
		err = f.env.Setup(t.Context())
	case "token":
		err = f.env.TokenAdd(t.Context(), "")
	case "restart":
		err = f.env.Restart(t.Context())
	default:
		err = f.env.Doctor(t.Context(), false)
	}
	if err != nil {
		u := ui.New(os.Stderr)
		u.Error(err)
		u.End()
	}
}
