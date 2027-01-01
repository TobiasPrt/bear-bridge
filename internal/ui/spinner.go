package ui

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	clearLine  = "\r\x1b[K"
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"

	frameTime   = 80 * time.Millisecond
	showSeconds = 3 * time.Second // how long a wait is before it shows its time
)

var frames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

type spinner struct {
	text  string
	start time.Time
	quit  chan struct{}
	gone  chan struct{}
}

// Wait shows that something is going on until stop is called. Stop may be
// called twice. Outside a terminal it does nothing. A Wait inside another one changes nothing.
func (u *UI) Wait(text string) (stop func()) {
	if !u.terminal {
		return func() {}
	}
	if u.asked {
		u.Gap()
	}
	s := &spinner{text: text, start: time.Now(), quit: make(chan struct{}), gone: make(chan struct{})}
	u.mu.Lock()
	if u.spin != nil {
		u.mu.Unlock()
		return func() {}
	}
	u.spin = s
	u.mu.Unlock()

	// The cursor is hidden meanwhile. It must come back, whatever ends this.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGTSTP)
	u.raw(hideCursor)
	go func() {
		defer close(s.gone)
		tick := time.NewTicker(frameTime)
		defer tick.Stop()
		for i := 0; ; i++ {
			u.raw(u.frame(s, i))
			select {
			case <-tick.C:
			case <-s.quit:
				u.raw(clearLine + showCursor)
				signal.Stop(signals)
				return
			case got := <-signals:
				u.raw(clearLine + showCursor)
				if got == syscall.SIGTSTP { // Ctrl-Z; goes on after fg
					_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
					u.raw(hideCursor)
					continue
				}
				os.Exit(128 + int(got.(syscall.Signal)))
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(s.quit)
		<-s.gone
		u.mu.Lock()
		u.spin = nil
		u.mu.Unlock()
	})
}

func (u *UI) raw(text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, _ = io.WriteString(u.out, text)
}

// frame draws the line. It is cut to the width: a line that wraps could not be
// cleared again.
func (u *UI) frame(s *spinner, i int) string {
	seconds := ""
	if d := time.Since(s.start); d >= showSeconds {
		seconds = fmt.Sprintf(" %ds", int(d.Seconds()))
	}
	text, room := s.text, max(min(u.columns(), maxWidth)-len(deeper)-len(seconds)-1, 1)
	if utf8.RuneCountInString(text) > room {
		text = string([]rune(text)[:room-1]) + "…"
	}
	return "\r" + indent + u.paint(blue, string(frames[i%len(frames)])) + " " + text + u.paint(faint, seconds) + "\x1b[K"
}
