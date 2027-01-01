package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Up to version 0.2.1 the history was a git repository in the same folder. Its
// versions are copied once. The repository itself is only read: it stays as it
// is, so that the older version still works and nothing can get lost.

// importTime limits one call of git. A large history needs a while.
const importTime = 10 * time.Minute

// ErrNoGit means that there is an old history, and no git to read it with.
var ErrNoGit = errors.New("the older versions need git once; run: xcode-select --install")

// haveGit looks for a git that works. Without Apple's command line tools,
// /usr/bin/git only opens a window that offers to install them.
func haveGit(ctx context.Context) bool {
	path, err := exec.LookPath("git")
	if err != nil {
		return false
	}
	return path != "/usr/bin/git" || exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Run() == nil
}

func (s Store) marker() string { return filepath.Join(s.Dir, "imported") }

// Pending says whether there is an old history that is not copied yet.
func (s Store) Pending() bool {
	if _, err := os.Stat(filepath.Join(s.Dir, ".git")); err != nil {
		return false
	}
	_, err := os.Stat(s.marker())
	return err != nil
}

// Import copies the versions of the old git repository. It can run again at any
// time: it adds only what is missing, and it remembers how far it came only when
// everything is copied. Versions that an older bear-bridge saves later are
// added by the next run.
func (s Store) Import(ctx context.Context) (added int, err error) {
	if _, err := os.Stat(filepath.Join(s.Dir, ".git")); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if !haveGit(ctx) {
		if !s.Pending() {
			return 0, nil
		}
		return 0, ErrNoGit
	}
	if err := s.Init(ctx); err != nil {
		return 0, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return 0, err
	}
	defer unlock()

	// Without a commit there is no HEAD to ask for.
	refs, err := s.git(ctx, "for-each-ref", "--format=%(objectname)", "refs/heads")
	if err != nil {
		return 0, err
	}
	head := "empty"
	if len(bytes.TrimSpace(refs)) > 0 {
		out, err := s.git(ctx, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return 0, err
		}
		head = strings.TrimSpace(string(out))
	}
	if done, err := os.ReadFile(s.marker()); err == nil && strings.TrimSpace(string(done)) == head {
		return 0, nil
	}
	if head != "empty" {
		if added, err = s.copy(ctx, head); err != nil {
			return added, err
		}
	}
	return added, s.mark(head)
}

// mark remembers what is copied. Syncing it also makes everything written
// before it last.
func (s Store) mark(head string) error {
	f, err := os.CreateTemp(s.Dir, tempName+"*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(head + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), s.marker()); err != nil {
		return err
	}
	return syncDir(s.Dir)
}

type commit struct {
	id, full, before, caller string
	saved                    time.Time
	folders                  []string // notes that it changed
	order                    int
}

// copy writes one file for every version up to head.
func (s Store) copy(ctx context.Context, head string) (added int, err error) {
	out, err := s.git(ctx, "-c", "core.quotePath=false", "log", "--reverse", "--topo-order", "--root", "--no-renames", "--name-only", "--abbrev=12",
		"--format=%x1e%H%x1f%h%x1f%aI%x1f%s%x1f%(trailers:key=Caller,valueonly,separator=%x20)%x1f", head, "--", "notes")
	if err != nil {
		return 0, err
	}
	var all []commit
	for i, entry := range strings.Split(string(out), "\x1e")[1:] {
		f := strings.Split(entry, "\x1f")
		if len(f) != 6 {
			return 0, errors.New("the old history cannot be read")
		}
		saved, err := time.Parse(time.RFC3339, f[2])
		if err != nil {
			return 0, err
		}
		c := commit{full: f[0], id: f[1], saved: saved.UTC(), before: strings.TrimPrefix(f[3], "before "), caller: strings.TrimSpace(f[4]), order: i + 1}
		seen := map[string]bool{}
		for _, path := range strings.Fields(f[5]) {
			if p := strings.Split(path, "/"); len(p) == 3 && p[0] == "notes" && !seen[p[1]] {
				seen[p[1]] = true
				c.folders = append(c.folders, p[1])
			}
		}
		all = append(all, c)
	}

	blobs, err := s.openBlobs(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { blobs.close() }()
	have := map[string]map[string]bool{}
	failed := 0
	var folders []string
	for _, c := range all {
		for _, folder := range c.folders {
			if have[folder] == nil {
				have[folder] = map[string]bool{}
				folders = append(folders, folder)
				files, err := s.files(folder)
				if err != nil {
					return added, err
				}
				for _, f := range files {
					// A damaged file is written again.
					if _, _, err := f.read(); err == nil {
						have[folder][f.id] = true
					}
				}
			}
			if have[folder][c.id] {
				continue
			}
			st, err := blobs.state(c.full, folder)
			if err != nil && !errors.Is(err, errDamaged) && ctx.Err() == nil {
				// A broken file in the repository ends git. Go on behind it.
				blobs.close()
				if blobs, err = s.openBlobs(ctx); err == nil {
					err = errDamaged
				}
			}
			if errors.Is(err, errDamaged) {
				failed++
				continue
			}
			if err != nil {
				return added, err
			}
			if err := s.write(folder, c.saved, c.order, newHeader(c.id, noteID(folder), c.saved, c.before, c.caller, st), st.Content, false); err != nil {
				return added, err
			}
			added++
		}
	}
	for _, folder := range folders {
		if err := syncDir(filepath.Join(s.versions(), folder)); err != nil {
			return added, err
		}
	}
	if err := syncDir(s.versions()); err != nil {
		return added, err
	}
	if failed > 0 {
		return added, fmt.Errorf("%d older versions are damaged in the old history and could not be copied; the others are there", failed)
	}
	return added, nil
}

// noteID is the reverse of folder.
func noteID(folder string) string {
	if code, ok := strings.CutPrefix(folder, "hex."); ok {
		if id, err := hex.DecodeString(code); err == nil {
			return string(id)
		}
	}
	return folder
}

// blobs reads many files out of the repository with one git.
type blobs struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	stop context.CancelFunc
}

func (s Store) openBlobs(ctx context.Context) (*blobs, error) {
	ctx, cancel := context.WithTimeout(ctx, importTime)
	b := &blobs{cmd: s.command(ctx, "cat-file", "--batch"), stop: cancel}
	in, err := b.cmd.StdinPipe()
	if err == nil {
		var out io.ReadCloser
		if out, err = b.cmd.StdoutPipe(); err == nil {
			b.in, b.out = in, bufio.NewReader(out)
			err = b.cmd.Start()
		}
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return b, nil
}

func (b *blobs) close() {
	if b == nil {
		return
	}
	_ = b.in.Close()
	b.stop()
	_ = b.cmd.Wait()
}

// get returns one file of a commit. errDamaged means that only this one cannot
// be read.
func (b *blobs) get(name string) ([]byte, error) {
	if _, err := io.WriteString(b.in, name+"\n"); err != nil {
		return nil, err
	}
	line, err := b.out.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("git cannot read the old history: %w", err)
	}
	f := strings.Fields(line)
	if len(f) != 3 || f[1] != "blob" {
		return nil, errDamaged
	}
	size, err := strconv.Atoi(f[2])
	if err != nil {
		return nil, err
	}
	data := make([]byte, size+1) // and a line break
	if _, err := io.ReadFull(b.out, data); err != nil {
		return nil, fmt.Errorf("git cannot read the old history: %w", err)
	}
	return data[:size], nil
}

func (b *blobs) state(commit, folder string) (State, error) {
	var st State
	meta, err := b.get(commit + ":notes/" + folder + "/state.json")
	if err != nil {
		return st, err
	}
	text, err := b.get(commit + ":notes/" + folder + "/note.md")
	if err != nil {
		return st, err
	}
	if json.Unmarshal(meta, &st) != nil {
		return st, errDamaged
	}
	st.Content = string(text)
	return st, nil
}

// command runs git without any setting of the user.
func (s Store) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", s.Dir, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	// Variables such as GIT_DIR would read a history somewhere else.
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C",
		"GIT_OPTIONAL_LOCKS=0", "GIT_CEILING_DIRECTORIES="+filepath.Dir(s.Dir))
	return cmd
}

func (s Store) git(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, importTime)
	defer cancel()
	cmd := s.command(ctx, args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git cannot read the old history: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}
