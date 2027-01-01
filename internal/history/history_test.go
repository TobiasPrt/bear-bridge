package history

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveListLoad(t *testing.T) {
	// A GIT_DIR of the caller must not redirect the history.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere"))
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
	if _, err := os.Stat(filepath.Join(s.Dir, "outside")); err == nil {
		t.Error("a note id left its folder")
	}

	list, err := s.List(t.Context(), "NOTE-1", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	if v := list[0]; v.Title != "Two" || v.Before != "overwrite_note" || v.Caller != "user" || time.Since(v.Saved) > time.Minute {
		t.Errorf("newest: %+v", v)
	}
	got, err := s.Load(t.Context(), "NOTE-1", list[1].ID)
	if err != nil || got.Content != first.Content || got.Title != "One" || len(got.Pins) != 1 {
		t.Errorf("%+v %v", got, err)
	}

	// A version of another note is not a version of this one.
	other, err := s.List(t.Context(), "../outside", 10)
	if err != nil || len(other) != 1 || other[0].Caller != "service-token:bot" {
		t.Fatalf("%v %v", other, err)
	}
	for _, v := range []string{other[0].ID, "HEAD", "--help", "main", "", "0000000"} {
		if _, err := s.Load(t.Context(), "NOTE-1", v); !errors.Is(err, ErrNoVersion) {
			t.Errorf("%q: %v", v, err)
		}
	}
	if out, err := s.git(t.Context(), "remote"); err != nil || len(out) != 0 {
		t.Errorf("remote: %s %v", out, err)
	}
}

func TestCheckAndUnlock(t *testing.T) {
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
	lock := filepath.Join(s.Dir, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(t.Context(), "N", State{}, "trash_note", "user"); err == nil || !strings.Contains(err.Error(), "index.lock") {
		t.Errorf("saved although git is locked: %v", err)
	}
	s.Unlock() // too fresh: a running git may own it
	if _, err := os.Stat(lock); err != nil {
		t.Error("a fresh lock was removed")
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if s.Check(t.Context()) == nil {
		t.Error("an old lock was not noticed")
	}
	s.Unlock()
	if err := s.Save(t.Context(), "N", State{}, "trash_note", "user"); err != nil {
		t.Error(err)
	}
}
