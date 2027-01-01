package bridge_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/bear/beartest"
)

const (
	lockedID = "ABCDEF01-0000-4000-8000-000000000001"
	noID     = "ABCDEF01-0000-4000-8000-00000000000F"
)

// lockedNote has something to find in every field.
func lockedNote() beartest.Note {
	return beartest.Note{ID: lockedID, Content: "# Vault\n#secret-tag\n\ncode word [k](key.pdf)", Pins: []string{"#secret-pin"}, Locked: true}
}

// whole returns everything in an answer: text, structured content and the rest.
func whole(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (string, *mcp.CallToolResult) {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	data, _ := json.Marshal(res)
	return string(data), res
}

func noLeak(t *testing.T, what, answer string) {
	t.Helper()
	for _, leak := range []string{lockedID, "Vault", "secret", "code word", "key.pdf"} {
		if strings.Contains(answer, leak) {
			t.Errorf("%s: the answer contains %s: %s", what, leak, answer)
		}
	}
}

// For an agent, a locked note is a note that does not exist: the answers are
// the same, byte by byte.
func TestLockedNoteIsLikeNoNote(t *testing.T) {
	t.Parallel()
	tools := map[string]map[string]any{
		"get_note": {}, "read_note_content": {}, "read_note_outline": {}, "search_in_note": {"string": "code"},
		"list_tags": {}, "list_pins": {}, "list_attachments": {}, "note_history": {},
		"append_to_note": {"content": "x"}, "overwrite_note": {"content": "x", "baseHash": "x"}, "edit_note": {"edits": []any{}},
		"add_tags": {"tags": []string{"x"}}, "remove_tags": {"tags": []string{"x"}}, "add_pins": {"targets": []string{"global"}},
		"remove_pins": {"targets": []string{"global"}}, "trash_note": {}, "archive_note": {}, "restore_note": {},
	}
	for name, edit := range map[string]func(*beartest.Note){
		"locked":     func(*beartest.Note) {},
		"not stated": func(n *beartest.Note) { n.Locked, n.Vague = false, true },
		"in trash":   func(n *beartest.Note) { n.Location = "trash" },
		"in archive": func(n *beartest.Note) { n.Location = "archive" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			n := lockedNote()
			edit(&n)
			f.bear.Put(n)
			s := f.connect(nil)
			f.bear.Calls()
			try := func(tool string, more, locked, missing map[string]any) {
				t.Helper()
				with := func(who map[string]any) map[string]any {
					args := maps.Clone(more)
					maps.Copy(args, who)
					return args
				}
				got, res := whole(t, s, tool, with(locked))
				want, _ := whole(t, s, tool, with(missing))
				if !res.IsError || got != want {
					t.Errorf("%s %v:\n     locked: %s\nno such one: %s", tool, locked, got, want)
				}
				noLeak(t, tool, got)
			}
			for tool, more := range tools {
				try(tool, more, map[string]any{"id": lockedID}, map[string]any{"id": noID})
				try(tool, more, map[string]any{"title": "vault"}, map[string]any{"title": "nothing"})
			}
			try("get_note", map[string]any{"includeContent": true}, map[string]any{"id": lockedID}, map[string]any{"id": noID})
			try("note_history", map[string]any{"version": "abcdef123456"}, map[string]any{"id": lockedID}, map[string]any{"id": noID})
			try("restore_version", map[string]any{"version": "abcdef123456"}, map[string]any{"id": lockedID}, map[string]any{"id": noID})
			for _, c := range f.bear.Calls() {
				if c.Tool != "get_note" {
					t.Errorf("%s reached Bear", c.Tool)
				}
			}
			if log := f.log.String(); !strings.Contains(log, `result="refused: locked note"`) || strings.Contains(log, "Vault") || strings.Contains(log, "secret") {
				t.Errorf("log: %s", log)
			}
		})
	}
}

// Read tools still work for an open note, by id and by title, also next to a
// locked note with the same title.
func TestOpenNoteNextToLockedTwin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(lockedNote())
	f.bear.Put(beartest.Note{ID: "N1", Content: "# Vault\n#work\n\nplain [a](a.pdf)", Pins: []string{"global"}})
	s := f.connect(nil)
	for tool, want := range map[string]string{
		"get_note": `"id":"N1"`, "read_note_content": "plain", "read_note_outline": `"outline":[{`, "search_in_note": `"matches":[{`,
		"list_tags": `"tags":["work"]`, "list_pins": `"pins":["global"]`, "list_attachments": "a.pdf", "note_history": `"id":"N1"`,
	} {
		for _, args := range []map[string]any{{"id": "N1"}, {"title": "VAULT"}} {
			if tool == "search_in_note" {
				args["string"] = "plain"
			}
			got, res := whole(t, s, tool, args)
			if res.IsError || !strings.Contains(got, want) {
				t.Errorf("%s %v: %s", tool, args, got)
			}
			for _, leak := range []string{lockedID, "secret", "code word", "key.pdf"} {
				if strings.Contains(got, leak) {
					t.Errorf("%s %v contains %s: %s", tool, args, leak, got)
				}
			}
		}
	}

	// Two open notes are ambiguous, and the answer does not count the third.
	f.bear.Put(beartest.Note{ID: "N2", Content: "# Vault\n\nother"})
	if got, res := whole(t, s, "get_note", map[string]any{"title": "Vault"}); !res.IsError || !strings.Contains(got, "title_ambiguous") || strings.Contains(got, "3 notes") {
		t.Errorf("two open notes: %s", got)
	}
	// Two locked ones are nothing.
	twin := lockedNote()
	twin.ID, twin.Content = "L2", "# Safe"
	f.bear.Put(twin)
	twin.ID = "L3"
	f.bear.Put(twin)
	got, _ := whole(t, s, "get_note", map[string]any{"title": "Safe"})
	if want, _ := whole(t, s, "get_note", map[string]any{"title": "nothing"}); got != want {
		t.Errorf("two locked notes: %s", got)
	}
}

func TestListsLeaveLockedNotesOut(t *testing.T) {
	t.Parallel()
	f := newFixture(t) // has the Agent guide as first note
	put := func(id, text string, edit func(*beartest.Note)) {
		n := beartest.Note{ID: id, Content: text}
		if edit != nil {
			edit(&n)
		}
		f.bear.Put(n)
	}
	secret := func(id, place string, vague bool) {
		n := lockedNote()
		n.Location, n.Locked, n.Vague = place, !vague, vague
		n.Content += " #work"
		if id != "" {
			n.ID = id
		}
		f.bear.Put(n)
	}
	secret("", "notes", false)
	put("N1", "# One #work", nil)
	secret("secret-2", "notes", true)
	put("N2", "# Two #work", nil)
	put("N3", "# Three has a code", nil)
	secret("secret-3", "trash", false)
	secret("secret-4", "archive", false)
	put("N4", "# Four", func(n *beartest.Note) { n.Location = "trash" })
	s := f.connect(nil)

	for _, tt := range []struct {
		tool  string
		args  map[string]any
		ids   string
		total int
	}{
		{"list_notes", map[string]any{}, "GUIDE-1 N1 N2 N3", 4},
		{"list_notes", map[string]any{"limit": nil, "offset": nil, "includeContent": nil}, "GUIDE-1 N1 N2 N3", 4},
		{"list_notes", map[string]any{"limit": 2}, "GUIDE-1 N1", 4},
		{"list_notes", map[string]any{"limit": 2, "offset": 2}, "N2 N3", 4},
		{"list_notes", map[string]any{"limit": 1, "offset": 1}, "N1", 4}, // the locked one is second for Bear
		{"list_notes", map[string]any{"offset": 9}, "", 4},
		{"list_notes", map[string]any{"limit": 0}, "", 4},
		{"list_notes", map[string]any{"tag": "work"}, "N1 N2", 2},
		{"list_notes", map[string]any{"tag": "secret-tag"}, "", 0},
		{"list_notes", map[string]any{"location": "trash"}, "N4", 1},
		{"list_notes", map[string]any{"location": "archive"}, "", 0},
		{"list_notes", map[string]any{"location": "all", "sort": "title:asc"}, "GUIDE-1 N1 N2 N3 N4", 5},
		{"search_notes", map[string]any{"query": "@locked"}, "", 0},
		{"search_notes", map[string]any{"query": "@locked", "location": "all"}, "", 0},
		{"search_notes", map[string]any{"query": "-@locked"}, "GUIDE-1 N1 N2 N3", 4},
		{"search_notes", map[string]any{"query": "vault"}, "", 0},
		{"search_notes", map[string]any{"query": "secret-tag", "limit": 1}, "", 0},
		{"search_notes", map[string]any{"query": "code", "limit": 1}, "N3", 1},
		{"search_notes", map[string]any{"query": "#work", "limit": 1, "offset": 1}, "N2", 2},
	} {
		for _, content := range []bool{false, true} {
			if _, set := tt.args["includeContent"]; content && set {
				continue
			}
			args := maps.Clone(tt.args)
			key := map[string]string{"list_notes": "metadata", "search_notes": "results"}[tt.tool]
			if content {
				args["includeContent"] = true
				key = map[string]string{"list_notes": "notes", "search_notes": "resultsWithContent"}[tt.tool]
			}
			what := fmt.Sprintf("%s %v", tt.tool, args)
			all, res := whole(t, s, tt.tool, args)
			noLeak(t, what, all)
			var data, fromText map[string]any
			raw, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(raw, &data); err != nil {
				t.Fatal(err)
			}
			if len(res.Content) != 1 || json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fromText) != nil || !reflect.DeepEqual(fromText, data) {
				t.Errorf("%s: text and structured content differ: %s", what, all)
			}
			list, isList := data[key].([]any)
			var ids []string
			for _, e := range list {
				m := e.(map[string]any)
				if note, ok := m["note"].(map[string]any); ok {
					m = note
				}
				if _, hasText := m["content"]; hasText != content {
					t.Errorf("%s: text in the entry: %v", what, hasText)
				}
				if meta, ok := m["metadata"].(map[string]any); ok {
					m = meta
				}
				ids = append(ids, m["id"].(string))
			}
			if !isList || strings.Join(ids, " ") != tt.ids || data["total"] != float64(tt.total) {
				t.Errorf("%s: %v, total %v, want %s, total %d", what, ids, data["total"], tt.ids, tt.total)
			}
		}
	}

	for _, args := range []map[string]any{{"limit": -1}, {"limit": "1"}, {"offset": 1.5}, {"includeContent": "true"}} {
		refused(t, s, "list_notes", args, "whole numbers")
	}
	refused(t, s, "search_notes", map[string]any{"query": ""}, "Query is required")
}

// Without a note, list_tags and list_pins name only what an open note uses.
func TestTagsAndPinsOfLockedNotesAreLeftOut(t *testing.T) {
	t.Parallel()
	notes := []beartest.Note{
		{ID: "L1", Content: "# Vault\n#secret-tag #deep/secret #work/secret #work #bin", Pins: []string{"global", "#secret-pin", "#work", "#work/secret"}, Locked: true},
		{ID: "L2", Content: "# Vault\n#secret-unknown", Pins: []string{"#secret-unknown"}, Vague: true},
		{ID: "L3", Content: "# Vault\n#secret-trash", Pins: []string{"#secret-trash"}, Locked: true, Location: "trash"},
		{ID: "L4", Content: "# Vault\n#secret-archive", Pins: []string{"#secret-archive"}, Locked: true, Location: "archive"},
		{ID: "N1", Content: "# One\n#work/plan", Pins: []string{"#work", "#work/plan"}},
		{ID: "N2", Content: "# Two\n#old", Pins: []string{"#old"}, Location: "archive"},
		{ID: "N3", Content: "# Three\n#bin", Location: "trash"},
		{ID: "P1", Content: "# Diary\n#private #diary", Pins: []string{"#diary"}},
	}
	global := beartest.Note{ID: "N4", Content: "# Four\n#work", Pins: []string{"global"}}
	for name, tt := range map[string]struct {
		exclude, only []string
		more          []beartest.Note
		tags, pins    string
	}{
		"as installed":  {exclude: []string{"private"}, tags: "bin old work work/plan", pins: "#old #work #work/plan"},
		"global pin":    {exclude: []string{"private"}, more: []beartest.Note{global}, tags: "bin old work work/plan", pins: "#old #work #work/plan global"},
		"only tags":     {exclude: []string{"private"}, only: []string{"work"}, tags: "work work/plan", pins: "#work"},
		"locked only":   {exclude: []string{"private"}, only: []string{"deep"}},
		"nothing hides": {exclude: []string{}, tags: "diary private work work/plan", pins: "#diary #old #work #work/plan"}, // #bin is there for the locked note only
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.config.ExcludeTags, f.config.OnlyTags = &tt.exclude, tt.only
			f.save()
			f.bear.Put(append(notes, tt.more...)...)
			s := f.connect(nil)
			for field, want := range map[string]string{"tags": tt.tags, "pins": tt.pins} {
				all, res := whole(t, s, "list_"+field, map[string]any{})
				noLeak(t, field, all)
				var data, fromText map[string]any
				raw, _ := json.Marshal(res.StructuredContent)
				_ = json.Unmarshal(raw, &data)
				if len(res.Content) != 1 || json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fromText) != nil || !reflect.DeepEqual(fromText, data) {
					t.Errorf("%s: text and structured content differ: %s", field, all)
				}
				list, isList := data[field].([]any)
				if got := strings.Trim(fmt.Sprint(list), "[]"); res.IsError || !isList || got != want {
					t.Errorf("%s: %q, want %q: %s", field, got, want, all)
				}
				delete(data, field)
				delete(data, "scope")
				if len(data) != 0 {
					t.Errorf("%s: more in the answer: %v", field, data)
				}
			}
		})
	}

	f := newFixture(t)
	f.bear.Put(notes...)
	f.bear.AnswerOddly()
	s := f.connect(nil)
	for _, tool := range []string{"list_tags", "list_pins"} {
		refused(t, s, tool, map[string]any{}, "unknown form")
		all, _ := whole(t, s, tool, map[string]any{})
		noLeak(t, tool, all)
	}
}

func TestLongListIsReadToTheEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.connect(nil)
	f.bear.Calls()
	must(t, s, "list_notes", map[string]any{})
	if calls := f.bear.Calls(); len(calls) != 1 {
		t.Errorf("a short list took %v", calls)
	}
	var many []beartest.Note
	for i := range 1100 {
		many = append(many, beartest.Note{ID: fmt.Sprintf("N%d", i), Content: "# Note", Locked: i%2 == 0})
	}
	f.bear.Put(many...)
	a := must(t, s, "list_notes", map[string]any{"offset": 550})
	if list := a.data["metadata"].([]any); len(list) != 1 || list[0].(map[string]any)["id"] != "N1099" || fmt.Sprint(a.data["total"]) != "551" {
		t.Errorf("end of a long list: %s", a.text)
	}
}

// The text of a guide note that was locked is not sent any more.
func TestLockedGuideIsNotSent(t *testing.T) {
	t.Parallel()
	for name, n := range map[string]beartest.Note{
		"locked":     {ID: guideID, Content: "# Agent guide\n\nsecret rule", Locked: true},
		"not stated": {ID: guideID, Content: "# Agent guide\n\nsecret rule", Vague: true},
	} {
		f := newFixture(t)
		if got := f.connect(nil).InitializeResult().Instructions; !strings.Contains(got, "Search first.") {
			t.Errorf("before: %q", got)
		}
		f.bear.Put(n)
		f.bridge.ForgetGuide()
		if got := f.connect(nil).InitializeResult().Instructions; got != builtIn {
			t.Errorf("%s: %q", name, got)
		}
	}
}
