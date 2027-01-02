package setup

import (
	"bufio"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"

	"golang.org/x/term"
)

// terminal brings the terminal back to normal while a secret is typed.
var terminal atomic.Pointer[func()]

func restoreTerminal() {
	if f := terminal.Swap(nil); f != nil {
		(*f)()
	}
}

// readSecret reads a line without showing it. Ctrl-C leaves the terminal as it
// was.
func readSecret(in *bufio.Reader) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := in.ReadString('\n')
		if line != "" {
			err = nil
		}
		return strings.TrimSpace(line), err
	}
	before, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	back := func() {
		_ = term.Restore(fd, before)
		_, _ = os.Stdout.WriteString("\n")
	}
	terminal.Store(&back)
	defer terminal.Store(nil)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-stop:
			restoreTerminal()
			os.Exit(130)
		case <-finished:
		}
	}()
	secret, err := term.ReadPassword(fd)
	return string(secret), err
}
