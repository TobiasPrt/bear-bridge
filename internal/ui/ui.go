// Package ui writes what a person sees. In a terminal it wraps lines, uses a
// few colours and shows a spinner while something is waited for. Everywhere
// else, such as in a pipe or a log, the same text comes out plain.
package ui

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/term"
)

const (
	maxWidth = 80
	minWidth = 30
	indent   = "  "
	deeper   = "    "
)

// UI writes to one place, such as standard output.
type UI struct {
	out      io.Writer
	terminal bool
	color    bool
	columns  func() int

	mu    sync.Mutex
	gap   bool // the last line was empty
	asked bool // the last line was an answer
	spin  *spinner
}

// New returns a UI for a file. Only a terminal that understands control codes
// gets them, and colours only without NO_COLOR (https://no-color.org).
func New(f *os.File) *UI {
	fd := int(f.Fd())
	terminal, color := mode(term.IsTerminal(fd), os.Getenv)
	if !terminal {
		return Plain(f)
	}
	return Terminal(f, color, func() int {
		columns, _, err := term.GetSize(fd)
		if err != nil {
			return maxWidth
		}
		return columns
	})
}

func mode(isTerminal bool, getenv func(string) string) (terminal, color bool) {
	t := getenv("TERM")
	terminal = isTerminal && t != "" && t != "dumb"
	return terminal, terminal && getenv("NO_COLOR") == ""
}

// Plain returns a UI without control codes.
func Plain(out io.Writer) *UI { return &UI{out: out} }

// Terminal returns a UI for a terminal. columns tells how wide it is now.
func Terminal(out io.Writer, color bool, columns func() int) *UI {
	return &UI{out: out, terminal: true, color: color, columns: columns}
}

// The colours have about the same contrast on a white and on a black
// background. The signs in front of a line say the same without colour.
const (
	bold   = "1"
	faint  = "38;5;244"
	green  = "38;5;29"
	yellow = "38;5;136"
	red    = "38;5;167"
	blue   = "38;5;32"
)

func (u *UI) paint(style, text string) string {
	if !u.color || text == "" {
		return text
	}
	return "\x1b[" + style + "m" + text + "\x1b[0m"
}

// toCopy finds what somebody may want to copy out of a sentence.
var toCopy = regexp.MustCompile(`https?://[^\s,;)]+|bear-bridge (?:setup|check|restart|remove|help|doctor(?: --cloudflare)?|token(?: list| (?:add|remove)(?: [a-z0-9][a-z0-9-]*)?)?)|brew (?:un)?install [a-z-]+|xcode-select --install`)

// marked paints what can be copied.
func (u *UI) marked(text string) string {
	return toCopy.ReplaceAllStringFunc(text, func(s string) string { return u.paint(blue, s) })
}

// wrap breaks text at spaces so that it fits next to an indentation. Outside a
// terminal a line stays whole. What can be copied is never broken.
func (u *UI) wrap(text string, used int) []string {
	if !u.terminal {
		return strings.Split(text, "\n")
	}
	const glue = "\x00"
	width := max(min(u.columns(), maxWidth), minWidth) - used
	var lines []string
	for paragraph := range strings.SplitSeq(text, "\n") {
		paragraph = toCopy.ReplaceAllStringFunc(paragraph, func(s string) string { return strings.ReplaceAll(s, " ", glue) })
		line := ""
		for word := range strings.FieldsSeq(paragraph) {
			if line != "" && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > width {
				lines = append(lines, line)
				line = ""
			}
			if line != "" {
				line += " "
			}
			line += word
		}
		lines = append(lines, line)
	}
	for i := range lines {
		lines[i] = strings.ReplaceAll(lines[i], glue, " ")
	}
	return lines
}

// write is the only way to the output, except for the spinner.
func (u *UI) write(text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.spin != nil {
		text = clearLine + text
	}
	_, _ = io.WriteString(u.out, text)
}

func (u *UI) line(text string) {
	if u.asked {
		u.Gap()
	}
	u.write(text + "\n")
	u.gap = false
}

// block writes text with first in front of it and the other lines aligned.
func (u *UI) block(first string, width int, text string, paint func(string) string) {
	for i, l := range u.wrap(text, width) {
		if i == 0 {
			u.line(first + paint(l))
		} else {
			u.line(strings.Repeat(" ", width) + paint(l))
		}
	}
}

// Gap makes sure that there is one empty line.
func (u *UI) Gap() {
	if !u.gap {
		u.write("\n")
	}
	u.gap, u.asked = true, false
}

// Title opens the output of a command.
func (u *UI) Title(name, version, text string) {
	u.Gap()
	u.line(indent + u.paint(bold, name) + " " + u.paint(faint, version))
	if text != "" {
		u.Text("%s", text)
	}
}

// Section writes a heading with room around it.
func (u *UI) Section(format string, args ...any) {
	u.Gap()
	u.block(indent, len(indent), fmt.Sprintf(format, args...), func(s string) string { return u.paint(bold, s) })
	u.Gap()
}

// Step is the heading of one of several steps.
func (u *UI) Step(n, of int, what string) {
	u.Gap()
	u.line(indent + u.paint(faint, fmt.Sprintf("Step %d of %d:", n, of)) + " " + u.paint(bold, what))
	u.Gap()
}

// Text writes a paragraph.
func (u *UI) Text(format string, args ...any) {
	u.block(indent, len(indent), fmt.Sprintf(format, args...), u.marked)
}

// Strong writes a paragraph that matters more than the others.
func (u *UI) Strong(format string, args ...any) {
	u.block(indent, len(indent), fmt.Sprintf(format, args...), func(s string) string { return u.paint(bold, s) })
}

func (u *UI) sign(style, sign, text string) {
	u.block(indent+u.paint(style, sign)+" ", len(deeper), text, u.marked)
}

// Done says what went well.
func (u *UI) Done(format string, args ...any) { u.sign(green, "✓", fmt.Sprintf(format, args...)) }

// Warn says what needs attention but stops nothing.
func (u *UI) Warn(format string, args ...any) { u.sign(yellow, "!", fmt.Sprintf(format, args...)) }

// Fail says what is wrong and how to fix it.
func (u *UI) Fail(what, fix string) {
	u.sign(red, "✗", what)
	u.block(deeper+u.paint(faint, "→")+" ", len(deeper)+2, fix, u.marked)
}

// Invalid says what is wrong with an answer. The question follows again.
func (u *UI) Invalid(err error) {
	u.asked = false
	u.sign(yellow, "!", err.Error())
}

// Error is the last thing that a failed command says.
func (u *UI) Error(err error) {
	text := err.Error()
	if !u.terminal {
		u.write("\nbear-bridge: " + text + "\n")
		return
	}
	first, size := utf8.DecodeRuneInString(text)
	u.Gap()
	u.sign(red, "✗", strings.ToUpper(string(first))+text[size:])
}

// Number writes one step of an instruction.
func (u *UI) Number(n int, format string, args ...any) {
	u.block(fmt.Sprintf("%s%d. ", indent, n), len(indent)+3, fmt.Sprintf(format, args...), u.marked)
}

// Table aligns the cells of each column. It belongs to the line before it.
func (u *UI) Table(rows [][]string) {
	widths := map[int]int{}
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range rows {
		line := indent + "   "
		for i, cell := range row {
			line += cell
			if i < len(row)-1 {
				line += strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)+2)
			}
		}
		u.line(line)
	}
}

// Command explains one command in the help.
func (u *UI) Command(command, text string) {
	u.line(indent + u.paint(blue, command) + strings.Repeat(" ", max(36-utf8.RuneCountInString(command), 1)) + text)
}

// Item writes a label with a text below it.
func (u *UI) Item(label, text string) {
	u.line(indent + label)
	u.block(deeper, len(deeper), text, u.marked)
}

// Copy writes a label with something to copy below it. That is never broken
// into lines, so that it can be copied whole. The label may be empty.
func (u *UI) Copy(label, value string) {
	if label != "" {
		u.line(indent + label)
	}
	u.line(deeper + u.paint(blue, value))
}

// Ask writes a question. The answer is typed behind it.
func (u *UI) Ask(question, preset string) {
	u.Gap()
	if preset != "" {
		preset = "[" + preset + "]"
	}
	if !u.terminal {
		if preset != "" {
			question += " " + preset
		}
		u.write(indent + question + ": ")
	} else {
		u.Strong("%s", question)
		if preset != "" {
			preset = u.paint(faint, preset) + " "
		}
		u.write(indent + preset + u.paint(blue, "›") + " ")
	}
	u.gap, u.asked = false, true
}

// Pause asks for Enter only. It belongs to the line before it.
func (u *UI) Pause(question string) {
	u.write(indent + u.paint(bold, question+":") + " ")
	u.gap, u.asked = false, true
}

// EndLine ends the line of an answer that the terminal did not show.
func (u *UI) EndLine() { u.write("\n") }

// End leaves room before the next prompt of the shell.
func (u *UI) End() {
	if u.terminal {
		u.Gap()
	}
}
