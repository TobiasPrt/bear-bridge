// Package beartest is a stand-in for bearcli, for tests. It keeps its notes in
// a JSON file and behaves like Bear 3.0.8 where the bridge depends on it.
//
// A test package calls Main first thing in TestMain; New then writes a small
// script that runs the test binary as bearcli.
package beartest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const envState = "BEARTEST_STATE"

// Note is a note in the fake.
type Note struct {
	ID       string   `json:"id"`
	Content  string   `json:"content"`
	Location string   `json:"location"`
	Pins     []string `json:"pins"`
	Locked   bool     `json:"locked"`
	Vague    bool     `json:"vague"` // answers do not say whether it is locked
	Created  string   `json:"created"`
}

type db struct {
	Notes []*Note `json:"notes"`
	Calls []Call  `json:"calls"`
	Next  int     `json:"next"`
	Odd   bool    `json:"odd"`
	Lock  AppLock `json:"lock"`
}

// Call is one call that reached the fake.
type Call struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}

// Fake is a fake Bear.
type Fake struct {
	t    *testing.T
	Path string // use as bearcli
	file string
}

// New returns an empty fake Bear.
func New(t *testing.T) *Fake {
	t.Helper()
	f, err := Install(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.t = t
	return f
}

// Install puts a fake Bear into a folder, for a program that is not a test.
func Install(dir string) (*Fake, error) {
	f := &Fake{Path: filepath.Join(dir, "bearcli"), file: filepath.Join(dir, "state.json")}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// The race detector otherwise sleeps a second at the end of each process.
	script := fmt.Sprintf("#!/bin/sh\nGORACE=atexit_sleep_ms=0 %s='%s' exec '%s' \"$@\"\n", envState, f.file, self)
	return f, os.WriteFile(f.Path, []byte(script), 0o700)
}

// Put adds or replaces notes, like an edit of the owner in the app.
func (f *Fake) Put(notes ...Note) {
	if f.t != nil {
		f.t.Helper()
	}
	update(f.file, func(d *db) {
		for _, n := range notes {
			if n.Location == "" {
				n.Location = "notes"
			}
			d.Notes = slices.DeleteFunc(d.Notes, func(x *Note) bool { return x.ID == n.ID })
			d.Notes = append(d.Notes, &n)
		}
	})
}

// Get returns a note.
func (f *Fake) Get(id string) Note {
	f.t.Helper()
	var out Note
	update(f.file, func(d *db) {
		for _, n := range d.Notes {
			if n.ID == id {
				out = *n
			}
		}
	})
	if out.ID == "" {
		f.t.Fatalf("no note %s", id)
	}
	return out
}

// Notes returns all notes.
func (f *Fake) Notes() []Note {
	var out []Note
	update(f.file, func(d *db) {
		for _, n := range d.Notes {
			out = append(out, *n)
		}
	})
	return out
}

// Calls returns the names of the tools that were called since the last time.
func (f *Fake) Calls() []Call {
	var out []Call
	update(f.file, func(d *db) { out, d.Calls = d.Calls, nil })
	return out
}

// AnswerOddly changes the form of list_tags and list_pins, as an update of Bear
// could.
func (f *Fake) AnswerOddly() { update(f.file, func(d *db) { d.Odd = true }) }

// AppLock is how the fake refuses everything while Bear's app lock is on. It is
// not known which of the two Bear does.
type AppLock string

const (
	Unlocked      AppLock = ""
	LockedAtStart AppLock = "start"   // bearcli says it and ends
	LockedAnswers AppLock = "answers" // each tool refuses
)

const (
	appLockCode = "app_lock_enabled"
	appLockText = "Bear’s app lock is enabled; disable it in Bear’s settings to use the CLI."
)

// LockApp switches Bear's app lock on or off.
func (f *Fake) LockApp(l AppLock) { update(f.file, func(d *db) { d.Lock = l }) }

// Overlapped says whether two writes ever ran at the same time.
func (f *Fake) Overlapped() bool {
	_, err := os.Stat(f.file + ".overlap")
	return err == nil
}

func update(file string, change func(*db)) {
	lock, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		panic(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		panic(err)
	}
	var d db
	if data, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(data, &d); err != nil {
			panic(err)
		}
	}
	change(&d)
	data, _ := json.Marshal(d)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		panic(err)
	}
}

// Main runs the process as bearcli when a fake started it. Otherwise it
// returns.
func Main() {
	file := os.Getenv(envState)
	if file == "" {
		return
	}
	s := &server{file: file}
	update(file, func(d *db) { s.lock = d.Lock })
	if s.lock == LockedAtStart {
		fmt.Fprintln(os.Stderr, "Error: "+appLockText)
		os.Exit(1)
	}
	for _, a := range os.Args[1:] {
		if v, ok := strings.CutPrefix(a, "--exclude-tags="); ok {
			s.exclude = strings.Split(v, ",")
		}
		if v, ok := strings.CutPrefix(a, "--only-tags="); ok {
			s.only = strings.Split(v, ",")
		}
	}
	if err := s.run(); err != nil && !strings.Contains(err.Error(), "EOF") {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type server struct {
	file          string
	exclude, only []string
	lock          AppLock
}

type refusal struct{ code, message string }

func (r refusal) Error() string { return r.code }

// locked is how Bear may refuse a locked note. Its real code and text are
// unknown: bearcli cannot lock a note. This one tells as much as possible.
func locked(n *Note) refusal {
	return refusal{"note_locked", fmt.Sprintf("Note %s is locked: %s %v", n.ID, title(n), tagsOf(n.Content))}
}

const (
	readTool  = true
	writeTool = false
)

func (s *server) run() error {
	m := mcp.NewServer(&mcp.Implementation{Name: "bearcli", Version: "3.0.8 (fake)"},
		&mcp.ServerOptions{Instructions: "Use the bearcli CLI on this Mac."})
	byID := []string{"id", "title"}
	add := func(name string, readOnly bool, args []string, run func(*db, map[string]any) (any, error)) {
		props := map[string]any{}
		for _, a := range args {
			props[a] = map[string]any{}
		}
		desc := "Does " + name + "."
		if slices.Contains(args, "expectedRemovedAttachments") {
			desc += " Attachment removals are gated: declare them via expectedRemovedAttachments, or call delete_attachment separately. Returns what changed.\n\nMore text."
		}
		m.AddTool(&mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
			InputSchema: map[string]any{"type": "object", "properties": props},
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			a := map[string]any{}
			_ = json.Unmarshal(req.Params.Arguments, &a)
			return s.call(name, readOnly, a, run), nil
		})
	}

	add("get_note", readTool, append([]string{"includeContent"}, byID...), func(d *db, a map[string]any) (any, error) {
		n, err := s.find(d, a)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"metadata": meta(n)}
		if a["includeContent"] == true {
			if n.Locked {
				return nil, locked(n)
			}
			out["content"] = n.Content
		}
		return out, nil
	})
	// text adds a tool that reads the text of one note; about adds one that
	// answers from what Bear shows of a locked note too.
	text := func(name string, args []string, run func(*Note, map[string]any) map[string]any) {
		add(name, readTool, append(args, byID...), func(d *db, a map[string]any) (any, error) {
			n, err := s.find(d, a)
			if err != nil {
				return nil, err
			}
			if n.Locked {
				return nil, locked(n)
			}
			return run(n, a), nil
		})
	}
	text("read_note_content", []string{"address", "offset", "limit", "futureArg"}, func(n *Note, _ map[string]any) map[string]any {
		return map[string]any{"content": n.Content, "hash": hash(n.Content)}
	})
	text("read_note_outline", []string{"address"}, func(n *Note, _ map[string]any) map[string]any {
		return map[string]any{"outline": []any{map[string]any{"address": "# " + title(n), "offset": 0, "length": len(n.Content)}}}
	})
	text("search_in_note", []string{"string", "address", "context", "limit"}, func(n *Note, a map[string]any) map[string]any {
		matches := []any{}
		if at := strings.Index(n.Content, a["string"].(string)); at >= 0 {
			matches = append(matches, map[string]any{"offset": at, "snippet": n.Content, "source": "body"})
		}
		return map[string]any{"matches": matches}
	})
	// all says what an answer without a note takes from one; nil when it needs a
	// note.
	about := func(name string, all, run func(*Note) []string, result func([]string) any) {
		add(name, readTool, byID, func(d *db, a map[string]any) (any, error) {
			list := []string{}
			if all != nil && a["id"] == nil && a["title"] == nil {
				for _, n := range d.Notes {
					list = append(list, all(n)...)
				}
				slices.Sort(list)
				if d.Odd {
					return map[string]any{"tags": strings.Join(list, " "), "pins": strings.Join(list, " ")}, nil
				}
				return result(slices.Compact(list)), nil
			}
			n, err := s.find(d, a)
			if err != nil {
				return nil, err
			}
			return result(append(list, run(n)...)), nil
		})
	}
	// With a scope, Bear also counts the tags in the archive and the trash.
	about("list_tags", func(n *Note) []string {
		if !s.visible(n) || s.scope() == nil && n.Location != "notes" {
			return nil
		}
		return tagsOf(n.Content)
	}, func(n *Note) []string { return tagsOf(n.Content) }, func(l []string) any { return map[string]any{"tags": l} })
	// Bear applies the scope to the names of the pins, not to the notes: it
	// shows pins of hidden notes too.
	about("list_pins", func(n *Note) []string {
		return slices.DeleteFunc(slices.Clone(n.Pins), func(p string) bool {
			p = strings.TrimPrefix(p, "#")
			return p != "global" && (slices.Contains(s.exclude, p) || len(s.only) > 0 && !slices.Contains(s.only, p))
		})
	}, func(n *Note) []string { return n.Pins }, func(l []string) any { return map[string]any{"pins": l} })
	about("list_attachments", nil, func(n *Note) []string { return attachments(n.Content) }, func(l []string) any {
		files := []any{}
		for _, f := range l {
			files = append(files, map[string]any{"filename": f, "size": 1})
		}
		return map[string]any{"attachments": files}
	})

	// The four forms of a list. Like Bear, it leaves locked notes out only when
	// texts are asked for.
	list := func(a map[string]any, notes []*Note, search bool) (any, error) {
		for _, k := range []string{"limit", "offset"} {
			if f, isNumber := a[k].(float64); a[k] != nil && (!isNumber || f < 0) {
				return nil, refusal{"usage", k + " must be non-negative"}
			}
		}
		where, _ := a["location"].(string)
		tag, _ := a["tag"].(string)
		withText := a["includeContent"] == true
		found := []any{}
		for _, n := range notes {
			if !s.visible(n) || withText && n.Locked || where == "" && n.Location != "notes" || where != "" && where != "all" && n.Location != where ||
				tag != "" && !slices.Contains(tagsOf(n.Content), tag) {
				continue
			}
			var e any = meta(n)
			if withText {
				e = map[string]any{"metadata": e, "content": n.Content}
			}
			switch {
			case search && withText:
				e = map[string]any{"note": e, "matchCount": 1}
			case search:
				e = map[string]any{"metadata": e, "matchCount": 1}
			}
			found = append(found, e)
		}
		total := len(found)
		if f, ok := a["offset"].(float64); ok {
			found = found[min(int(f), total):]
		}
		if f, ok := a["limit"].(float64); ok {
			found = found[:min(int(f), len(found))]
		}
		key := "metadata"
		switch {
		case search && withText:
			key = "resultsWithContent"
		case search:
			key = "results"
		case withText:
			key = "notes"
		}
		return map[string]any{key: found, "total": total}, nil
	}
	add("list_notes", readTool, []string{"includeContent", "limit", "location", "offset", "sort", "tag"}, func(d *db, a map[string]any) (any, error) {
		return list(a, d.Notes, false)
	})
	add("search_notes", readTool, []string{"query", "includeContent", "limit", "location", "offset", "sort"}, func(d *db, a map[string]any) (any, error) {
		q, _ := a["query"].(string)
		if q == "" {
			return nil, refusal{"usage", "Query is required"}
		}
		return list(a, slices.DeleteFunc(slices.Clone(d.Notes), func(n *Note) bool {
			switch q {
			case "@locked":
				return !n.Locked && !n.Vague
			case "-@locked":
				return n.Locked
			}
			return !strings.Contains(strings.ToLower(n.Content), strings.ToLower(q))
		}), true)
	})

	add("create_note", writeTool, []string{"title", "content", "tags", "ifNotExists"}, func(d *db, a map[string]any) (any, error) {
		t, _ := a["title"].(string)
		c, _ := a["content"].(string)
		if a["ifNotExists"] == true {
			if t == "" {
				return nil, refusal{"usage", "ifNotExists requires a title"}
			}
			// Bear passes over hidden notes here and creates a second one.
			for _, n := range d.Notes {
				if strings.EqualFold(title(n), t) && n.Location == "notes" && s.visible(n) {
					out := meta(n)
					out["content"] = n.Content
					if n.Locked && n.Vague {
						return nil, locked(n)
					}
					if n.Vague {
						delete(out, "content")
					}
					return out, nil
				}
			}
		}
		d.Next++
		n := &Note{ID: fmt.Sprintf("NEW-%d", d.Next), Location: "notes", Content: c}
		if t != "" {
			n.Content = "# " + t + "\n\n" + c
		}
		d.Notes = append(d.Notes, n)
		out := meta(n)
		out["content"] = n.Content
		return out, nil
	})
	change := func(name string, args []string, run func(*Note, map[string]any) error) {
		add(name, writeTool, append(args, byID...), func(d *db, a map[string]any) (any, error) {
			n, err := s.find(d, a)
			if err != nil {
				return nil, err
			}
			if n.Locked {
				return nil, locked(n)
			}
			before := *n
			if err := run(n, a); err != nil {
				*n = before
				return nil, err
			}
			if !s.visible(n) {
				*n = before
				return nil, refusal{"scope_tag_excluded", "Cannot use that tag"}
			}
			if name != "delete_attachment" {
				for _, f := range attachments(before.Content) {
					if !slices.Contains(attachments(n.Content), f) {
						*n = before
						return nil, refusal{"attachment_removal", "Would remove " + f}
					}
				}
			}
			return map[string]any{"location": n.Location, "pins": n.Pins}, nil
		})
	}
	change("append_to_note", []string{"content", "address", "position"}, func(n *Note, a map[string]any) error {
		n.Content += a["content"].(string) + "\n"
		return nil
	})
	change("overwrite_note", []string{"content", "address", "baseHash", "expectedRemovedAttachments"}, func(n *Note, a map[string]any) error {
		base, _ := a["baseHash"].(string)
		if base == "" {
			return refusal{"usage", "baseHash is required"}
		}
		if base != hash(n.Content) {
			return refusal{"hash_mismatch", "Note has changed since last read."}
		}
		n.Content = a["content"].(string)
		return nil
	})
	change("edit_note", []string{"edits", "address", "expectedRemovedAttachments"}, func(n *Note, a map[string]any) error {
		for _, e := range a["edits"].([]any) {
			m := e.(map[string]any)
			find, with := m["find"].(string), m["replace"].(string)
			if !strings.Contains(n.Content, find) {
				return refusal{"no_match", "No match"}
			}
			n.Content = strings.Replace(n.Content, find, with, 1)
		}
		return nil
	})
	each := func(a map[string]any, key string, do func(string)) error {
		list, _ := a[key].([]any)
		for _, v := range list {
			do(strings.Trim(v.(string), "#"))
		}
		return nil
	}
	change("add_pins", []string{"targets"}, func(n *Note, a map[string]any) error {
		return each(a, "targets", func(p string) {
			if p != "global" {
				p = "#" + p
			}
			if !slices.Contains(n.Pins, p) {
				n.Pins = append(n.Pins, p)
			}
		})
	})
	change("remove_pins", []string{"targets"}, func(n *Note, a map[string]any) error {
		return each(a, "targets", func(p string) {
			n.Pins = slices.DeleteFunc(n.Pins, func(x string) bool { return strings.Trim(x, "#") == p })
		})
	})
	change("add_tags", []string{"tags"}, func(n *Note, a map[string]any) error {
		return each(a, "tags", func(t string) { n.Content += "\n#" + t })
	})
	change("remove_tags", []string{"tags"}, func(n *Note, a map[string]any) error {
		return each(a, "tags", func(t string) { n.Content = strings.ReplaceAll(n.Content, "#"+t, "") })
	})
	for name, to := range map[string]string{"trash_note": "trash", "archive_note": "archive", "restore_note": "notes"} {
		change(name, nil, func(n *Note, _ map[string]any) error { n.Location = to; return nil })
	}
	// Tools that must never be reached, and one from a future Bear.
	for _, name := range []string{"rename_tag", "delete_tag", "delete_attachment", "add_attachment_from_url", "app_open_note", "app_get_selection", "publish_note"} {
		add(name, writeTool, nil, func(*db, map[string]any) (any, error) { return map[string]any{}, nil })
	}
	return m.Run(context.Background(), &mcp.StdioTransport{})
}

func (s *server) call(name string, readOnly bool, a map[string]any, run func(*db, map[string]any) (any, error)) *mcp.CallToolResult {
	if !readOnly {
		// Two writes at once leave a mark.
		f, err := os.OpenFile(s.file+".writing", os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			_ = os.WriteFile(s.file+".overlap", nil, 0o600)
		} else {
			f.Close()
			defer os.Remove(s.file + ".writing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var out any
	var err error
	update(s.file, func(d *db) {
		d.Calls = append(d.Calls, Call{name, a})
		if s.lock != Unlocked {
			err = refusal{appLockCode, appLockText}
			return
		}
		out, err = run(d, a)
	})
	if err != nil {
		r := err.(refusal)
		text, _ := json.Marshal(map[string]any{"error": map[string]any{"code": r.code, "message": r.message}})
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}},
			StructuredContent: map[string]any{"scope": s.scope()}}
	}
	switch name {
	case "list_notes", "search_notes", "list_tags", "list_pins":
		if scope := s.scope(); scope != nil {
			out.(map[string]any)["scope"] = scope
		}
	}
	text, _ := json.Marshal(out)
	return &mcp.CallToolResult{StructuredContent: out, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}
}

// scope is the filter as answers show it, or nil when there is none.
func (s *server) scope() any {
	scope := map[string]any{}
	if len(s.exclude) > 0 {
		scope["excludeTags"] = s.exclude
	}
	if len(s.only) > 0 {
		scope["onlyTags"] = s.only
	}
	if len(scope) == 0 {
		return nil
	}
	return scope
}

func (s *server) find(d *db, a map[string]any) (*Note, error) {
	id, _ := a["id"].(string)
	t, _ := a["title"].(string)
	if (id == "") == (t == "") {
		return nil, refusal{"usage", "Provide note ID or title, not both"}
	}
	var found []*Note
	for _, n := range d.Notes {
		if id != "" && n.ID == id || t != "" && strings.EqualFold(title(n), t) && n.Location == "notes" {
			found = append(found, n)
		}
	}
	switch {
	case len(found) == 0:
		return nil, refusal{"note_not_found", "Note not found: " + id + t}
	case len(found) > 1:
		return nil, refusal{"title_ambiguous", fmt.Sprintf("Title matches %d notes (excluding trash/archive). Use the note ID to disambiguate.", len(found))}
	case !s.visible(found[0]):
		return nil, refusal{"out_of_scope", "Note " + found[0].ID + " is not visible in the active tag scope"}
	}
	return found[0], nil
}

func (s *server) visible(n *Note) bool {
	has := func(tags []string) bool {
		return slices.ContainsFunc(tags, func(want string) bool {
			return slices.ContainsFunc(tagsOf(n.Content), func(t string) bool { return t == want || strings.HasPrefix(t, want+"/") })
		})
	}
	return !has(s.exclude) && (len(s.only) == 0 || has(s.only))
}

var (
	tagPattern  = regexp.MustCompile(`#([a-z][a-z/-]*)`)
	filePattern = regexp.MustCompile(`\]\(([^)]+)\)`)
)

// tagsOf returns the tags of a text. Like in Bear, a/b is also a.
func tagsOf(content string) []string {
	tags := []string{}
	for _, m := range tagPattern.FindAllStringSubmatch(content, -1) {
		for i, c := range m[1] + "/" {
			if c == '/' && !slices.Contains(tags, m[1][:i]) {
				tags = append(tags, m[1][:i])
			}
		}
	}
	return tags
}

func attachments(content string) []string {
	files := []string{}
	for _, m := range filePattern.FindAllStringSubmatch(content, -1) {
		files = append(files, m[1])
	}
	return files
}

func title(n *Note) string {
	first, _, _ := strings.Cut(n.Content, "\n")
	return strings.TrimPrefix(first, "# ")
}

func hash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])[:7]
}

func meta(n *Note) map[string]any {
	pins := n.Pins
	if pins == nil {
		pins = []string{}
	}
	m := map[string]any{"id": n.ID, "title": title(n), "location": n.Location, "locked": n.Locked, "pins": pins,
		"tags": tagsOf(n.Content), "attachments": attachments(n.Content), "length": len(n.Content),
		"created": "2027-01-01T10:00:00Z", "modified": "2027-01-01T10:00:00Z", "todos": 0, "done": 0}
	if n.Created != "" {
		m["created"] = n.Created
	}
	if n.Vague {
		delete(m, "locked")
	}
	return m
}
