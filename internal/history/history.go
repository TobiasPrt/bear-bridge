// Package history keeps the state of notes before each change, in one folder on
// this Mac. Every saved version is a file of its own.
package history

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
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

var errDamaged = errors.New("history entry is damaged")

// Store is the history folder:
//
//	versions/<note>/<time>-<order>-<version>.txt   one saved version
//	lock                                           held while something is written
//	.git, notes, imported                          the history of version 0.2.1 and older, see import.go
//
// A version's file has one line of JSON and then the text of the note, byte for
// byte. It gets its name only when it is complete on the disk.
type Store struct{ Dir string }

const (
	lockTime = 20 * time.Second // how long a writer waits for another one
	timeName = "20060102T150405.000000000Z"
	tempName = ".new-"
)

// header is the first line of a version's file.
type header struct {
	Version
	Pins   []string `json:"pins"`
	Note   string   `json:"note"`
	SHA256 string   `json:"sha256"` // of the text
}

func (s Store) versions() string { return filepath.Join(s.Dir, "versions") }

// Init creates the folder if there is none, and removes what a killed process
// left half-written.
func (s Store) Init(ctx context.Context) error {
	for _, dir := range []string{s.Dir, s.versions()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	left, _ := filepath.Glob(filepath.Join(s.versions(), "*", tempName+"*"))
	for _, f := range left {
		_ = os.Remove(f)
	}
	return nil
}

// lock lets one writer in, also when several programs use the folder. The
// system takes the lock back when a program ends, however it ends.
func (s Store) lock(ctx context.Context) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(lockTime); ; {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(end) {
			f.Close()
			return nil, fmt.Errorf("the history is in use: %w", err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Check says whether the next change could be saved. It changes nothing.
func (s Store) Check(ctx context.Context) error {
	if info, err := os.Stat(s.versions()); err != nil || !info.IsDir() {
		return errors.New("the history folder is missing")
	}
	if _, err := os.ReadDir(s.versions()); err != nil {
		return errors.New("the history cannot be read")
	}
	f, err := os.CreateTemp(s.versions(), "check-*")
	if err != nil {
		return errors.New("the history folder is not writable")
	}
	_, err = f.WriteString("check")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if rerr := os.Remove(f.Name()); err == nil {
		err = rerr
	}
	if err != nil {
		return errors.New("the history folder is not writable")
	}
	return nil
}

var plainID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// folder is the name of a note's folder.
func folder(noteID string) string {
	if plainID.MatchString(noteID) {
		return noteID
	}
	return "hex." + hex.EncodeToString([]byte(noteID))
}

// Save records the state of a note before tool changes it. When it returns
// without an error, the state is in the history.
func (s Store) Save(ctx context.Context, noteID string, st State, tool, caller string) error {
	if noteID == "" {
		return errors.New("no note id")
	}
	if err := os.MkdirAll(s.versions(), 0o700); err != nil {
		return err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	files, err := s.files(folder(noteID))
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	at := now
	if len(files) > 0 {
		newest := files[len(files)-1]
		if _, have, err := newest.read(); err == nil && same(have, st) {
			return nil // the newest version is this state already
		}
		// The names keep the order, also when the clock was set back.
		if !at.After(newest.at) {
			at = newest.at.Add(time.Nanosecond)
		}
	}
	id := make([]byte, 6)
	_, _ = rand.Read(id) // never fails
	return s.write(folder(noteID), at, 0, newHeader(hex.EncodeToString(id), noteID, now, tool, caller, st), st.Content, true)
}

func same(a, b State) bool {
	return a.Title == b.Title && a.Location == b.Location && a.Content == b.Content && slices.Equal(a.Pins, b.Pins)
}

func newHeader(id, note string, saved time.Time, before, caller string, st State) header {
	pins := st.Pins
	if pins == nil {
		pins = []string{}
	}
	sum := sha256.Sum256([]byte(st.Content))
	return header{
		Version: Version{ID: id, Saved: saved, Before: before, Caller: caller, Title: st.Title, Location: st.Location, Length: len(st.Content)},
		Pins:    pins, Note: note, SHA256: hex.EncodeToString(sum[:]),
	}
}

// write puts one version into its folder, in one step: whatever happens, there
// is the whole file or none. With full the file is on the disk for good when
// write returns; without it the caller sees to that.
func (s Store) write(folder string, at time.Time, order int, h header, text string, full bool) error {
	dir := filepath.Join(s.versions(), folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	head, err := json.Marshal(h)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, tempName+"*") // created with mode 600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(append(head, '\n'), text...))
	if err == nil && full {
		err = f.Sync()
	} else if err == nil {
		err = syscall.Fsync(int(f.Fd()))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%s-%06d-%s.txt", at.UTC().Format(timeName), order, h.ID)
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	if !full {
		return nil
	}
	return errors.Join(syncDir(dir), syncDir(s.versions()))
}

// syncDir makes new names in a folder last.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// file is one saved version, known by its name.
type file struct {
	path, id string
	at       time.Time
}

var fileName = regexp.MustCompile(`^(\d{8}T\d{6}\.\d{9}Z)-\d{6,}-([0-9a-f]{7,64})\.txt$`)

// files lists a note's versions, oldest first.
func (s Store) files(folder string) ([]file, error) {
	dir := filepath.Join(s.versions(), folder)
	entries, err := os.ReadDir(dir) // sorted by name
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []file
	for _, e := range entries {
		m := fileName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		at, err := time.Parse(timeName, m[1])
		if err != nil {
			continue
		}
		all = append(all, file{filepath.Join(dir, e.Name()), m[2], at})
	}
	return all, nil
}

func (f file) read() (header, State, error) {
	var h header
	data, err := os.ReadFile(f.path)
	if err != nil {
		return h, State{}, err
	}
	head, text, ok := bytes.Cut(data, []byte("\n"))
	if !ok || json.Unmarshal(head, &h) != nil {
		return h, State{}, errDamaged
	}
	if sum := sha256.Sum256(text); hex.EncodeToString(sum[:]) != h.SHA256 {
		return h, State{}, errDamaged
	}
	return h, State{Title: h.Title, Location: h.Location, Pins: h.Pins, Content: string(text)}, nil
}

// List returns the newest versions of a note, newest first. A damaged file does
// not hide the others.
func (s Store) List(ctx context.Context, noteID string, limit int) ([]Version, error) {
	files, err := s.files(folder(noteID))
	if err != nil {
		return nil, err
	}
	versions := []Version{}
	for _, f := range slices.Backward(files) {
		if len(versions) == limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, _, err := f.read()
		if errors.Is(err, errDamaged) {
			continue
		}
		if err != nil {
			return nil, err
		}
		versions = append(versions, h.Version)
	}
	return versions, nil
}

var versionID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// Load returns one saved state of a note. The beginning of a version's id is
// enough when only one version has it.
func (s Store) Load(ctx context.Context, noteID, version string) (State, error) {
	if !versionID.MatchString(version) {
		return State{}, ErrNoVersion
	}
	files, err := s.files(folder(noteID))
	if err != nil {
		return State{}, err
	}
	files = slices.DeleteFunc(files, func(f file) bool { return !strings.HasPrefix(f.id, version) })
	if len(files) != 1 {
		return State{}, ErrNoVersion
	}
	_, st, err := files[0].read()
	return st, err
}
