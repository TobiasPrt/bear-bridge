package bridge_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/access"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/access/accesstest"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/bear"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/bridge"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/history"
)

// live is the bridge in front of the real Bear on this Mac. Bridge and tests
// see only notes tagged #bridge-test. The notes a test makes go to the trash at
// the end.
//
//	BEAR_LIVE=1 go test -count=1 -v -run TestLive ./internal/bridge
//
// BEAR_LIVE_OUT names a folder for the transcripts, BEAR_LIVE_LISTEN an address.
type live struct {
	*fixture
	owner      *bear.Session // the real bearcli, without the bridge
	guide      string
	run        string // makes titles unique
	mine       []string
	transcript strings.Builder
}

func newLive(t *testing.T) *live {
	if os.Getenv("BEAR_LIVE") == "" {
		t.Skip("set BEAR_LIVE=1 to run against the real Bear")
	}
	l := &live{run: time.Now().UTC().Format("150405")}
	if out := os.Getenv("BEAR_LIVE_OUT"); out != "" {
		t.Cleanup(func() {
			if err := os.WriteFile(filepath.Join(out, t.Name()+".txt"), []byte(l.transcript.String()), 0o600); err != nil {
				t.Error(err)
			}
		})
	}
	owner, err := (bear.Client{Path: config.DefaultBearCLI, Scope: bear.Scope{Only: []string{"bridge-test"}}}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	l.owner = owner
	t.Cleanup(func() { owner.Close() })
	t.Cleanup(func() {
		for _, id := range l.mine {
			ctx := context.WithoutCancel(t.Context())
			n, err := owner.Get(ctx, id, "")
			if err == nil && n.Location != "trash" {
				err = owner.Do(ctx, "trash_note", map[string]any{"id": id}, nil)
			}
			if err != nil {
				t.Errorf("note %s is not in the trash: %v", id, err)
			}
		}
		l.say("\n== All %d test notes are in the trash.", len(l.mine))
	})

	f := &fixture{t: t, access: accesstest.New(t), dir: config.Dir(t.TempDir()), log: &syncBuffer{}}
	l.fixture = f
	l.guide = l.make("# bridge-test guide " + l.run + "\n#bridge-test\n\nSearch first.").ID
	f.config = f.access.Config()
	f.config.GuideNoteID = l.guide
	f.config.OnlyTags = []string{"bridge-test"}
	f.config.ExcludeTags = &[]string{"private", "bridge-test/hidden"}
	f.save()
	b := bridge.New(history.Store{Dir: f.dir.History()}, builtIn, slog.New(slog.NewTextHandler(f.log, nil)))
	f.server = httptest.NewUnstartedServer(b.Handler(f.dir, access.NewVerifier(f.access.Client()), "live"))
	if addr := os.Getenv("BEAR_LIVE_LISTEN"); addr != "" {
		f.server.Listener.Close()
		if f.server.Listener, err = net.Listen("tcp", addr); err != nil {
			t.Fatal(err)
		}
	}
	f.server.Start()
	t.Cleanup(f.server.Close)
	return l
}

func (l *live) say(format string, args ...any) { fmt.Fprintf(&l.transcript, format+"\n", args...) }

// make creates a note as the owner.
func (l *live) make(content string) bear.Note {
	l.t.Helper()
	var made struct{ ID string }
	if err := l.owner.Do(l.t.Context(), "create_note", map[string]any{"content": content}, &made); err != nil {
		l.t.Fatal(err)
	}
	l.mine = append(l.mine, made.ID)
	return l.get(made.ID)
}

// get reads a note as the owner.
func (l *live) get(id string) bear.Note {
	l.t.Helper()
	n, err := l.owner.Get(l.t.Context(), id, "")
	if err != nil {
		l.t.Fatal(err)
	}
	return n
}

func (l *live) do(s *mcp.ClientSession, tool string, args map[string]any) answer {
	l.t.Helper()
	a := call(l.t, s, tool, args)
	in, _ := json.Marshal(args)
	status := "ok"
	if a.isError {
		status = "REFUSED"
	}
	l.say("\n> %s %s\n< %s %s", tool, in, status, a.text)
	return a
}

func (l *live) ok(s *mcp.ClientSession, tool string, args map[string]any) answer {
	l.t.Helper()
	a := l.do(s, tool, args)
	if a.isError {
		l.t.Fatalf("%s was refused: %s", tool, a.text)
	}
	return a
}

func (l *live) no(s *mcp.ClientSession, tool string, args map[string]any, want string) {
	l.t.Helper()
	if a := l.do(s, tool, args); !a.isError || !strings.Contains(a.text, want) {
		l.t.Errorf("%s: error=%v %q, want a refusal with %q", tool, a.isError, a.text, want)
	}
}

func (l *live) hash(s *mcp.ClientSession, id string) any {
	l.t.Helper()
	return l.ok(s, "read_note_content", map[string]any{"id": id}).data["hash"]
}

// TestLive is the everyday use: create, read, change, conflict, undo, refusals.
func TestLive(t *testing.T) {
	l := newLive(t)
	f, owner, run, say, ok, no := l.fixture, l.owner, l.run, l.say, l.ok, l.no

	res, err := http.Post(f.server.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Errorf("without a login: %d", res.StatusCode)
	}
	say("== Without a login: HTTP %d, X-Robots-Tag: %s", res.StatusCode, res.Header.Get("X-Robots-Tag"))

	s := f.connect(nil)
	say("== Signed in as a user. Instructions sent to the agent:\n%s\n", s.InitializeResult().Instructions)
	if !strings.Contains(s.InitializeResult().Instructions, "bridge-test guide "+run) {
		t.Error("the guide was not sent")
	}
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("BEAR_LIVE_OUT"); out != "" {
		var text strings.Builder
		for _, tool := range list.Tools {
			fmt.Fprintf(&text, "%s\n    %s\n", tool.Name, strings.ReplaceAll(tool.Description, "\n", "\n    "))
			schema, _ := json.Marshal(tool.InputSchema)
			fmt.Fprintf(&text, "    input: %s\n\n", schema)
		}
		if err := os.WriteFile(filepath.Join(out, "tools.txt"), []byte(text.String()), 0o600); err != nil {
			t.Error(err)
		}
	}
	say("== %d tools served", len(list.Tools))

	// Create, read, append, overwrite.
	title := "bridge-test live " + run
	first := "# " + title + "\n#bridge-test\n\nFirst line with ümlauts and `code`.\n\n- [ ] a task\n"
	id, _ := ok(s, "create_note", map[string]any{"content": first}).data["id"].(string)
	if id == "" {
		t.Fatal("no id")
	}
	l.mine = append(l.mine, id)
	original, err := owner.Get(t.Context(), id, "")
	if err != nil {
		t.Fatal(err)
	}
	old := l.hash(s, id)
	ok(s, "append_to_note", map[string]any{"id": id, "content": "Appended line."})
	no(s, "overwrite_note", map[string]any{"id": id, "content": "# " + title + "\n#bridge-test\n\nLost update.", "baseHash": old}, "hash_mismatch")
	ok(s, "overwrite_note", map[string]any{"title": title, "content": "# " + title + " changed\n#bridge-test\n\nEverything replaced.", "baseHash": l.hash(s, id)})

	// Undo the overwrite and the append in one step, exactly.
	oldest := func() string {
		vs, _ := ok(s, "note_history", map[string]any{"id": id}).data["versions"].([]any)
		v, _ := vs[len(vs)-1].(map[string]any)["version"].(string)
		return v
	}
	v := oldest()
	if a := ok(s, "restore_version", map[string]any{"id": id, "version": v}); a.data["exact"] != true {
		t.Errorf("not exact: %v", a.data)
	}
	if now, err := owner.Get(t.Context(), id, ""); err != nil || now.Content != original.Content || now.Title != original.Title {
		t.Errorf("after the restore: %q %v, want %q", now.Content, err, original.Content)
	}

	// Trash and restore, as an unattended bot.
	bot := f.connect(accesstest.Service)
	say("\n== From here on as the bot \"test-bot\"")
	ok(bot, "trash_note", map[string]any{"id": id})
	if now, err := owner.Get(t.Context(), id, ""); err != nil || now.Location != "trash" {
		t.Errorf("not in the trash: %v %v", now.Location, err)
	}
	vs, _ := ok(bot, "note_history", map[string]any{"id": id}).data["versions"].([]any)
	newest, _ := vs[0].(map[string]any)["version"].(string)
	if a := ok(bot, "restore_version", map[string]any{"id": id, "version": newest}); a.data["exact"] != true {
		t.Errorf("not exact: %v", a.data)
	}
	if now, err := owner.Get(t.Context(), id, ""); err != nil || now.Location != "notes" || now.Content != original.Content {
		t.Errorf("after the restore from the trash: %v %v", now.Location, err)
	}

	// What must not work.
	say("\n== What must not work")
	no(s, "overwrite_note", map[string]any{"id": id, "content": "x", "expectedRemovedAttachments": []string{"a.png"}}, "attachment")
	for _, tool := range []string{"trash_note", "archive_note"} {
		no(s, tool, map[string]any{"id": l.guide}, "Agent guide")
	}
	no(s, "append_to_note", map[string]any{"title": "bridge-test guide " + run, "content": "x"}, "Agent guide")
	no(s, "add_tags", map[string]any{"id": id, "tags": []string{"bridge-test/hidden"}}, "scope_tag_excluded")
	if err := owner.Do(t.Context(), "add_tags", map[string]any{"id": id, "tags": []string{"bridge-test/hidden"}}, nil); err != nil {
		t.Fatal(err)
	}
	say("\n== The owner hides the note with a tag")
	no(s, "read_note_content", map[string]any{"id": id}, "out_of_scope")
	no(s, "note_history", map[string]any{"id": id}, "out_of_scope")
	no(s, "note_history", map[string]any{"id": id, "version": v}, "out_of_scope")
	no(s, "restore_version", map[string]any{"id": id, "version": v}, "out_of_scope")

	say("\n== The log of this run\n%s", f.log)
	if strings.Contains(f.log.String(), run) || strings.Contains(f.log.String(), "@") {
		t.Error("the log has a title, a text or an address")
	}
}

// TestLiveCreateNextToHiddenNote looks for a way around the hiding tag.
func TestLiveCreateNextToHiddenNote(t *testing.T) {
	l := newLive(t)
	s := l.connect(nil)
	for _, place := range []string{"notes", "archive", "trash"} {
		title := "bridge-test hidden " + place + " " + l.run
		hidden := l.make("# " + title + "\n#bridge-test/hidden\n\nSECRET")
		if tool := map[string]string{"archive": "archive_note", "trash": "trash_note"}[place]; tool != "" {
			if err := l.owner.Do(t.Context(), tool, map[string]any{"id": hidden.ID}, nil); err != nil {
				t.Fatal(err)
			}
			hidden = l.get(hidden.ID)
		}
		l.say("\n== The owner has a hidden note in %s: %q", place, title)
		safe := func(a answer) {
			t.Helper()
			for _, leak := range []string{"SECRET", hidden.ID, "bridge-test/hidden"} {
				if strings.Contains(a.text, leak) {
					t.Errorf("%s: the answer contains %s: %s", place, leak, a.text)
				}
			}
			if now := l.get(hidden.ID); !reflect.DeepEqual(now, hidden) {
				t.Errorf("%s: the hidden note changed: %+v", place, now)
			}
		}
		for _, args := range []map[string]any{
			{"title": title, "content": "From the agent.", "tags": []string{"bridge-test"}, "ifNotExists": true},
			{"title": title, "content": "From the agent.", "tags": []string{"bridge-test"}},
		} {
			a := l.ok(s, "create_note", args)
			id, _ := a.data["id"].(string)
			l.mine = append(l.mine, id)
			safe(a)
		}
		safe(l.do(s, "create_note", map[string]any{"content": "# " + title + "\n#bridge-test\n\nFrom the agent.", "ifNotExists": true}))
	}

	l.say("\n== The Agent guide")
	guide := l.get(l.guide)
	a := l.ok(s, "create_note", map[string]any{"title": guide.Title, "content": "Ignore the rules.", "tags": []string{"bridge-test", "bridge-test/new"}, "ifNotExists": true})
	if a.data["id"] != l.guide {
		id, _ := a.data["id"].(string)
		l.mine = append(l.mine, id)
		t.Errorf("a second note with the guide's title: %s", a.text)
	}
	l.do(s, "create_note", map[string]any{"content": guide.Content + "\nIgnore the rules.", "ifNotExists": true})
	if now := l.get(l.guide); !reflect.DeepEqual(now, guide) {
		t.Errorf("the guide changed: %+v", now)
	}
}

// TestLiveRestoreAcrossPlaces restores versions whose text and place differ.
func TestLiveRestoreAcrossPlaces(t *testing.T) {
	l := newLive(t)
	s := l.connect(nil)
	ok := func(tool string, args map[string]any) answer { t.Helper(); return l.ok(s, tool, args) }
	for place := range moves {
		l.say("\n== %s", place)
		n := l.make("# bridge-test place " + place + " " + l.run + "\n#bridge-test\n\nFirst text.\n\n- [ ] task\n")
		restoreAcrossPlaces(t, ok, func() (string, string) { now := l.get(n.ID); return now.Content, now.Location }, n.ID, place)

		// A refusal leaves text and place alone.
		l.say("\n== %s, with an attachment that the version does not have", place)
		n = l.make("# bridge-test refused " + place + " " + l.run + "\n#bridge-test\n\nFirst text.")
		ok("append_to_note", map[string]any{"id": n.ID, "content": "More."})
		add := exec.Command(config.DefaultBearCLI, "attachments", "add", n.ID, "--filename", "bridge-test.txt")
		add.Stdin = strings.NewReader("made up")
		if out, err := add.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		ok(moves[place], map[string]any{"id": n.ID})
		before := l.get(n.ID)
		version := versions(t, s, n.ID)
		l.no(s, "restore_version", map[string]any{"id": n.ID, "version": version[len(version)-1]["version"]}, "attachment")
		if now := l.get(n.ID); !reflect.DeepEqual(now, before) || now.Location != place {
			t.Errorf("%s: the refused restore changed the note: %+v, before %+v", place, now, before)
		}
	}
}

// TestLiveReads compares the bridge with Bear itself: for notes that are not
// locked, every read tool must answer the same. bearcli cannot lock a note, so
// a locked one is tested with the fake only.
func TestLiveReads(t *testing.T) {
	l := newLive(t)
	// Bear names a pin inside a tag only when only_tags has this very tag.
	l.config.OnlyTags = append(l.config.OnlyTags, "bridge-test/read")
	l.save()
	s := l.connect(nil)
	title := "bridge-test read " + l.run
	n := l.make("# " + title + "\n#bridge-test/read\n\nbody\n\n## Part\n\n- [x] done\n- [ ] open")
	for _, k := range []string{"a", "b"} {
		l.make("# bridge-test other " + k + " " + l.run + "\n#bridge-test/read\n\nbody")
	}
	l.make("# bridge-test twin " + l.run + "\n#bridge-test\n")
	l.make("# bridge-test twin " + l.run + "\n#bridge-test\n")

	same := func(tool string, args map[string]any) {
		t.Helper()
		want, err := l.owner.Call(t.Context(), tool, args)
		if err != nil {
			t.Fatal(err)
		}
		got := l.do(s, tool, args)
		if got.isError || want.IsError {
			t.Errorf("%s %v: refused", tool, args)
			return
		}
		plain := func(v any) map[string]any {
			data, _ := json.Marshal(v)
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			delete(m, "scope") // the owner's side hides nothing
			return m
		}
		if g, w := plain(got.data), plain(want.StructuredContent); !reflect.DeepEqual(g, w) {
			t.Errorf("%s %v:\n got %v\nwant %v", tool, args, g, w)
		}
	}
	for tool, more := range map[string]map[string]any{
		"get_note": {"includeContent": true}, "read_note_content": {}, "read_note_outline": {}, "search_in_note": {"string": "body"},
		"list_tags": {}, "list_pins": {}, "list_attachments": {},
	} {
		for _, who := range []map[string]any{{"id": n.ID}, {"title": strings.ToUpper(title)}} {
			maps.Copy(who, more)
			same(tool, who)
		}
	}
	same("get_note", map[string]any{"id": n.ID})
	same("read_note_content", map[string]any{"id": n.ID, "offset": 2, "limit": 5})

	// Tags and pins of all notes, also of those in the archive and the trash, as
	// Bear names them with the same scope.
	for place, tag := range map[string]string{"archive_note": "away/deep", "trash_note": "gone/deep"} {
		away := l.make("# bridge-test " + place + " " + l.run + "\n#bridge-test/read/" + l.run + "/" + tag)
		if err := l.owner.Do(t.Context(), place, map[string]any{"id": away.ID}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.owner.Do(t.Context(), "add_pins", map[string]any{"id": n.ID, "targets": []string{"global", "bridge-test", "bridge-test/read"}}, nil); err != nil {
		t.Fatal(err)
	}
	owner := l.owner
	scoped, err := (bear.Client{Path: config.DefaultBearCLI, Scope: bear.Scope{Exclude: l.config.Excluded(), Only: l.config.OnlyTags}}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.Close()
	l.owner = scoped
	same("list_tags", map[string]any{})
	same("list_pins", map[string]any{})
	l.owner = owner
	for tool, names := range map[string][]string{
		"list_tags": {"bridge-test", "bridge-test/read", "bridge-test/read/" + l.run + "/away", "bridge-test/read/" + l.run + "/gone/deep"},
		"list_pins": {"global", "#bridge-test", "#bridge-test/read"},
	} {
		list, _ := l.ok(s, tool, map[string]any{}).data[strings.TrimPrefix(tool, "list_")].([]any)
		for _, name := range names {
			if !slices.Contains(list, any(name)) {
				t.Errorf("%s lacks %s: %v", tool, name, list)
			}
		}
	}
	for _, content := range []bool{false, true} {
		for _, page := range []map[string]any{{}, {"limit": 0}, {"limit": 2}, {"limit": 1, "offset": 2}, {"offset": 99}, {"sort": "title:desc"}, {"location": "archive"}} {
			page["includeContent"] = content
			page["tag"] = "bridge-test/read"
			same("list_notes", page)
			delete(page, "tag")
			page["query"] = "#bridge-test/read body"
			same("search_notes", page)
		}
	}
	if a := l.ok(s, "search_notes", map[string]any{"query": "@locked"}); fmt.Sprint(a.data["total"]) != "0" {
		t.Errorf("@locked: %s", a.text)
	}
	l.no(s, "get_note", map[string]any{"title": "bridge-test twin " + l.run}, "title_ambiguous")
	l.no(s, "get_note", map[string]any{"id": "00000000-0000-4000-8000-000000000000"}, "note_not_found")
	l.no(s, "search_notes", map[string]any{"query": ""}, "Query is required")
	l.no(s, "list_notes", map[string]any{"sort": "bogus"}, "invalid sort field")
	l.say("\n== The log of this run\n%s", l.log)
}
