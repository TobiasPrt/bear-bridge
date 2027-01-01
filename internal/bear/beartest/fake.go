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
	Vague    bool     `json:"vague"` // create_note answers without locked and content
}

type db struct {
	Notes []*Note `json:"notes"`
	Calls []Call  `json:"calls"`
	Next  int     `json:"next"`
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
	dir := t.TempDir()
	f := &Fake{t: t, Path: filepath.Join(dir, "bearcli"), file: filepath.Join(dir, "state.json")}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The race detector otherwise sleeps a second at the end of each process.
	script := fmt.Sprintf("#!/bin/sh\nGORACE=atexit_sleep_ms=0 %s='%s' exec '%s' \"$@\"\n", envState, f.file, self)
	if err := os.WriteFile(f.Path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return f
}

// Put adds or replaces a note, like an edit of the owner in the app.
func (f *Fake) Put(n Note) {
	f.t.Helper()
	if n.Location == "" {
		n.Location = "notes"
	}
	update(f.file, func(d *db) {
		d.Notes = slices.DeleteFunc(d.Notes, func(x *Note) bool { return x.ID == n.ID })
		d.Notes = append(d.Notes, &n)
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
}

type refusal struct{ code, message string }

func (r refusal) Error() string { return r.code }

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
				return nil, refusal{"note_locked", "Note is locked: " + title(n)}
			}
			out["content"] = n.Content
		}
		return out, nil
	})
	add("read_note_content", readTool, append([]string{"address", "offset", "limit", "futureArg"}, byID...), func(d *db, a map[string]any) (any, error) {
		n, err := s.find(d, a)
		if err != nil {
			return nil, err
		}
		if n.Locked {
			return nil, refusal{"note_locked", "Note is locked"}
		}
		return map[string]any{"content": n.Content, "hash": hash(n.Content)}, nil
	})
	add("list_notes", readTool, []string{"includeContent", "limit", "location", "offset", "sort", "tag"}, func(d *db, a map[string]any) (any, error) {
		list := []any{}
		for _, n := range d.Notes {
			if s.visible(n) && n.Location == "notes" {
				list = append(list, meta(n))
			}
		}
		return map[string]any{"metadata": list, "total": len(list)}, nil
	})
	add("search_notes", readTool, []string{"query", "includeContent", "limit", "location", "offset", "sort"}, func(d *db, a map[string]any) (any, error) {
		list := []any{}
		for _, n := range d.Notes {
			if q, _ := a["query"].(string); s.visible(n) && strings.Contains(n.Content, q) {
				list = append(list, meta(n))
			}
		}
		return map[string]any{"results": list, "total": len(list)}, nil
	})
	for _, name := range []string{"read_note_outline", "search_in_note", "list_pins", "list_tags", "list_attachments"} {
		add(name, readTool, map[string][]string{"read_note_outline": {"id", "title", "address"},
			"search_in_note": {"id", "title", "string", "address", "context", "limit"}}[name], func(*db, map[string]any) (any, error) {
			return map[string]any{}, nil
		})
	}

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
					if n.Vague {
						delete(out, "locked")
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
				return nil, refusal{"note_locked", "Note is locked"}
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
		out, err = run(d, a)
	})
	if err != nil {
		r := err.(refusal)
		text, _ := json.Marshal(map[string]any{"error": map[string]any{"code": r.code, "message": r.message}})
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}
	}
	text, _ := json.Marshal(out)
	return &mcp.CallToolResult{StructuredContent: out, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}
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
		return nil, refusal{"note_not_found", "Note not found"}
	case len(found) > 1:
		return nil, refusal{"title_ambiguous", "Title matches several notes"}
	case !s.visible(found[0]):
		return nil, refusal{"out_of_scope", "Note is not visible in the active tag scope"}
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

func tagsOf(content string) []string {
	tags := []string{}
	for _, m := range tagPattern.FindAllStringSubmatch(content, -1) {
		tags = append(tags, m[1])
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
	return map[string]any{"id": n.ID, "title": title(n), "location": n.Location, "locked": n.Locked, "pins": pins,
		"tags": tagsOf(n.Content), "attachments": attachments(n.Content), "length": len(n.Content)}
}
