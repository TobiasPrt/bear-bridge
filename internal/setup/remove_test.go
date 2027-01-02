package setup

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/TobiasPrt/bear-bridge/internal/history"
)

// leftAlone is what removal must not touch.
func (f *fixture) leftAlone() (s string) {
	f.api.Edit(func() { s = mustJSON([]any{f.api.IDPs, f.api.Sub, f.api.Org["name"]}) })
	return s
}

func (f *fixture) gone() {
	f.t.Helper()
	f.api.Edit(func() {
		left := mustJSON([]any{len(f.api.Apps), len(f.api.Tokens), len(f.api.Tunnels), len(f.api.Records), len(f.api.Services), len(f.api.Routes), len(f.api.Scripts)})
		if left != "[0,0,0,0,0,0,0]" || strings.Contains(mustJSON(f.api.Ruleset), "noindex") {
			f.t.Errorf("left at Cloudflare: %s", left)
		}
	})
	if len(f.loaded) != 0 {
		f.t.Errorf("still running: %v", f.loaded)
	}
	if files, _ := os.ReadDir(f.env.AgentsDir); len(files) != 0 {
		f.t.Errorf("files of background jobs: %v", files)
	}
	f.closed()
}

func (f *fixture) files() (names []string) {
	files, _ := os.ReadDir(string(f.env.Dir))
	for _, x := range files {
		names = append(names, x.Name())
	}
	return names
}

func TestRemove(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*testing.T) *fixture{
		"own domain": func(t *testing.T) *fixture { f := newFixture(t); f.setup(onOwnDomain...); return f },
		"free":       func(t *testing.T) *fixture { f := newFixture(t); f.setup(onFreeAddress...); return f },
		"0.2.1":      oldFixture,
		"went back": func(t *testing.T) *fixture {
			f := oldFixture(t)
			f.noUDP = true
			f.answer(keepAll...)
			if err := f.env.Setup(t.Context()); !errors.Is(err, ErrMovedBack) {
				t.Fatal(err)
			}
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := prepare(t)
			notes, alone := len(f.bear.Notes()), f.leftAlone()
			if len(f.config().ServiceTokens) == 0 {
				f.answer("")
				if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
					t.Fatal(err)
				}
			}
			store := history.Store{Dir: f.env.Dir.History()}
			if err := errors.Join(store.Init(t.Context()), store.Save(t.Context(), "NOTE-2", history.State{Title: "x", Content: "text"}, "edit_note", "user")); err != nil {
				t.Fatal(err)
			}

			f.api.Writes()
			f.answer("") // Enter changes nothing
			if err := f.env.Remove(t.Context()); !errors.Is(err, ErrStopped) || len(f.api.Writes()) != 0 || len(f.loaded) != 3 {
				t.Fatalf("Enter removed something: %v", err)
			}

			f.answer("2", "")
			if err := f.env.Remove(t.Context()); err != nil {
				t.Fatalf("%v\n%s", err, f.out)
			}
			f.record("remove-" + strings.ReplaceAll(name, " ", "-") + ".txt")
			f.shows("The saved versions of notes are still in")
			f.gone()
			if got := f.files(); !slices.Equal(got, []string{"history"}) {
				t.Errorf("files: %v", got)
			}
			if versions, err := store.List(t.Context(), "NOTE-2", 5); err != nil || len(versions) != 1 {
				t.Errorf("the saved versions: %v %v", versions, err)
			}
			if name == "0.2.1" && f.git("log", "--format=%s") != "before edit_note\nbefore edit_note\n" {
				t.Error("the old history changed")
			}
			if f.leftAlone() != alone || len(f.bear.Notes()) != notes {
				t.Error("removed too much")
			}
			f.answer("3")
			if err := f.env.Remove(t.Context()); !errors.Is(err, errNotInstalled) {
				t.Errorf("a second time: %v", err)
			}
		})
	}
}

func TestRemoveEverything(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	mine := filepath.Join(string(f.env.Dir), "my file")
	if err := os.WriteFile(mine, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.answer("3", "")
	if err := f.env.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.record("remove-everything.txt")
	f.gone()
	if got := f.files(); !slices.Equal(got, []string{"my file"}) {
		t.Errorf("files: %v", got)
	}
}

// What another program made in the same account stays.
func TestRemoveLeavesForeignThingsAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	before := ""
	foreign := func() (s string) {
		f.api.Edit(func() {
			s = mustJSON([]any{f.api.Apps[0], f.api.Tunnels[0], f.api.Records[0], f.api.Services[0], f.api.Routes[0], f.api.Scripts["other"], f.api.Tokens[0], f.api.Ruleset["rules"].([]any)[0]})
		})
		return s
	}
	f.api.Edit(func() {
		put := func(list *[]map[string]any, x map[string]any) {
			x["id"] = "other"
			*list = append([]map[string]any{x}, *list...)
		}
		put(&f.api.Apps, map[string]any{"name": "other", "domain": "other.example.com"})
		put(&f.api.Tunnels, map[string]any{"name": "other"})
		put(&f.api.Records, map[string]any{"name": host, "type": "TXT", "content": "mine"})
		put(&f.api.Services, map[string]any{"name": "other", "service_id": "other", "http_port": 1.0, "host": map[string]any{"network": map[string]any{}}})
		put(&f.api.Routes, map[string]any{"pattern": "other.example.com/*", "script": "other"})
		put(&f.api.Tokens, map[string]any{"name": "other"})
		f.api.Scripts["other"] = nil
		f.api.Ruleset["rules"] = append([]any{map[string]any{"id": "other", "ref": "other"}}, f.api.Ruleset["rules"].([]any)...)
	})
	delete(f.api.Scripts, "other")
	before = foreign()
	f.answer("2", "")
	if err := f.env.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if foreign() != before {
		t.Error("something of another program changed")
	}
}

func TestRemoveCutOff(t *testing.T) {
	cutOff(t, func(t *testing.T) *fixture {
		f := newFixture(t)
		f.setup(onOwnDomain...)
		f.answer("")
		if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
			t.Fatal(err)
		}
		return f
	},
		func(f *fixture) error { f.answer("2", ""); return f.env.Remove(f.t.Context()) },
		func(*fixture) {},
		func(f *fixture) {
			if len(f.files()) > 1 { // it did not finish
				f.answer("2", "")
				if err := f.env.Remove(f.t.Context()); err != nil {
					f.t.Error(err)
				}
			}
			f.gone()
		})
}
