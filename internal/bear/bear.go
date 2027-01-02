// Package bear talks to Bear through the MCP server inside bearcli.
package bear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// callTimeout ends a bearcli that hangs.
const callTimeout = 30 * time.Second

// ErrUnavailable means that bearcli did not start, stopped answering or refuses
// everything because of the app lock.
var ErrUnavailable = errors.New("Bear is not available on the Mac")

// ErrLocked means that the note is locked, or that Bear did not say.
var ErrLocked = errors.New("the note is locked")

// ErrAppLock means that Bear's app lock is switched on. bearcli then refuses
// everything, even while Bear is unlocked.
var ErrAppLock = errors.New("Bear's app lock is on")

const codeAppLock = "app_lock_enabled"

// unavailable explains why bearcli did not answer. Only the app lock is told
// from the rest, by its code or its sentence. Everything else stays as it is.
func unavailable(err error, stderr string) error {
	said := err.Error() + "\n" + stderr
	if strings.Contains(said, codeAppLock) || strings.Contains(said, "app lock is enabled") {
		return fmt.Errorf("%w: %w", ErrUnavailable, ErrAppLock)
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

// Scope is the tag filter that bearcli enforces on every read and write.
type Scope struct{ Exclude, Only []string }

// Client starts a bearcli for each piece of work. That takes about 40 ms, and
// it means that a Bear update or a stuck process needs no handling.
type Client struct {
	Path  string
	Scope Scope
}

func (c Client) args() []string {
	args := []string{"mcp-server"}
	if len(c.Scope.Exclude) > 0 {
		args = append(args, "--exclude-tags="+strings.Join(c.Scope.Exclude, ","))
	}
	if len(c.Scope.Only) > 0 {
		args = append(args, "--only-tags="+strings.Join(c.Scope.Only, ","))
	}
	return args
}

// Session is one running bearcli.
type Session struct{ s *mcp.ClientSession }

// Open starts bearcli. The caller closes the session.
func (c Client) Open(ctx context.Context) (*Session, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "bear-bridge", Version: "1"}, nil)
	cmd := exec.Command(c.Path, c.args()...)
	var stderr tail
	cmd.Stderr = &stderr
	s, err := client.Connect(ctx, &mcp.CommandTransport{
		Command:           cmd,
		TerminateDuration: time.Second,
		MaxLineLength:     -1, // lists with note text can be large
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		return nil, unavailable(err, stderr.String())
	}
	return &Session{s}, nil
}

// A tail keeps the end of what bearcli says while it runs.
type tail struct {
	mu   sync.Mutex
	text []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text = append(t.text, p...)
	t.text = bytes.Clone(t.text[max(0, len(t.text)-4096):])
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.text)
}

// Close ends bearcli.
func (s *Session) Close() { _ = s.s.Close() }

// Tools lists what this version of Bear offers.
func (s *Session) Tools(ctx context.Context) ([]*mcp.Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var tools []*mcp.Tool
	for t, err := range s.s.Tools(ctx, nil) {
		if err != nil {
			return nil, unavailable(err, "")
		}
		tools = append(tools, t)
	}
	return tools, nil
}

// Call runs one tool. A refusal by Bear is a result, not an error, except for
// the app lock: that says nothing about the call or its note.
func (s *Session) Call(ctx context.Context, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := s.s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if res.IsError && ErrorCode(res) == codeAppLock {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, ErrAppLock)
	}
	return res, nil
}

// Refused is an answer of Bear that says no.
type Refused struct {
	Code   string // such as note_not_found or out_of_scope
	Result *mcp.CallToolResult
}

func (r *Refused) Error() string { return "Bear refused: " + r.Code }

// ErrorCode returns Bear's error code of a failed result. Only the code may go
// to a log: the message can quote a title.
func ErrorCode(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		text, ok := c.(*mcp.TextContent)
		if !ok {
			continue
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(text.Text), &body) == nil && isCode(body.Error.Code) {
			return body.Error.Code
		}
	}
	return "error"
}

func isCode(s string) bool {
	return s != "" && len(s) <= 40 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz_") == ""
}

// Do runs one tool and decodes its structured answer into out, if not nil.
func (s *Session) Do(ctx context.Context, tool string, args map[string]any, out any) error {
	res, err := s.Call(ctx, tool, args)
	if err != nil {
		return err
	}
	if res.IsError {
		return &Refused{Code: ErrorCode(res), Result: res}
	}
	if out == nil {
		return nil
	}
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("unexpected answer from Bear to %s", tool)
	}
	return nil
}

// Note is a note as Bear shows it.
type Note struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Location string   `json:"location"` // notes, trash or archive
	Pins     []string `json:"pins"`
	Content  string   `json:"-"`
}

// Get reads a note with its text, by id or by title. It fails for a note that
// is locked or outside the scope. It asks without the text first: for a locked
// note Bear answers that with the lock, and the code of its refusal is unknown.
func (s *Session) Get(ctx context.Context, id, title string) (Note, error) {
	args := map[string]any{}
	if id != "" {
		args["id"] = id
	}
	if title != "" {
		args["title"] = title
	}
	type answer struct {
		Metadata struct {
			Note
			Locked *bool `json:"locked"`
		} `json:"metadata"`
		Content *string `json:"content"`
	}
	var out answer
	for _, withText := range []bool{false, true} {
		if withText {
			args = map[string]any{"id": out.Metadata.ID, "includeContent": true}
		}
		out = answer{}
		if err := s.Do(ctx, "get_note", args, &out); err != nil {
			return Note{}, err
		}
		if out.Metadata.Locked == nil || *out.Metadata.Locked {
			return Note{}, ErrLocked
		}
	}
	n := out.Metadata.Note
	if n.ID == "" || out.Content == nil || !slices.Contains([]string{"notes", "trash", "archive"}, n.Location) {
		return Note{}, errors.New("Bear did not return the whole note")
	}
	n.Content = *out.Content
	return n, nil
}

// Hash returns the receipt that overwrite_note asks for, and the text it
// belongs to.
func (s *Session) Hash(ctx context.Context, id string) (hash, content string, err error) {
	var out struct{ Hash, Content string }
	if err := s.Do(ctx, "read_note_content", map[string]any{"id": id}, &out); err != nil {
		return "", "", err
	}
	if out.Hash == "" {
		return "", "", errors.New("Bear returned no hash")
	}
	return out.Hash, out.Content, nil
}
