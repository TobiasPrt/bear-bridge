package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSaveListLoad(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no git, as on most Macs
	s := Store{Dir: filepath.Join(t.TempDir(), "with space", "history")}
	first := State{Title: "One", Location: "notes", Pins: []string{"global"}, Content: "# One\r\n\n  spaces \n\nüöä\n\n"}
	second := State{Title: "Two", Location: "trash", Pins: []string{}, Content: ""}
	for _, st := range []State{first, first, second} {
		if err := s.Save(t.Context(), "NOTE-1", st, "overwrite_note", "user"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Save(t.Context(), "../outside", first, "trash_note", "service-token:bot"); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(t.Context(), "", first, "trash_note", "user"); err == nil {
		t.Error("saved without a note id")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "outside")); err == nil {
		t.Error("a note id left its folder")
	}

	list, err := s.List(t.Context(), "NOTE-1", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	if v := list[0]; v.Title != "Two" || v.Location != "trash" || v.Before != "overwrite_note" || v.Caller != "user" || time.Since(v.Saved) > time.Minute {
		t.Errorf("newest: %+v", v)
	}
	if v := list[1]; v.Length != len(first.Content) {
		t.Errorf("oldest: %+v", v)
	}
	if newest, err := s.List(t.Context(), "NOTE-1", 1); err != nil || len(newest) != 1 || newest[0] != list[0] {
		t.Errorf("limit: %v %v", newest, err)
	}
	if none, err := s.List(t.Context(), "NOTE-2", 10); err != nil || none == nil || len(none) != 0 {
		t.Errorf("unknown note: %v %v", none, err)
	}
	got, err := s.Load(t.Context(), "NOTE-1", list[1].ID)
	if err != nil || got.Content != first.Content || got.Title != "One" || len(got.Pins) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := s.Load(t.Context(), "NOTE-1", list[1].ID[:8]); err != nil || got.Title != "One" {
		t.Errorf("short id: %+v %v", got, err)
	}

	// A version of another note is not a version of this one.
	other, err := s.List(t.Context(), "../outside", 10)
	if err != nil || len(other) != 1 || other[0].Caller != "service-token:bot" {
		t.Fatalf("%v %v", other, err)
	}
	for _, v := range []string{other[0].ID, "HEAD", "--help", "main", "", "0000000", "../../lock"} {
		if _, err := s.Load(t.Context(), "NOTE-1", v); !errors.Is(err, ErrNoVersion) {
			t.Errorf("%q: %v", v, err)
		}
	}
	checkModes(t, s)
}

// checkModes looks for files that others can read.
func checkModes(t *testing.T, s Store) {
	t.Helper()
	err := filepath.WalkDir(s.Dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" || d.Name() == "notes" { // not written by this version
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v", path, info.Mode())
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

func TestCheck(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "history")}
	if s.Check(t.Context()) == nil {
		t.Error("a missing history is fine")
	}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context()); err != nil {
		t.Error(err)
	}
	if err := os.Chmod(s.versions(), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(s.versions(), 0o700)
	if s.Check(t.Context()) == nil {
		t.Error("a folder that cannot be written is fine")
	}
	if err := s.Save(t.Context(), "N", State{}, "trash_note", "user"); err == nil {
		t.Error("no error although nothing was saved")
	}
}

// Who was killed while writing leaves a part of a file. It is no version, and it
// goes away.
func TestHalfWrittenFile(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "history")}
	for _, text := range []string{"one", "two", "three"} {
		if err := s.Save(t.Context(), "N", State{Title: text, Content: text}, "edit_note", "user"); err != nil {
			t.Fatal(err)
		}
	}
	half := filepath.Join(s.versions(), "N", tempName+"123")
	if err := os.WriteFile(half, []byte(`{"version":"ab`), 0o600); err != nil {
		t.Fatal(err)
	}
	if list, err := s.List(t.Context(), "N", 10); err != nil || len(list) != 3 {
		t.Errorf("%v %v", list, err)
	}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(half); err == nil {
		t.Error("the part stays forever")
	}

	// A file that the disk damaged is noticed, and hides no other version.
	files, err := s.files("N")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(files[2].path, 260); err != nil {
		t.Fatal(err)
	}
	if list, err := s.List(t.Context(), "N", 10); err != nil || len(list) != 2 || list[0].Title != "two" {
		t.Errorf("%v %v", list, err)
	}
	if _, err := s.Load(t.Context(), "N", files[2].id); err == nil || errors.Is(err, ErrNoVersion) {
		t.Errorf("damaged: %v", err)
	}
	// The state is saved again, because nobody can bring back the damaged one.
	if err := s.Save(t.Context(), "N", State{Title: "three", Content: "three"}, "edit_note", "user"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(t.Context(), "N", 10); len(list) != 3 || list[0].Title != "three" {
		t.Errorf("%v", list)
	}
}

func TestClockSetBack(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "history")}
	future := time.Now().Add(time.Hour)
	if err := s.write("N", future, 0, newHeader("aaaaaaaaaaaa", "N", future, "edit_note", "user", State{Title: "before"}), "", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(t.Context(), "N", State{Title: "after"}, "edit_note", "user"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(t.Context(), "N", 10)
	if err != nil || len(list) != 2 || list[0].Title != "after" || time.Since(list[0].Saved).Abs() > time.Minute {
		t.Errorf("%+v %v", list, err)
	}
}

// Two programs on one folder wait for each other. A Store of its own stands for
// a program: the lock belongs to the open file.
func TestTwoWriters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for i := range 10 {
				if err := (Store{Dir: dir}).Save(t.Context(), "N", State{Title: fmt.Sprint(w, "-", i)}, "edit_note", "user"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	list, err := Store{Dir: dir}.List(t.Context(), "N", 100)
	if err != nil || len(list) != 80 {
		t.Errorf("%d versions, %v", len(list), err)
	}

	unlock, err := Store{Dir: dir}.lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := (Store{Dir: dir}).Save(ctx, "N", State{Title: "x"}, "edit_note", "user"); err == nil {
		t.Error("saved although another program was writing")
	}
	unlock()
	if err := (Store{Dir: dir}).Save(t.Context(), "N", State{Title: "x"}, "edit_note", "user"); err != nil {
		t.Error(err)
	}
}

// oldStore writes like version 0.2.1: into a git repository.
type oldStore struct {
	t   *testing.T
	dir string
}

func (o oldStore) git(args ...string) string {
	o.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", o.dir, "-c", "commit.gpgSign=false", "-c", "core.autocrlf=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=bear-bridge", "GIT_AUTHOR_EMAIL=bear-bridge@localhost", "GIT_COMMITTER_NAME=bear-bridge", "GIT_COMMITTER_EMAIL=bear-bridge@localhost")
	out, err := cmd.CombinedOutput()
	if err != nil {
		o.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (o oldStore) init() {
	o.t.Helper()
	if err := os.MkdirAll(o.dir, 0o700); err != nil {
		o.t.Fatal(err)
	}
	o.git("init", "--quiet", "--initial-branch=main")
}

// save returns the id that 0.2.1 told agents.
func (o oldStore) save(noteID string, st State, tool, caller string) string {
	o.t.Helper()
	dir := filepath.Join(o.dir, "notes", folder(noteID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		o.t.Fatal(err)
	}
	meta := fmt.Sprintf("{\n  \"title\": %q,\n  \"location\": %q,\n  \"pins\": [\n    \"global\"\n  ]\n}\n", st.Title, st.Location)
	for name, text := range map[string]string{"note.md": st.Content, "state.json": meta} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			o.t.Fatal(err)
		}
	}
	o.git("add", "--force", "--", "notes/"+folder(noteID))
	o.git("commit", "--quiet", "--message", "before "+tool+"\n\nCaller: "+caller, "--", "notes/"+folder(noteID))
	return o.git("log", "-1", "--format=%h", "--abbrev=12")
}

func TestImport(t *testing.T) {
	// Settings of the caller must not redirect git.
	dir := filepath.Join(t.TempDir(), "with space", "history")
	old, s := oldStore{t, dir}, Store{Dir: dir}
	old.init()
	type saved struct {
		note, id string
		State
	}
	var all []saved
	for i := range 25 { // more than one in the same second
		for _, note := range []string{"NOTE-1", "../outside"} {
			st := State{Title: fmt.Sprintf("%s %d", note, i), Location: "notes", Pins: []string{"global"}, Content: fmt.Sprintf("# %d\r\n\n  üöä \n\n", i)}
			all = append(all, saved{note, old.save(note, st, "edit_note", "service-token:bot"), st})
		}
	}
	head, files := old.git("rev-parse", "HEAD"), old.git("status", "--porcelain")
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere"))

	// Before the import a change can be saved already.
	if !s.Pending() {
		t.Error("the old history is not noticed")
	}
	if err := s.Save(t.Context(), "NOTE-1", State{Title: "new", Location: "notes"}, "trash_note", "user"); err != nil {
		t.Fatal(err)
	}

	// Cut off in the middle: what is there stays, and the next run adds the rest.
	stop := filepath.Join(s.versions(), folder("../outside"))
	if err := os.WriteFile(stop, nil, 0o600); err != nil { // no folder can be made there
		t.Fatal(err)
	}
	if n, err := s.Import(t.Context()); err == nil || !s.Pending() {
		t.Errorf("imported %d although it could not write", n)
	}
	if err := os.Remove(stop); err != nil {
		t.Fatal(err)
	}
	before, _ := s.List(t.Context(), "NOTE-1", 100)
	if len(before) < 2 {
		t.Fatalf("the test did not stop in the middle: %v", before)
	}
	// One file was only half on the disk when the power went away.
	half, _ := s.files("NOTE-1")
	if err := os.Truncate(half[0].path, 30); err != nil {
		t.Fatal(err)
	}

	n, err := s.Import(t.Context())
	if err != nil || n != len(all)-(len(before)-1)+1 || s.Pending() {
		t.Errorf("imported %d: %v", n, err)
	}
	for _, note := range []string{"NOTE-1", "../outside"} {
		list, err := s.List(t.Context(), note, 100)
		if err != nil {
			t.Fatal(err)
		}
		if note == "NOTE-1" {
			if list[0].Title != "new" {
				t.Errorf("newest: %+v", list[0])
			}
			list = list[1:]
		}
		if len(list) != 25 {
			t.Errorf("%s has %d versions", note, len(list))
		}
		for i, v := range list {
			want := all[len(all)-2-2*i]
			if note != want.note {
				want = all[len(all)-1-2*i]
			}
			if v.ID != want.id || v.Title != want.Title || v.Before != "edit_note" || v.Caller != "service-token:bot" || v.Length != len(want.Content) || time.Since(v.Saved) > time.Hour {
				t.Errorf("version %d: %+v, want %+v", i, v, want)
			}
			if got, err := s.Load(t.Context(), note, want.id); err != nil || !same(got, want.State) {
				t.Errorf("%s: %+v %v", want.id, got, err)
			}
		}
	}
	checkModes(t, s)

	// Nothing more to do, and nothing happened to the old repository.
	if n, err := s.Import(t.Context()); n != 0 || err != nil {
		t.Errorf("second import: %d %v", n, err)
	}
	t.Setenv("GIT_DIR", "")
	os.Unsetenv("GIT_DIR")
	if got := old.git("rev-parse", "HEAD"); got != head {
		t.Error("the old history changed")
	}
	if got := old.git("status", "--porcelain", "--untracked-files=no"); files != "" || got != "" {
		t.Errorf("status: %q %q", files, got)
	}
	old.git("fsck", "--strict")

	// The owner went back to 0.2.1 for a while.
	id := old.save("NOTE-1", State{Title: "meanwhile", Location: "trash"}, "trash_note", "user")
	if n, err := s.Import(t.Context()); n != 1 || err != nil {
		t.Errorf("third import: %d %v", n, err)
	}
	if got, err := s.Load(t.Context(), "NOTE-1", id); err != nil || got.Title != "meanwhile" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestImportWithoutAnything(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "history")}
	if n, err := s.Import(t.Context()); n != 0 || err != nil || s.Pending() {
		t.Errorf("no old history: %d %v", n, err)
	}
	oldStore{t, s.Dir}.init() // 0.2.1 was set up, but nothing was changed yet
	if n, err := s.Import(t.Context()); n != 0 || err != nil || s.Pending() {
		t.Errorf("empty history: %d %v", n, err)
	}
}

func TestImportWithoutGit(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "history")}
	old := oldStore{t, s.Dir}
	old.init()
	id := old.save("N", State{Title: "old"}, "edit_note", "user")
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	if _, err := s.Import(t.Context()); !errors.Is(err, ErrNoGit) || !s.Pending() {
		t.Errorf("got %v", err)
	}
	if err := s.Save(t.Context(), "N", State{Title: "new"}, "edit_note", "user"); err != nil {
		t.Error(err)
	}
	t.Setenv("PATH", path)
	if n, err := s.Import(t.Context()); n != 1 || err != nil {
		t.Errorf("%d %v", n, err)
	}
	if list, _ := s.List(t.Context(), "N", 10); len(list) != 2 || list[1].ID != id {
		t.Errorf("%v", list)
	}
}

// One broken file in the old repository must not keep the others away.
func TestImportGoesAroundDamage(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "history")}
	old := oldStore{t, s.Dir}
	old.init()
	old.save("N", State{Title: "one", Content: "one"}, "edit_note", "user")
	old.save("N", State{Title: "two", Content: "two"}, "edit_note", "user")
	old.save("N", State{Title: "three", Content: "three"}, "edit_note", "user")
	hash := old.git("rev-parse", "HEAD~1:notes/N/note.md")
	object := filepath.Join(s.Dir, ".git", "objects", hash[:2], hash[2:])
	if err := os.Chmod(object, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := s.Import(t.Context())
	if n != 2 || err == nil || !strings.Contains(err.Error(), "1 older versions are damaged") || !s.Pending() {
		t.Errorf("%d %v", n, err)
	}
	if list, _ := s.List(t.Context(), "N", 10); len(list) != 2 || list[0].Title != "three" || list[1].Title != "one" {
		t.Errorf("%v", list)
	}
}
