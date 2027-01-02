package bridge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	files "github.com/TobiasPrt/bear-bridge"
	"github.com/TobiasPrt/bear-bridge/internal/access"
	"github.com/TobiasPrt/bear-bridge/internal/access/accesstest"
	"github.com/TobiasPrt/bear-bridge/internal/bear/beartest"
	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/history"
)

func TestMain(m *testing.M) {
	beartest.Main()
	os.Exit(m.Run())
}

const (
	guideID  = "GUIDE-1"
	builtIn  = "built-in guide"
	agentTag = "test-agent/1.0"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type fixture struct {
	t      *testing.T
	access *accesstest.Fake
	bear   *beartest.Fake
	dir    config.Dir
	config config.Config
	server *httptest.Server
	log    *syncBuffer
	bridge *bridge.Bridge
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, access: accesstest.New(t), bear: beartest.New(t), dir: config.Dir(t.TempDir()), log: &syncBuffer{}}
	f.bear.Put(beartest.Note{ID: guideID, Content: "# Agent guide\n\nSearch first."})
	f.config = f.access.Config()
	f.config.BearCLI = f.bear.Path
	f.config.GuideNoteID = guideID
	f.save()
	b := bridge.New(history.Store{Dir: f.dir.History()}, builtIn, slog.New(slog.NewTextHandler(f.log, nil)))
	f.bridge = b
	f.server = httptest.NewServer(b.Handler(f.dir, access.NewVerifier(f.access.Client()), "1.2.3"))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fixture) save() {
	f.t.Helper()
	if err := f.dir.Save(f.config); err != nil {
		f.t.Fatal(err)
	}
}

type withAssertion struct{ token string }

func (a withAssertion) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "bear.example.com" // what the tunnel forwards
	r.Header.Set(access.Header, a.token)
	r.Header.Set("User-Agent", agentTag+" (someone@example.com)")
	return http.DefaultTransport.RoundTrip(r)
}

// connect returns a session of the official client, through HTTP.
func (f *fixture) connect(edit func(jwt.MapClaims)) *mcp.ClientSession {
	f.t.Helper()
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(f.t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             f.server.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: withAssertion{f.access.Token(f.t, edit)}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { s.Close() })
	return s
}

type answer struct {
	isError bool
	text    string
	data    map[string]any
}

func call(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) answer {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	a := answer{isError: res.IsError}
	for _, c := range res.Content {
		a.text += c.(*mcp.TextContent).Text
	}
	a.data, _ = res.StructuredContent.(map[string]any)
	return a
}

func must(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) answer {
	t.Helper()
	a := call(t, s, tool, args)
	if a.isError {
		t.Fatalf("%s was refused: %s", tool, a.text)
	}
	return a
}

func refused(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any, want string) {
	t.Helper()
	a := call(t, s, tool, args)
	if !a.isError || !strings.Contains(a.text, want) {
		t.Errorf("%s %v: error=%v %q, want a refusal with %q", tool, args, a.isError, a.text, want)
	}
}

// versions returns the history of a note, newest first.
func versions(t *testing.T, s *mcp.ClientSession, id string) []map[string]any {
	t.Helper()
	var out []map[string]any
	list, _ := must(t, s, "note_history", map[string]any{"id": id}).data["versions"].([]any)
	for _, v := range list {
		out = append(out, v.(map[string]any))
	}
	return out
}

func changes(calls []beartest.Call) []string {
	var out []string
	for _, c := range calls {
		if c.Tool != "get_note" && c.Tool != "read_note_content" {
			out = append(out, c.Tool)
		}
	}
	return out
}

func TestHTTPRefusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	do := func(method, path, token string, more http.Header) (int, string) {
		req, _ := http.NewRequest(method, f.server.URL+path, strings.NewReader(initialize))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range more {
			req.Header[k] = v
		}
		if token != "" {
			req.Header.Set(access.Header, token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if got := res.Header.Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Errorf("%s %s: X-Robots-Tag %q", method, path, got)
		}
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	valid := f.access.Token(t, nil)
	identity := http.Header{
		"Cf-Access-Authenticated-User-Email": {accesstest.Email}, "Cf-Access-Client-Id": {accesstest.ClientID},
		"Authorization": {"Bearer " + valid}, "Cookie": {"CF_Authorization=" + valid},
	}
	forged := accesstest.Sign(t, jwt.SigningMethodRS256, accesstest.NewKey(t), "key-1", f.access.Claims(nil))
	stranger := f.access.Token(t, func(c jwt.MapClaims) { c["email"] = "someone@example.com" })
	for _, tt := range []struct {
		name, method, path, token string
		more                      http.Header
		status                    int
	}{
		{"no login", "POST", "/mcp", "", nil, 401},
		{"identity in other headers only", "POST", "/mcp", "", identity, 401},
		{"forged", "POST", "/mcp", forged, nil, 401},
		{"wrong account", "POST", "/mcp", stranger, nil, 403},
		{"other path without login", "GET", "/.well-known/oauth-protected-resource", "", nil, 401},
		{"other path", "GET", "/secret-in-path", valid, nil, 404},
		{"GET", "GET", "/mcp", valid, nil, 405},
		{"valid", "POST", "/mcp", valid, nil, 200},
	} {
		if status, body := do(tt.method, tt.path, tt.token, tt.more); status != tt.status {
			t.Errorf("%s: status %d, want %d: %s", tt.name, status, tt.status, body)
		}
	}
	if calls := f.bear.Calls(); len(calls) != 2 { // the guide in two steps, for the valid one
		t.Errorf("Bear was asked: %v", calls)
	}
	if strings.Contains(f.log.String(), "secret") || strings.Contains(f.log.String(), "@") {
		t.Errorf("log: %s", f.log)
	}

	// The config is read on every request, and a broken one lets nobody in.
	f.config.AllowedEmails = nil
	f.save()
	if status, _ := do("POST", "/mcp", valid, nil); status != 403 {
		t.Errorf("address taken off the list: %d", status)
	}
	if err := os.WriteFile(f.dir.Config(), []byte(`{"exclude_tag":["private"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, _ := do("POST", "/mcp", valid, nil); status != 500 {
		t.Errorf("unknown key in the config: %d", status)
	}
}

func TestToolList(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.connect(nil)
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		data, _ := json.Marshal(tool)
		for _, hidden := range []string{"expectedRemovedAttachments", "delete_attachment", "futureArg"} {
			if bytes.Contains(data, []byte(hidden)) {
				t.Errorf("%s mentions %s: %s", tool.Name, hidden, data)
			}
		}
	}
	slices.Sort(names)
	want := []string{"add_pins", "add_tags", "append_to_note", "archive_note", "create_note", "edit_note", "get_note",
		"list_attachments", "list_notes", "list_pins", "list_tags", "note_history", "overwrite_note", "read_note_content",
		"read_note_outline", "remove_pins", "remove_tags", "restore_note", "restore_version", "search_in_note", "search_notes", "trash_note"}
	if !slices.Equal(names, want) {
		t.Errorf("tools:\n got %v\nwant %v", names, want)
	}

	f.bear.Calls()
	for _, name := range []string{"rename_tag", "delete_tag", "delete_attachment", "add_attachment_from_url", "app_open_note", "app_get_selection", "publish_note"} {
		if _, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}}); err == nil {
			t.Errorf("%s is not blocked", name)
		}
	}
	if calls := f.bear.Calls(); len(calls) != 0 {
		t.Errorf("blocked tools reached Bear: %v", calls)
	}
	if !strings.Contains(f.log.String(), "tool=rename_tag") || strings.Contains(f.log.String(), "publish_note") {
		t.Errorf("log of blocked tools: %s", f.log)
	}
}

func TestArgumentsAreAnAllowlist(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# A\n\n[x](file.pdf)"})
	s := f.connect(nil)
	for _, declared := range []any{[]string{"file.pdf"}, []string{}, nil} {
		refused(t, s, "overwrite_note", map[string]any{"id": "N1", "content": "# A", "baseHash": "x", "expectedRemovedAttachments": declared}, "attachments is not allowed")
		refused(t, s, "edit_note", map[string]any{"id": "N1", "edits": []any{}, "expectedRemovedAttachments": declared}, "attachments is not allowed")
	}
	refused(t, s, "read_note_content", map[string]any{"id": "N1", "futureArg": true}, "Unknown argument")
	refused(t, s, "trash_note", map[string]any{"id": "N1", "force": true}, "Unknown argument")
	if calls := f.bear.Calls(); len(changes(calls)) != 0 {
		t.Errorf("Bear was asked: %v", calls)
	}
	// Undeclared, Bear itself refuses it, and the answer reaches the agent.
	refused(t, s, "edit_note", map[string]any{"id": "N1", "edits": []any{map[string]any{"find": "[x](file.pdf)", "replace": ""}}}, "attachment_removal")
}

func TestGuide(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.connect(nil)
	if got := s.InitializeResult().Instructions; got != "# Agent guide\n\nSearch first." {
		t.Errorf("instructions %q", got)
	}
	f.bear.Calls()
	for tool, more := range map[string]map[string]any{
		"append_to_note": {"content": "x"}, "overwrite_note": {"content": "x", "baseHash": "x"}, "edit_note": {"edits": []any{}},
		"add_tags": {"tags": []string{"x"}}, "remove_tags": {"tags": []string{"x"}}, "add_pins": {"targets": []string{"global"}},
		"remove_pins": {"targets": []string{"global"}}, "trash_note": {}, "archive_note": {}, "restore_note": {},
	} {
		for _, name := range []map[string]any{{"id": guideID}, {"title": "AGENT guide"}} {
			for k, v := range more {
				name[k] = v
			}
			refused(t, s, tool, name, "Agent guide")
		}
	}
	refused(t, s, "restore_version", map[string]any{"id": guideID, "version": "abcdef123456"}, "Agent guide")
	if got := changes(f.bear.Calls()); len(got) != 0 {
		t.Errorf("changes of the guide reached Bear: %v", got)
	}
	must(t, s, "read_note_content", map[string]any{"id": guideID})
}

func TestGuideFallsBack(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: guideID, Content: "# Agent guide", Location: "trash"})
	if got := f.connect(nil).InitializeResult().Instructions; got != builtIn {
		t.Errorf("guide in the trash: %q", got)
	}
	f = newFixture(t)
	f.bear.Put(beartest.Note{ID: guideID, Content: "# Agent guide\n\nsecret #private"})
	if got := f.connect(nil).InitializeResult().Instructions; got != builtIn {
		t.Errorf("hidden guide: %q", got)
	}
}

func TestGuideOutsideOnlyTags(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.config.OnlyTags = []string{"agents"}
	f.save()
	guide := f.bear.Get(guideID)
	s := f.connect(nil)
	if got := s.InitializeResult().Instructions; got != guide.Content {
		t.Errorf("instructions %q", got)
	}

	// For every tool the guide stays outside the scope.
	f.bear.Calls()
	for tool, args := range map[string]map[string]any{
		"get_note": {"includeContent": true}, "read_note_content": {}, "note_history": {},
		"append_to_note": {"content": "x"}, "overwrite_note": {"content": "x", "baseHash": "x"}, "edit_note": {"edits": []any{}},
		"add_tags": {"tags": []string{"agents"}}, "remove_tags": {"tags": []string{"x"}}, "add_pins": {"targets": []string{"global"}},
		"remove_pins": {"targets": []string{"global"}}, "trash_note": {}, "archive_note": {}, "restore_note": {},
		"restore_version": {"version": "abcdef123456"},
	} {
		args["id"] = guideID
		refused(t, s, tool, args, "out_of_scope")
	}
	if got := changes(f.bear.Calls()); len(got) != 0 {
		t.Errorf("changes of the guide reached Bear: %v", got)
	}
	if got := f.bear.Get(guideID); got.Content != guide.Content || got.Location != guide.Location {
		t.Errorf("the guide changed: %+v", got)
	}

	// exclude_tags still hides it.
	guide.Content += " #private"
	f.bear.Put(guide)
	f.bridge.ForgetGuide()
	if got := f.connect(nil).InitializeResult().Instructions; got != builtIn {
		t.Errorf("hidden guide: %q", got)
	}
}

func TestUndo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	original := beartest.Note{ID: "N1", Content: "# Plan\n\nüber 🐻\r\n\ttab  \n\n\n#work", Pins: []string{"#work", "global"}, Location: "notes"}
	f.bear.Put(original)
	s := f.connect(nil)
	same := func(when string) {
		t.Helper()
		got := f.bear.Get("N1")
		slices.Sort(got.Pins)
		if got.Content != original.Content || got.Location != "notes" || !slices.Equal(got.Pins, original.Pins) {
			t.Fatalf("%s: %+v", when, got)
		}
	}

	hash := must(t, s, "read_note_content", map[string]any{"title": "plan"}).data["hash"]
	must(t, s, "overwrite_note", map[string]any{"title": "Plan", "content": "gone", "baseHash": hash})
	first := versions(t, s, "N1")[0]
	if first["before"] != "overwrite_note" || first["caller"] != "user" || first["title"] != "Plan" {
		t.Errorf("version: %v", first)
	}
	if got := must(t, s, "note_history", map[string]any{"id": "N1", "version": first["version"]}).data["content"]; got != original.Content {
		t.Errorf("text of the version: %q", got)
	}
	if a := must(t, s, "restore_version", map[string]any{"id": "N1", "version": first["version"]}); a.data["exact"] != true {
		t.Errorf("restore: %v", a.data)
	}
	same("after overwrite and restore")

	// The restore itself can be undone.
	undo := versions(t, s, "N1")[0]
	if undo["before"] != "restore_version" {
		t.Fatalf("no version before the restore: %v", undo)
	}
	must(t, s, "restore_version", map[string]any{"id": "N1", "version": undo["version"]})
	if got := f.bear.Get("N1").Content; got != "gone" {
		t.Errorf("restore undone: %q", got)
	}
	must(t, s, "restore_version", map[string]any{"id": "N1", "version": first["version"]})

	// Pins, text and place at once.
	must(t, s, "remove_pins", map[string]any{"id": "N1", "targets": []string{"global"}})
	must(t, s, "add_pins", map[string]any{"id": "N1", "targets": []string{"other"}})
	must(t, s, "append_to_note", map[string]any{"id": "N1", "content": "more"})
	must(t, s, "trash_note", map[string]any{"id": "N1"})
	if got := versions(t, s, "N1"); got[0]["before"] != "trash_note" || got[0]["location"] != "notes" {
		t.Errorf("newest version: %v", got[0])
	}
	must(t, s, "restore_version", map[string]any{"id": "N1", "version": first["version"]})
	same("after trash and restore")
}

var moves = map[string]string{"trash": "trash_note", "archive": "archive_note"}

// restoreAcrossPlaces restores versions of a note whose text and place both
// differ, in both directions. The note is active; now returns text and place.
func restoreAcrossPlaces(t *testing.T, ok func(string, map[string]any) answer, now func() (string, string), id, place string) {
	t.Helper()
	first, _ := now()
	title, _, _ := strings.Cut(first, "\n")
	overwrite := func(text string) {
		t.Helper()
		hash := ok("read_note_content", map[string]any{"id": id}).data["hash"]
		ok("overwrite_note", map[string]any{"id": id, "content": title + "\n#bridge-test\n\n" + text, "baseHash": hash})
	}
	newest := func() any {
		t.Helper()
		return ok("note_history", map[string]any{"id": id, "limit": 1}).data["versions"].([]any)[0].(map[string]any)["version"]
	}
	restore := func(version any, wantText, wantPlace string) {
		t.Helper()
		if a := ok("restore_version", map[string]any{"id": id, "version": version}); a.data["exact"] != true {
			t.Errorf("%s: not exact: %v", place, a.data)
		}
		if text, at := now(); text != wantText || at != wantPlace {
			t.Errorf("%s: %q in %s, want %q in %s", place, text, at, wantText, wantPlace)
		}
	}

	// Out of the trash or archive, with the text from before.
	overwrite("Second text.")
	active := newest()
	ok(moves[place], map[string]any{"id": id})
	restore(active, first, "notes")

	// Back into it: a version that was saved there, onto an active note.
	ok(moves[place], map[string]any{"id": id})
	ok("restore_note", map[string]any{"id": id})
	away := newest()
	overwrite("Third text.")
	restore(away, first, place)
}

func TestRestoreAcrossPlaces(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.connect(nil)
	for place := range moves {
		f.bear.Put(beartest.Note{ID: place, Content: "# Plan\n#bridge-test\n\nFirst text."})
		restoreAcrossPlaces(t, func(tool string, args map[string]any) answer { t.Helper(); return must(t, s, tool, args) },
			func() (string, string) { n := f.bear.Get(place); return n.Content, n.Location }, place, place)

		// A refusal leaves text and place alone.
		with := beartest.Note{ID: place, Content: "# Plan\n[a](a.pdf)", Location: place}
		f.bear.Put(with)
		vs := versions(t, s, place)
		refused(t, s, "restore_version", map[string]any{"id": place, "version": vs[len(vs)-1]["version"]}, "attachment_removal")
		if got := f.bear.Get(place); got.Content != with.Content || got.Location != place {
			t.Errorf("%s: note after the refused restore: %+v", place, got)
		}
	}
}

func TestCreateNextToHiddenNote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	hidden := beartest.Note{ID: "H1", Content: "# Diary\n#private\n\nconfession", Location: "notes"}
	f.bear.Put(hidden)
	guide := f.bear.Get(guideID).Content
	s := f.connect(nil)
	a := must(t, s, "create_note", map[string]any{"title": "Diary", "content": "x", "ifNotExists": true})
	if a.data["id"] == "H1" || strings.Contains(a.text, "confession") || strings.Contains(a.text, "private") {
		t.Errorf("leak: %s", a.text)
	}
	if got := f.bear.Get("H1"); got.Content != hidden.Content || got.Location != "notes" {
		t.Errorf("the hidden note changed: %+v", got)
	}
	a = must(t, s, "create_note", map[string]any{"title": "Agent guide", "content": "x", "ifNotExists": true})
	if a.data["id"] != guideID || f.bear.Get(guideID).Content != guide {
		t.Errorf("guide: %s", a.text)
	}
}

func TestCreateWithTheTitleOfALockedNote(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		note         beartest.Note
		answer, logs string
	}{
		"locked":          {beartest.Note{Locked: true}, "A locked note already has this title; nothing was created.", `note=ABCDEF01 result="refused: locked note"`},
		"refused by Bear": {beartest.Note{Locked: true, Vague: true}, "A locked note already has this title; nothing was created.", `note=- result="refused: locked note"`},
		"not stated":      {beartest.Note{Vague: true}, "the answer is withheld", `note=ABCDEF01 result="refused: maybe a locked note"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			n := tt.note
			n.ID, n.Content = "ABCDEF01", "# Diary\n#secret-tag\n\nconfession"
			f.bear.Put(n)
			before := len(f.bear.Notes())
			s := f.connect(nil)
			res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_note",
				Arguments: map[string]any{"title": "Diary", "content": "x", "ifNotExists": true}})
			if err != nil {
				t.Fatal(err)
			}
			all, _ := json.Marshal(res) // text and structured content
			if !res.IsError || !strings.Contains(string(all), tt.answer) {
				t.Errorf("not refused: %s", all)
			}
			for _, leak := range []string{"confession", "secret-tag", "ABCDEF01"} {
				if strings.Contains(string(all), leak) {
					t.Errorf("the answer contains %s: %s", leak, all)
				}
			}
			if !strings.Contains(f.log.String(), "tool=create_note "+tt.logs) {
				t.Errorf("log: %s", f.log)
			}
			if got := f.bear.Get(n.ID); got.Content != n.Content || len(f.bear.Notes()) != before {
				t.Errorf("something changed: %+v", f.bear.Notes())
			}
			// An open note with the same call is still returned, and a new one made.
			f.bear.Put(beartest.Note{ID: "N1", Content: "# Plan"})
			for title, id := range map[string]string{"Plan": "N1", "New": "NEW-1"} {
				if a := must(t, s, "create_note", map[string]any{"title": title, "content": "x", "ifNotExists": true}); a.data["id"] != id {
					t.Errorf("%s: %s", title, a.text)
				}
			}
		})
	}
}

func TestHistoryRefusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One"})
	f.bear.Put(beartest.Note{ID: "N2", Content: "# Two"})
	s := f.connect(nil)
	must(t, s, "append_to_note", map[string]any{"id": "N1", "content": "x"})
	must(t, s, "append_to_note", map[string]any{"id": "N2", "content": "x"})
	other := versions(t, s, "N2")[0]["version"]
	for _, version := range []any{other, "HEAD", "main", "--help", "0000000", "../x", ""} {
		if version != "" {
			refused(t, s, "note_history", map[string]any{"id": "N1", "version": version}, "no such version")
			refused(t, s, "restore_version", map[string]any{"id": "N1", "version": version}, "no such version")
		} else {
			refused(t, s, "restore_version", map[string]any{"id": "N1", "version": version}, "version is missing")
		}
	}
	refused(t, s, "note_history", map[string]any{"id": "N1", "limit": 0}, "limit")
	refused(t, s, "note_history", map[string]any{"id": "N1", "title": "One"}, "either id or title")
	refused(t, s, "note_history", map[string]any{"id": "N1/../N2"}, "note_not_found")

	// A restore that would drop an attachment added later is refused whole.
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One\n[a](a.pdf)", Location: "notes"})
	v := versions(t, s, "N1")[0]["version"]
	refused(t, s, "restore_version", map[string]any{"id": "N1", "version": v}, "attachment_removal")
	if got := f.bear.Get("N1").Content; got != "# One\n[a](a.pdf)" {
		t.Errorf("note after the refused restore: %q", got)
	}
}

func TestPrivateAndLockedNotesKeepTheirHistory(t *testing.T) {
	t.Parallel()
	for name, hide := range map[string]func(*beartest.Note){
		"private":       func(n *beartest.Note) { n.Content += " #private" },
		"private/sub":   func(n *beartest.Note) { n.Content += " #private/diary" },
		"private trash": func(n *beartest.Note) { n.Content += " #private"; n.Location = "trash" },
		"locked":        func(n *beartest.Note) { n.Locked = true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.bear.Put(beartest.Note{ID: "N1", Content: "# Diary\n\nconfession"})
			s := f.connect(nil)
			must(t, s, "append_to_note", map[string]any{"id": "N1", "content": "x"})
			version := versions(t, s, "N1")[0]["version"]

			n := f.bear.Get("N1")
			hide(&n)
			f.bear.Put(n)
			f.bear.Calls()
			for _, args := range []map[string]any{{"id": "N1"}, {"id": "N1", "version": version}} {
				if a := call(t, s, "note_history", args); !a.isError || strings.Contains(a.text, "confession") {
					t.Errorf("history %v: %+v", args, a)
				}
			}
			for tool, args := range map[string]map[string]any{
				"restore_version": {"version": version}, "trash_note": {}, "append_to_note": {"content": "x"},
			} {
				args["id"] = "N1"
				if a := call(t, s, tool, args); !a.isError || strings.Contains(a.text, "confession") {
					t.Errorf("%s: %+v", tool, a)
				}
			}
			if got := changes(f.bear.Calls()); len(got) != 0 {
				t.Errorf("changes reached Bear: %v", got)
			}
		})
	}
}

func TestConflictIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One"})
	s := f.connect(nil)
	hash := must(t, s, "read_note_content", map[string]any{"id": "N1"}).data["hash"]
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One\n\nedited on the phone"})
	refused(t, s, "overwrite_note", map[string]any{"id": "N1", "content": "# Mine", "baseHash": hash}, "hash_mismatch")
	refused(t, s, "overwrite_note", map[string]any{"id": "N1", "content": "# Mine"}, "baseHash")
	if got := f.bear.Get("N1").Content; got != "# One\n\nedited on the phone" {
		t.Errorf("note: %q", got)
	}
}

func TestNoSnapshotNoChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One"})
	s := f.connect(nil)
	must(t, s, "append_to_note", map[string]any{"id": "N1", "content": "x"})
	// As if the disk were full.
	folder := filepath.Join(f.dir.History(), "versions", "N1")
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(folder, 0o700) })
	f.bear.Calls()
	before := f.bear.Get("N1")
	for tool, args := range map[string]map[string]any{"append_to_note": {"content": "y"}, "trash_note": {}, "add_tags": {"tags": []string{"y"}}} {
		args["id"] = "N1"
		refused(t, s, tool, args, "nothing was changed")
	}
	if after := f.bear.Get("N1"); after.Content != before.Content || after.Location != before.Location || len(changes(f.bear.Calls())) != 0 {
		t.Errorf("changed without a snapshot: %+v", after)
	}
	if err := os.Chmod(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	must(t, s, "append_to_note", map[string]any{"id": "N1", "content": "y"})
}

func TestWritesRunOneAtATime(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One"})
	user, bot := f.connect(nil), f.connect(accesstest.Service)
	const each = 8
	var wg sync.WaitGroup
	for i := range each {
		for who, s := range map[string]*mcp.ClientSession{"user": user, "bot": bot} {
			wg.Go(func() {
				a := call(t, s, "append_to_note", map[string]any{"id": "N1", "content": fmt.Sprintf("%s-%d.", who, i)})
				if a.isError {
					t.Error(a.text)
				}
				call(t, s, "create_note", map[string]any{"title": fmt.Sprintf("%s %d", who, i)})
			})
		}
	}
	wg.Wait()
	if f.bear.Overlapped() {
		t.Error("two writes ran at the same time")
	}
	content := f.bear.Get("N1").Content
	for i := range each {
		if !strings.Contains(content, fmt.Sprintf("user-%d.", i)) || !strings.Contains(content, fmt.Sprintf("bot-%d.", i)) {
			t.Errorf("append %d is missing", i)
		}
	}
	// Every state in between is in the history, each one line longer.
	got := versions(t, user, "N1")
	if len(got) != 2*each {
		t.Fatalf("%d versions, want %d", len(got), 2*each)
	}
	for i := 1; i < len(got); i++ {
		if got[i]["length"].(json.Number).String() == got[i-1]["length"].(json.Number).String() {
			t.Errorf("versions %d and %d are the same state", i-1, i)
		}
	}
}

func TestLogNamesCallerToolAndNoteOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# Wedding\n\nsecret text"})
	s := f.connect(accesstest.Service)
	must(t, s, "append_to_note", map[string]any{"title": "Wedding", "content": "secret addition"})
	call(t, s, "trash_note", map[string]any{"id": "secret-id"})
	call(t, s, "trash_note", map[string]any{"id": "N1", "secret-arg": 1})
	call(t, s, "read_note_content", map[string]any{"id": "ABCDEF01-2345-4000-8000-000000000000"})
	must(t, s, "search_notes", map[string]any{"query": "secret query"})
	must(t, s, "create_note", map[string]any{"title": "secret title"})
	log := f.log.String()
	for _, want := range []string{
		`caller=service-token:test-bot user_agent="test-agent/1.0 [address]" tool=append_to_note note=N1 result=ok`,
		`tool=trash_note note=- result="bear: note_not_found"`, `tool=trash_note note=- result="refused: unknown argument"`,
		`tool=create_note note=NEW-1 result=ok`, `tool=read_note_content note=ABCDEF01-2345-4000-8000-000000000000 result="bear: note_not_found"`, "rpc=tools/call", "time=",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log misses %q", want)
		}
	}
	for _, leak := range []string{"secret", "Wedding", "@", "eyJ", accesstest.ClientID} {
		if strings.Contains(log, leak) {
			t.Errorf("log contains %q", leak)
		}
	}
	if t.Failed() {
		t.Log(log)
	}
	// The bot is named in the history too.
	if v := versions(t, s, "N1")[0]; v["caller"] != "service-token:test-bot" {
		t.Errorf("version: %v", v)
	}
}

func TestBearUnavailable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# One"})
	s := f.connect(nil)
	must(t, s, "get_note", map[string]any{"id": "N1"})
	if err := os.Remove(f.bear.Path); err != nil {
		t.Fatal(err)
	}
	refused(t, s, "get_note", map[string]any{"id": "N1"}, "not available")
	refused(t, s, "trash_note", map[string]any{"id": "N1"}, "not available")
}

// While Bear's app lock is on, every tool answers as if Bear was not there. It
// must not sound like a note that does not exist or is locked.
func TestAppLockIsLikeNoBear(t *testing.T) {
	t.Parallel()
	about := func(more map[string]any) []map[string]any {
		var all []map[string]any
		for _, who := range []map[string]any{{"id": "N1"}, {"title": "One"}, {"id": lockedID}, {"id": noID}} {
			maps.Copy(who, more)
			all = append(all, who)
		}
		return all
	}
	tools := map[string][]map[string]any{
		"get_note": append(about(nil), about(map[string]any{"includeContent": true})...), "read_note_content": about(nil),
		"read_note_outline": about(nil), "search_in_note": about(map[string]any{"string": "x"}), "list_attachments": about(nil),
		"list_tags": append(about(nil), map[string]any{}), "list_pins": append(about(nil), map[string]any{}),
		"list_notes":   {{}, {"includeContent": true}, {"limit": 0}},
		"search_notes": {{"query": "One"}, {"query": "One", "includeContent": true}},
		"note_history": about(nil), "restore_version": {{"id": "N1", "version": "abcdef123456"}},
		"create_note":    {{"title": "New"}, {"title": "New", "ifNotExists": true}, {"title": "One", "ifNotExists": true}, {"title": "Vault", "ifNotExists": true}},
		"append_to_note": about(map[string]any{"content": "x"}), "overwrite_note": about(map[string]any{"content": "x", "baseHash": "x"}),
		"edit_note": about(map[string]any{"edits": []any{}}), "add_tags": about(map[string]any{"tags": []string{"x"}}),
		"remove_tags": about(map[string]any{"tags": []string{"x"}}), "add_pins": about(map[string]any{"targets": []string{"global"}}),
		"remove_pins": about(map[string]any{"targets": []string{"global"}}), "trash_note": about(nil), "archive_note": about(nil), "restore_note": about(nil),
	}
	gone := newFixture(t)
	s := gone.connect(nil)
	if err := os.Remove(gone.bear.Path); err != nil {
		t.Fatal(err)
	}
	want, _ := whole(t, s, "get_note", map[string]any{"id": "N1"})
	if !strings.Contains(want, "Bear is not available on the Mac right now") {
		t.Fatalf("without Bear: %s", want)
	}

	for _, how := range []beartest.AppLock{beartest.LockedAtStart, beartest.LockedAnswers} {
		t.Run(string(how), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.bear.Put(beartest.Note{ID: "N1", Content: "# One"}, lockedNote())
			s := f.connect(nil)
			list, err := s.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			before := f.bear.Notes()
			f.bear.LockApp(how)
			for _, tool := range list.Tools {
				if len(tools[tool.Name]) == 0 {
					t.Errorf("%s is not tested", tool.Name)
				}
				for _, args := range tools[tool.Name] {
					logged := len(f.log.String())
					if got, _ := whole(t, s, tool.Name, args); got != want {
						t.Errorf("%s %v: %s", tool.Name, args, got)
					}
					if log := f.log.String()[logged:]; !strings.Contains(log, `result="failed: Bear unavailable"`) {
						t.Errorf("%s %v: log: %s", tool.Name, args, log)
					}
				}
			}
			if !reflect.DeepEqual(f.bear.Notes(), before) {
				t.Error("the notes changed")
			}
			// The guide that was read before is better than none.
			f.bridge.ForgetGuide()
			if got := f.connect(nil).InitializeResult().Instructions; !strings.Contains(got, "Search first.") {
				t.Errorf("guide: %q", got)
			}

			f.bear.LockApp(beartest.Unlocked)
			must(t, s, "get_note", map[string]any{"id": "N1"})
			refused(t, s, "get_note", map[string]any{"id": lockedID}, "note_not_found")
			refused(t, s, "create_note", map[string]any{"title": "Vault", "ifNotExists": true}, "locked note already has this title")
		})
	}
}

// serve runs the bridge as the background job does. stop ends it and says how
// long that took.
func (f *fixture) serve() (url string, stop func() time.Duration) {
	f.t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.t.Fatal(err)
	}
	f.config.Listen = l.Addr().String()
	l.Close()
	f.save()
	ctx, cancel := context.WithCancel(f.t.Context())
	done := make(chan error, 1)
	go func() { done <- f.bridge.ServeWith(ctx, f.dir, access.NewVerifier(f.access.Client()), "1") }()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(f.log.String(), "listening"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatal("does not listen")
		}
	}
	return "http://" + f.config.Listen, func() time.Duration {
		start := time.Now()
		cancel()
		if err := <-done; err != nil {
			f.t.Error(err)
		}
		return time.Since(start)
	}
}

// post sends one call as an agent does.
func (f *fixture) post(ctx context.Context, url, method, params string, headers ...string) (*http.Response, error) {
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/mcp", strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	return withAssertion{f.access.Token(f.t, nil)}.RoundTrip(r)
}

// An agent may keep a request open for minutes to hear about changes.
func TestStopDoesNotWaitForOpenRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	url, stop := f.serve()
	res, err := f.post(t.Context(), url, "subscriptions/listen", `{"notifications":{"toolsListChanged":true},"_meta":{
		"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{},
		"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"}}}`,
		"MCP-Protocol-Version", "2026-07-28", "Mcp-Method", "subscriptions/listen")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if got := res.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("no open stream: %d %s", res.StatusCode, got)
	}
	if took := stop(); took > 8*time.Second {
		t.Errorf("the stop took %s", took)
	}
}

// A change goes on after its agent has hung up. A stop must wait for it then
// too, or the note is left half done.
func TestStopLetsAChangeFinish(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.bear.Put(beartest.Note{ID: "N1", Content: "# Title\n\nold"})
	slow, begun := filepath.Join(t.TempDir(), "slow"), filepath.Join(t.TempDir(), "begun")
	script := fmt.Sprintf("#!/bin/sh\nif [ -e '%s' ]; then touch '%s'; sleep 4; fi\nexec '%s' \"$@\"\n", slow, begun, f.bear.Path)
	f.config.BearCLI = filepath.Join(t.TempDir(), "bearcli")
	if err := os.WriteFile(f.config.BearCLI, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	url, stop := f.serve()
	res, err := f.post(t.Context(), url, "tools/list", "{}") // the tools are known from here on
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatal(res, err)
	}
	res.Body.Close()

	if err := os.WriteFile(slow, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, hangUp := context.WithCancel(t.Context())
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		if res, err := f.post(ctx, url, "tools/call", `{"name":"append_to_note","arguments":{"id":"N1","content":"new"}}`); err == nil {
			res.Body.Close()
		}
	}()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(begun); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the change does not begin")
		}
	}
	hangUp()
	<-gone
	stop()
	if got := f.bear.Get("N1").Content; !strings.Contains(got, "new") {
		t.Errorf("the bridge stopped in the middle of a change: %q", got)
	}
}

// launchd kills a job after its ExitTimeOut.
func TestStopEndsBeforeLaunchdKills(t *testing.T) {
	data, err := files.Deploy.ReadFile("deploy/server.plist")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<key>ExitTimeOut</key>\s*<integer>(\d+)</integer>`).FindSubmatch(data)
	if m == nil {
		t.Fatal("deploy/server.plist has no ExitTimeOut")
	}
	if s, _ := strconv.Atoi(string(m[1])); time.Duration(s)*time.Second <= bridge.LongestStop {
		t.Errorf("ExitTimeOut is %d seconds, but a stop can take %s", s, bridge.LongestStop)
	}
}

func TestServeListensAndStops(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := bridge.New(history.Store{Dir: f.dir.History()}, builtIn, slog.New(slog.NewTextHandler(f.log, nil)))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.Serve(ctx, f.dir, http.DefaultClient, "1") }()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(f.log.String(), "listening"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("does not listen")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	f.config.Listen = "0.0.0.0:0"
	f.save()
	if err := b.Serve(t.Context(), f.dir, http.DefaultClient, "1"); err == nil {
		t.Error("listens on every address")
	}
}
