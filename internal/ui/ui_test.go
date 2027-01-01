package ui

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/TobiasPrt/bear-bridge/internal/ui/uitest"
)

func TestMain(m *testing.M) {
	if os.Getenv("UI_TEST_WAIT") != "" { // see TestInterrupt
		Terminal(os.Stdout, true, func() int { return 80 }).Wait("Something slow")
		time.Sleep(time.Minute)
	}
	os.Exit(m.Run())
}

const long = "Check in the settings that everything is switched on, because without that the agents see old notes, then run: bear-bridge token remove my-bot"

// show uses everything that writes.
func show(u *UI) {
	u.Title("bear-bridge", "1.2.3", "Put your notes online.")
	u.Step(1, 2, "This Mac")
	u.Text("%s", long)
	u.Pause("Then press Enter")
	u.EndLine()
	stop := u.Wait("Read from Bear")
	stop()
	stop()
	u.Done("Bear is running")
	u.Warn("%s", long)
	u.Fail("The tunnel: not connected", long)
	u.Section("Your choices")
	u.Ask("Days until you have to sign in again", "30")
	u.EndLine()
	u.Invalid(errors.New("Enter a number"))
	u.Number(1, "%s", long)
	u.Table([][]string{{"Account", "Tunnel", "Edit"}, {"Zone", "DNS", "Read"}})
	u.Command("bear-bridge setup", "install")
	u.Item("Claude", long)
	u.Copy("Claude Code", "claude mcp add --transport http bear https://a-rather-long-name.example.com/mcp")
	u.Error(errors.New("first line\nsecond line"))
	u.End()
}

func TestPlainHasNoControlCodes(t *testing.T) {
	var out bytes.Buffer
	show(Plain(&out))
	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Errorf("control codes: %q", out.String())
	}
	for _, want := range []string{
		"\n  bear-bridge 1.2.3\n  Put your notes online.\n\n  Step 1 of 2: This Mac\n\n",
		"  " + long + "\n  Then press Enter: \n\n  ✓ Bear is running\n  ! " + long + "\n  ✗ The tunnel: not connected\n    → " + long + "\n",
		"\n\n  Days until you have to sign in again [30]: \n  ! Enter a number\n",
		"     Account  Tunnel  Edit\n     Zone     DNS     Read\n",
		"\nbear-bridge: first line\nsecond line\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestTerminal(t *testing.T) {
	for _, columns := range []int{80, 50, 200} {
		for _, color := range []bool{true, false} {
			var out bytes.Buffer
			show(Terminal(&out, color, func() int { return columns }))
			if got := strings.Contains(out.String(), "\x1b[38;5;29m✓\x1b[0m Bear"); got != color {
				t.Errorf("colour %v, want %v", got, color)
			}
			if !color && strings.Contains(strings.NewReplacer(hideCursor, "", showCursor, "", clearLine, "", "\x1b[K", "").Replace(out.String()), "\x1b[") {
				t.Errorf("colours without colour: %q", out.String())
			}
			text := uitest.Screen(t, out.String())
			for line := range strings.Lines(text) {
				line = strings.TrimSuffix(line, "\n")
				if utf8.RuneCountInString(line) > min(columns, 80) && !strings.Contains(line, "claude mcp add") {
					t.Errorf("wider than %d: %q", columns, line)
				}
			}
			// The signs say everything that the colours say, and what can be
			// copied is in one piece.
			for _, want := range []string{"  ✓ Bear is running\n", "\n  ! Check", "\n  ✗ The tunnel: not connected\n    → ", "bear-bridge token remove my-bot",
				"\n  [30] › \n  ! Enter a number\n", "\n    claude mcp add --transport http bear https://a-rather-long-name.example.com/mcp\n", "\n  ✗ First line\n    second line\n\n"} {
				if !strings.Contains(text, want) {
					t.Errorf("%d columns: the screen lacks %q:\n%s", columns, want, text)
				}
			}
			if strings.Contains(text, "Read from Bear") || strings.Contains(text, "\n\n\n") {
				t.Errorf("the spinner or a second empty line stayed:\n%s", text)
			}
		}
	}
}

func TestMode(t *testing.T) {
	for _, tt := range []struct {
		terminal        bool
		term, noColor   string
		codes, coloured bool
	}{
		{true, "xterm-256color", "", true, true},
		{true, "xterm-256color", "1", true, false},
		{true, "dumb", "", false, false},
		{true, "", "", false, false},
		{false, "xterm-256color", "", false, false},
	} {
		env := map[string]string{"TERM": tt.term, "NO_COLOR": tt.noColor}
		codes, coloured := mode(tt.terminal, func(k string) string { return env[k] })
		if codes != tt.codes || coloured != tt.coloured {
			t.Errorf("%+v: got %v %v", tt, codes, coloured)
		}
	}
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if New(f).terminal {
		t.Error("a file counts as a terminal")
	}
}

func TestWaitShowsTheTimeAndFits(t *testing.T) {
	u := Terminal(&bytes.Buffer{}, false, func() int { return 40 })
	s := &spinner{text: strings.Repeat("wait ", 20), start: time.Now().Add(-12 * time.Second)}
	got := strings.TrimSuffix(strings.TrimPrefix(u.frame(s, 3), "\r"), "\x1b[K")
	if !strings.HasSuffix(got, "… 12s") || utf8.RuneCountInString(got) >= 40 {
		t.Errorf("%q", got)
	}
}

func TestWriteWhileWaiting(t *testing.T) {
	var out bytes.Buffer
	u := Terminal(&out, true, func() int { return 80 })
	stop := u.Wait("Outer")
	u.Wait("Inner")() // must not end the outer one
	u.Warn("Something happened")
	stop()
	if got := uitest.Screen(t, out.String()); got != "  ! Something happened\n" {
		t.Errorf("%q", got)
	}
}

// Ctrl-C while something is waited for must give the cursor back.
func TestInterrupt(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "UI_TEST_WAIT=1")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(pipe)
	var out strings.Builder
	for !strings.Contains(out.String(), "Something slow") {
		b, err := r.ReadByte()
		if err != nil {
			t.Fatal(err)
		}
		out.WriteByte(b)
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if _, err := r.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Errorf("ended with %v, want exit status 130", err)
	}
	if !strings.HasSuffix(out.String(), clearLine+showCursor) {
		t.Errorf("the terminal is left as %q", out.String())
	}
}
