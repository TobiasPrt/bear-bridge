package setup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
)

// The commands talk either to a person in a terminal or to a program, such as
// the app. Both go through this file, so that they get the same steps. What a
// program gets is described in docs/json.md.

// States of a check.
const (
	stateRunning = "running"
	stateDone    = "done"
	stateWarning = "warning"
	stateFailed  = "failed"
	stateUnknown = "unknown"
)

type object = map[string]any

// Wire talks to a program: one JSON object per line, in both directions.
type Wire struct {
	mu  sync.Mutex
	out io.Writer
	in  chan message
}

type message struct {
	ID     string `json:"id"`
	Answer any    `json:"answer"`
	Check  any    `json:"check"`
	Back   bool   `json:"back"`
	Again  bool   `json:"again"`
	Cancel bool   `json:"cancel"`
	broken bool
}

// NewWire reads answers from in and writes events to out.
func NewWire(in io.Reader, out io.Writer) *Wire {
	w := &Wire{out: out, in: make(chan message)}
	go func() {
		defer close(w.in)
		lines := bufio.NewScanner(in)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			if strings.TrimSpace(lines.Text()) == "" {
				continue
			}
			var m message
			if json.Unmarshal(lines.Bytes(), &m) != nil {
				m = message{broken: true}
			}
			w.in <- m
		}
	}()
	return w
}

func (w *Wire) send(kind string, fields object) {
	fields["event"] = kind
	data, err := json.Marshal(fields)
	if err != nil {
		data = []byte(`{"event":"end","ok":false,"error":{"code":"internal","text":"internal error"}}`)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = w.out.Write(append(data, '\n'))
}

// End is the last event of a command that failed.
func (w *Wire) End(err error) {
	w.send("end", object{"ok": false, "error": object{"code": errorCode(err), "text": err.Error()}})
}

func errorCode(err error) string {
	for _, e := range []struct {
		err  error
		code string
	}{
		{ErrMovedBack, "moved_back"}, {ErrStopped, "stopped"}, {ErrProblems, "problems"}, {errNotInstalled, "not_installed"}, {cloudflare.ErrSignInPort, "sign_in_port"},
	} {
		if errors.Is(err, e.err) {
			return e.code
		}
	}
	if cloudflare.Forbidden(err) {
		return "not_allowed"
	}
	return "error"
}

func text(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v), true
	case float64:
		return fmt.Sprint(v), true
	case bool:
		return map[bool]string{true: "yes", false: "no"}[v], true
	}
	return "", false
}

// start opens the output of a command.
func (e *Env) start(command, about string, more object) {
	e.UI.Title("bear-bridge", e.Version, about)
	if e.App != nil {
		if more == nil {
			more = object{}
		}
		more["command"], more["version"], more["protocol"] = command, e.Version, 1
		e.App.send("start", more)
	}
}

// finish is the last event of a command that went well.
func (e *Env) finish(result object) {
	if e.App != nil {
		if result == nil {
			result = object{}
		}
		e.App.send("end", object{"ok": true, "result": result})
	}
	e.UI.End()
}

func (e *Env) step(n, of int, id, what string) {
	e.UI.Step(n, of, what)
	if e.App != nil {
		e.App.send("step", object{"id": id, "number": n, "of": of, "text": what})
	}
}

// tell sends the state of a check to a program only.
func (e *Env) tell(id, state, what string, more object) {
	if e.App == nil {
		return
	}
	event := object{"id": id, "state": state, "text": what}
	for k, v := range more {
		event[k] = v
	}
	e.App.send("check", event)
}

// waiting runs work and shows meanwhile that something is going on. The caller
// says how it ended.
func (e *Env) waiting(id, what string, work func() error) error {
	e.tell(id, stateRunning, what, nil)
	defer e.UI.Wait(what)()
	return work()
}

func (e *Env) done(id, format string, args ...any) {
	e.UI.Done(format, args...)
	e.tell(id, stateDone, fmt.Sprintf(format, args...), nil)
}

// warn says what needs attention but stops nothing.
func (e *Env) warn(id, format string, args ...any) {
	e.UI.Warn(format, args...)
	e.tell(id, stateWarning, fmt.Sprintf(format, args...), nil)
}

func (e *Env) fail(id, what string, err error, fix string) {
	e.UI.Fail(what+": "+err.Error(), fix)
	e.tell(id, stateFailed, what, object{"error": err.Error(), "fix": fix, "do": command(fix)})
}

// command finds the command in an advice, for a program that has a button for
// it. It is empty when the owner has to do something.
func command(fix string) string {
	for _, c := range []string{"setup", "restart"} {
		if strings.HasPrefix(fix, "run: bear-bridge "+c) {
			return c
		}
	}
	return ""
}

// open opens a page in the browser. A program opens it itself.
func (e *Env) open(id, url string) {
	if e.App != nil {
		e.App.send("open", object{"id": id, "url": url})
		return
	}
	e.UI.Text("Opening %s", url)
	if err := e.OpenURL(url); err != nil {
		e.UI.Warn("That did not work. Open the address yourself.")
	}
}

// ErrStopped means that the owner ended the dialog.
var ErrStopped = errors.New("stopped; run the command again to go on")

var (
	errBack  = errors.New("back to the question before")
	errAgain = errors.New("look again what there is to choose")
	// errUnsure says that an answer can be used, but that nobody could confirm
	// it. A program must not call it available.
	errUnsure = errors.New("not checked")
)

type option struct {
	Value string `json:"value"`
	Text  string `json:"text"`
}

// Kinds of questions.
const (
	kindText     = "text"
	kindSecret   = "secret"
	kindChoice   = "choice"
	kindContinue = "continue"
	kindAddress  = "address" // only for programs; a person gets several questions
)

type question struct {
	ID, Kind, Text, Preset string
	Options                []option
	Check                  func(string) error
	Back                   bool   // a program may go back to the question before
	Again                  bool   // a program may ask to look again what there is to choose
	More                   object // for a program
}

// ask asks until the answer is right.
func (e *Env) ask(ctx context.Context, q question) (string, error) {
	check := func(answer string) error {
		if q.Kind == kindChoice && !slices.ContainsFunc(q.Options, func(o option) bool { return o.Value == answer }) {
			return fmt.Errorf("Enter a number from 1 to %d", len(q.Options))
		}
		if q.Check != nil {
			return q.Check(answer)
		}
		return nil
	}
	if e.App != nil {
		return e.App.ask(ctx, q, check)
	}
	preset := q.Preset
	if q.Kind == kindChoice {
		e.UI.Gap()
		e.UI.Strong("%s", q.Text)
		for i, o := range q.Options {
			e.UI.Number(i+1, "%s", o.Text)
			if o.Value == q.Preset {
				preset = fmt.Sprint(i + 1)
			}
		}
	}
	for {
		var answer string
		var err error
		switch q.Kind {
		case kindSecret:
			e.UI.Ask(q.Text, "")
			answer, err = e.ReadSecret()
			e.UI.EndLine()
			if err != nil {
				err = ErrStopped
			}
			answer = strings.TrimSpace(answer)
		case kindContinue:
			if q.Text != "" {
				e.UI.Text("%s", q.Text)
			}
			e.UI.Pause("Then press Enter")
			answer, err = e.answer("")
		case kindChoice:
			e.UI.Ask("Your choice", preset)
			answer, err = e.answer(preset)
			for i, o := range q.Options {
				if answer == fmt.Sprint(i+1) {
					answer = o.Value
				}
			}
		default:
			e.UI.Ask(q.Text, preset)
			answer, err = e.answer(preset)
		}
		if err != nil {
			return "", err
		}
		if err = check(answer); err == nil || errors.Is(err, errUnsure) {
			return answer, nil
		}
		if !invalid(err) {
			return "", err
		}
		e.UI.Invalid(err)
	}
}

// problem is an error that no other answer can repair.
type problem struct{ error }

func (p problem) Unwrap() error { return p.error }

func invalid(err error) bool {
	var p problem
	return !errors.As(err, &p)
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

func (e *Env) pause(ctx context.Context, id, text string) error {
	_, err := e.ask(ctx, question{ID: id, Kind: kindContinue, Text: text})
	return err
}

func (w *Wire) ask(ctx context.Context, q question, check func(string) error) (string, error) {
	event := object{"id": q.ID, "kind": q.Kind, "text": q.Text, "preset": q.Preset}
	if q.Options != nil {
		event["options"] = q.Options
	}
	if q.Back {
		event["back"] = true
	}
	if q.Again {
		event["again"] = true
	}
	for k, v := range q.More {
		event[k] = v
	}
	again := func(why string) {
		event["error"] = why
		w.send("question", event)
	}
	w.send("question", event)
	for {
		var m message
		ok := false
		select {
		case m, ok = <-w.in:
		case <-ctx.Done():
		}
		switch {
		case !ok || m.Cancel:
			return "", ErrStopped
		case m.broken:
			again("the answer is not JSON")
			continue
		case m.ID != q.ID:
			again("the answer is for another question")
			continue
		case m.Back && q.Back:
			return "", errBack
		case m.Again && q.Again:
			return "", errAgain
		}
		if value, ok := text(m.Check); ok {
			checked := object{"id": q.ID, "value": value, "ok": true}
			if err := check(value); errors.Is(err, errUnsure) {
				checked["unsure"] = true
			} else if err != nil {
				if !invalid(err) {
					return "", err
				}
				checked["ok"], checked["error"] = false, err.Error()
			}
			w.send("checked", checked)
			continue
		}
		answer, ok := text(m.Answer)
		if !ok && m.Answer != nil || !ok && q.Kind != kindContinue {
			again("the answer is missing")
			continue
		}
		if answer == "" && q.Kind != kindSecret {
			answer = q.Preset
		}
		err := check(answer)
		if err == nil || errors.Is(err, errUnsure) {
			return answer, nil
		}
		if !invalid(err) {
			return "", err
		}
		again(err.Error())
	}
}

func oneLine(err error) string { return strings.ReplaceAll(err.Error(), "\n", "; ") }

// atEnd registers what has to happen at the end of the command, also when it
// fails or is stopped.
func (e *Env) atEnd(f func(context.Context)) {
	e.endings.Lock()
	defer e.endings.Unlock()
	e.endings.list = append(e.endings.list, f)
}

type endings struct {
	sync.Mutex
	list []func(context.Context)
}

// Close gives back what the command held, such as the access to Cloudflare.
func (e *Env) Close() {
	restoreTerminal()
	e.endings.Lock()
	list := e.endings.list
	e.endings.list = nil
	e.endings.Unlock()
	for _, f := range slices.Backward(list) {
		f(context.Background())
	}
}
