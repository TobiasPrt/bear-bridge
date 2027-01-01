// Package history keeps the state of notes before each change, in a git
// repository on this Mac. It has no remote and is never pushed.
package history

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// State is everything needed to bring a note back.
type State struct {
	Title    string   `json:"title"`
	Location string   `json:"location"`
	Pins     []string `json:"pins"`
	Content  string   `json:"-"`
}

// Version is one saved state.
type Version struct {
	ID       string    `json:"version"`
	Saved    time.Time `json:"saved"`
	Before   string    `json:"before"` // the tool that changed the note next
	Caller   string    `json:"caller"`
	Title    string    `json:"title"`
	Location string    `json:"location"`
	Length   int       `json:"length"`
}

// ErrNoVersion means that the note has no such version.
var ErrNoVersion = errors.New("this note has no such version")

// Store is the history folder. Callers run Save one at a time.
type Store struct{ Dir string }

// git runs git without any setting of the user: no hooks, no signing, no
// global ignore file.
func (s Store) git(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{
		"-C", s.Dir, "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false",
		"-c", "core.autocrlf=false", "-c", "core.fsync=committed",
	}, args...)...)
	// Variables such as GIT_DIR would send the history somewhere else.
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C",
		"GIT_CEILING_DIRECTORIES="+filepath.Dir(s.Dir),
		"GIT_AUTHOR_NAME=bear-bridge", "GIT_AUTHOR_EMAIL=bear-bridge@localhost",
		"GIT_COMMITTER_NAME=bear-bridge", "GIT_COMMITTER_EMAIL=bear-bridge@localhost")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

// Unlock removes a lock that a killed git left behind; with it every later
// save would fail. The server calls it once, before it takes requests.
func (s Store) Unlock() {
	lock := filepath.Join(s.Dir, ".git", "index.lock")
	if info, err := os.Stat(lock); err == nil && time.Since(info.ModTime()) > time.Minute {
		_ = os.Remove(lock)
	}
}

// Init creates the repository if there is none.
func (s Store) Init(ctx context.Context) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(s.Dir, ".git")); err == nil {
		return nil
	}
	_, err := s.git(ctx, "init", "--quiet", "--initial-branch=main")
	return err
}

// Check says whether the next change could be saved. It changes nothing.
func (s Store) Check(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(s.Dir, ".git")); err != nil {
		return errors.New("the history folder is missing")
	}
	if info, err := os.Stat(filepath.Join(s.Dir, ".git", "index.lock")); err == nil && time.Since(info.ModTime()) > time.Minute {
		return errors.New("git left a lock behind")
	}
	if _, err := s.git(ctx, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return errors.New("git cannot read the history")
	}
	f, err := os.CreateTemp(filepath.Join(s.Dir, ".git"), "check-*")
	if err != nil {
		return errors.New("the history folder is not writable")
	}
	f.Close()
	return os.Remove(f.Name())
}

var plainID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// folder is the place of a note inside the repository.
func folder(noteID string) string {
	if plainID.MatchString(noteID) {
		return "notes/" + noteID
	}
	return "notes/hex." + hex.EncodeToString([]byte(noteID))
}

// Save records the state of a note before tool changes it. When it returns
// without an error, the state is in the history.
func (s Store) Save(ctx context.Context, noteID string, st State, tool, caller string) error {
	if noteID == "" {
		return errors.New("no note id")
	}
	if err := s.Init(ctx); err != nil {
		return err
	}
	dir := folder(noteID)
	if err := os.MkdirAll(filepath.Join(s.Dir, dir), 0o700); err != nil {
		return err
	}
	meta, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{"note.md": []byte(st.Content), "state.json": append(meta, '\n')} {
		if err := os.WriteFile(filepath.Join(s.Dir, dir, name), data, 0o600); err != nil {
			return err
		}
	}
	if _, err := s.git(ctx, "add", "--force", "--", dir); err != nil {
		return err
	}
	changed, err := s.git(ctx, "status", "--porcelain", "--untracked-files=no", "--", dir)
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil // the newest version is this state already
	}
	_, err = s.git(ctx, "commit", "--quiet", "--message", "before "+tool+"\n\nCaller: "+caller, "--", dir)
	return err
}

// List returns the newest versions of a note, newest first.
func (s Store) List(ctx context.Context, noteID string, limit int) ([]Version, error) {
	if _, err := os.Stat(filepath.Join(s.Dir, folder(noteID))); errors.Is(err, os.ErrNotExist) {
		return []Version{}, nil
	}
	out, err := s.git(ctx, "log", "--max-count="+strconv.Itoa(limit),
		"--format=%h%x1f%aI%x1f%s%x1f%(trailers:key=Caller,valueonly,separator=%x20)%x1e", "--abbrev=12", "--", folder(noteID))
	if err != nil {
		return nil, err
	}
	versions := []Version{}
	for _, line := range strings.Split(string(out), "\x1e") {
		f := strings.Split(strings.TrimSpace(line), "\x1f")
		if len(f) != 4 {
			continue
		}
		saved, err := time.Parse(time.RFC3339, f[1])
		if err != nil {
			return nil, err
		}
		v := Version{ID: f[0], Saved: saved.UTC(), Before: strings.TrimPrefix(f[2], "before "), Caller: f[3]}
		st, err := s.load(ctx, noteID, v.ID)
		if err != nil {
			return nil, err
		}
		v.Title, v.Location, v.Length = st.Title, st.Location, len(st.Content)
		versions = append(versions, v)
	}
	return versions, nil
}

var versionID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// Load returns one saved state of a note.
func (s Store) Load(ctx context.Context, noteID, version string) (State, error) {
	if !versionID.MatchString(version) {
		return State{}, ErrNoVersion
	}
	if _, err := os.Stat(filepath.Join(s.Dir, folder(noteID))); err != nil {
		return State{}, ErrNoVersion
	}
	// Only a commit that changed this note is a version of it.
	full, err := s.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", version+"^{commit}")
	if err != nil {
		return State{}, ErrNoVersion
	}
	all, err := s.git(ctx, "log", "--format=%H", "--", folder(noteID))
	if err != nil {
		return State{}, err
	}
	if !bytes.Contains(all, bytes.TrimSpace(full)) {
		return State{}, ErrNoVersion
	}
	return s.load(ctx, noteID, version)
}

func (s Store) load(ctx context.Context, noteID, version string) (State, error) {
	var st State
	meta, err := s.git(ctx, "cat-file", "blob", version+":"+folder(noteID)+"/state.json")
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(meta, &st); err != nil {
		return st, errors.New("history entry is damaged")
	}
	text, err := s.git(ctx, "cat-file", "blob", version+":"+folder(noteID)+"/note.md")
	if err != nil {
		return st, err
	}
	st.Content = string(text)
	return st, nil
}
