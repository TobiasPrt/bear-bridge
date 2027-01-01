// Package bridge is the safety layer between agents and Bear: it decides what
// passes, saves a note before it changes, and protects the Agent guide.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/bear"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/history"
)

const (
	guideTTL = 10 * time.Second // how soon the owner's edits reach agents
	toolsTTL = 5 * time.Minute
	lockWait = 30 * time.Second
	maxGuide = 16 << 10
)

// Bridge serves one Bear.
type Bridge struct {
	history history.Store
	log     *slog.Logger
	writing chan struct{} // holds one token: writes run one at a time

	mu         sync.Mutex
	guide      string
	guideKey   string
	guideRead  time.Time
	tools      []*mcp.Tool
	toolsKey   string
	toolsRead  time.Time
	defaultDoc string
}

// New returns a Bridge. defaultGuide is sent while there is no guide note.
func New(store history.Store, defaultGuide string, log *slog.Logger) *Bridge {
	return &Bridge{history: store, log: log, writing: make(chan struct{}, 1), defaultDoc: defaultGuide}
}

// caller is who sent a request.
type caller struct {
	kind  string
	agent string
}

func client(c config.Config) bear.Client {
	return bear.Client{Path: c.CLI(), Scope: bear.Scope{Exclude: c.Excluded(), Only: c.OnlyTags}}
}

func key(c config.Config) string {
	return strings.Join([]string{c.CLI(), strings.Join(c.Excluded(), ","), strings.Join(c.OnlyTags, ","), c.GuideNoteID}, "\x00")
}

// Guide returns the text of the guide note, or the built-in text when there is
// no such note among the active ones.
func (b *Bridge) Guide(ctx context.Context, c config.Config) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.guideKey == key(c) && time.Since(b.guideRead) < guideTTL {
		return b.guide
	}
	text, err := b.readGuide(ctx, c)
	var refused *bear.Refused
	switch {
	case err == nil:
	case errors.As(err, &refused), b.guideKey != key(c):
		text = b.defaultDoc
	default: // Bear did not answer: the last text is better than none
		text = b.guide
	}
	b.guide, b.guideKey, b.guideRead = text, key(c), time.Now()
	return text
}

func (b *Bridge) readGuide(ctx context.Context, c config.Config) (string, error) {
	if c.GuideNoteID == "" {
		return b.defaultDoc, nil
	}
	s, err := client(c).Open(ctx)
	if err != nil {
		return "", err
	}
	defer s.Close()
	n, err := s.Get(ctx, c.GuideNoteID, "")
	if err != nil {
		return "", err
	}
	if n.Location != "notes" || strings.TrimSpace(n.Content) == "" {
		return b.defaultDoc, nil
	}
	if len(n.Content) > maxGuide {
		return strings.ToValidUTF8(n.Content[:maxGuide], ""), nil
	}
	return n.Content, nil
}

// bearTools returns Bear's allowed tools as agents see them.
func (b *Bridge) bearTools(ctx context.Context, c config.Config) ([]*mcp.Tool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.toolsKey == key(c) && time.Since(b.toolsRead) < toolsTTL {
		return b.tools, nil
	}
	s, err := client(c).Open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	all, err := s.Tools(ctx)
	if err != nil {
		return nil, err
	}
	var tools []*mcp.Tool
	for _, t := range all {
		if p := present(t); p != nil {
			tools = append(tools, p)
		}
	}
	b.tools, b.toolsKey, b.toolsRead = tools, key(c), time.Now()
	return tools, nil
}

// server builds the MCP server for one request, so that every tool knows who
// is asking and which config applies.
func (b *Bridge) server(ctx context.Context, c config.Config, who caller, instructions, version string) (*mcp.Server, error) {
	tools, err := b.bearTools(ctx, c)
	if err != nil {
		return nil, err
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "bear-bridge", Title: "Bear notes", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	for _, t := range tools {
		s.AddTool(t, b.handler(c, who, t.Name, func(ctx context.Context, args map[string]any) outcome {
			if rules[t.Name].kind == read {
				return b.read(ctx, c, t.Name, args)
			}
			return b.write(ctx, c, who, t.Name, args)
		}))
	}
	s.AddTool(historyTool, b.handler(c, who, historyTool.Name, func(ctx context.Context, args map[string]any) outcome {
		return b.noteHistory(ctx, c, args)
	}))
	s.AddTool(restoreTool, b.handler(c, who, restoreTool.Name, func(ctx context.Context, args map[string]any) outcome {
		return b.restoreVersion(ctx, c, who, args)
	}))
	s.AddReceivingMiddleware(b.guardRequests(who))
	return s, nil
}

// outcome is the answer to a call and what the log says about it.
type outcome struct {
	res    *mcp.CallToolResult
	note   string // the note's id as Bear gave it, or empty
	result string // ok, refused: …, bear: … or failed: …
}

func refuse(note, reason, text string) outcome {
	return outcome{res: errorResult(text), note: note, result: "refused: " + reason}
}

func errorResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// failed turns an error into an answer. Bear's own refusals are passed on.
func failed(note string, err error) outcome {
	var refused *bear.Refused
	if errors.As(err, &refused) {
		return outcome{res: refused.Result, note: note, result: "bear: " + refused.Code}
	}
	if errors.Is(err, bear.ErrUnavailable) {
		return outcome{errorResult("Bear is not available on the Mac right now. Nothing is known to have changed; read the note before you try again."), note, "failed: Bear unavailable"}
	}
	return outcome{errorResult("The bridge could not complete this call. Read the note before you try again."), note, "failed: internal"}
}

func passed(note string, res *mcp.CallToolResult) outcome {
	if res.IsError {
		return outcome{res, note, "bear: " + bear.ErrorCode(res)}
	}
	return outcome{res, note, "ok"}
}

func structured(note string, v any) outcome {
	data, err := json.Marshal(v)
	if err != nil {
		return failed(note, err)
	}
	return outcome{&mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
		StructuredContent: json.RawMessage(data),
	}, note, "ok"}
}

// handler checks the arguments, runs the call and logs it. The log has no note
// text, no title and nothing else that the agent sent, except a note's id.
func (b *Bridge) handler(c config.Config, who caller, tool string, run func(context.Context, map[string]any) outcome) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		// A change that has begun is finished even when the agent hangs up.
		o := b.checked(context.WithoutCancel(ctx), tool, req.Params.Arguments, run)
		note := o.note
		if note == "" {
			note = askedID(req.Params.Arguments)
		}
		b.log.Info("tool", "caller", who.kind, "user_agent", who.agent, "tool", tool, "note", note,
			"result", o.result, "ms", time.Since(start).Milliseconds())
		return o.res, nil
	}
}

var hexID = regexp.MustCompile(`^[0-9A-Fa-f-]{8,80}$`)

// askedID returns the id that the agent sent, for the log. Anything that does
// not look like an id of Bear could be text and is left out.
func askedID(raw json.RawMessage) string {
	var args struct{ ID string }
	if json.Unmarshal(raw, &args) != nil || !hexID.MatchString(args.ID) {
		return "-"
	}
	return args.ID
}

func (b *Bridge) checked(ctx context.Context, tool string, raw json.RawMessage, run func(context.Context, map[string]any) outcome) outcome {
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return refuse("", "arguments", "The arguments are not a JSON object.")
		}
	}
	allowed := rules[tool].args
	switch tool {
	case historyTool.Name:
		allowed = historyArgs
	case restoreTool.Name:
		allowed = restoreArgs
	}
	for name := range args {
		if name == attachmentArg {
			return refuse("", "attachment removal", "Removing attachments is not allowed here, because it cannot be undone. Keep every attachment link in the note, or ask the owner to remove the attachment in Bear.")
		}
		if !slices.Contains(allowed, name) {
			return refuse("", "unknown argument", fmt.Sprintf("Unknown argument. %s takes: %s.", tool, strings.Join(allowed, ", ")))
		}
	}
	// What was checked is what is sent: args is encoded again for Bear.
	return run(ctx, args)
}

func (b *Bridge) read(ctx context.Context, c config.Config, tool string, args map[string]any) outcome {
	s, err := client(c).Open(ctx)
	if err != nil {
		return failed("", err)
	}
	defer s.Close()
	res, err := s.Call(ctx, tool, args)
	if err != nil {
		return failed("", err)
	}
	return passed(noteID(res), res)
}

// noteID takes the note's id out of an answer, for the log.
func noteID(res *mcp.CallToolResult) string {
	m, _ := res.StructuredContent.(map[string]any)
	if meta, ok := m["metadata"].(map[string]any); ok {
		m = meta
	}
	id, _ := m["id"].(string)
	return id
}

// lock waits for its turn to write.
func (b *Bridge) lock(ctx context.Context) (unlock func(), ok bool) {
	select {
	case b.writing <- struct{}{}:
		return func() { <-b.writing }, true
	case <-time.After(lockWait):
	case <-ctx.Done():
	}
	return nil, false
}

func busy() outcome {
	return refuse("", "busy", "Other changes are still running. Nothing was changed; try again in a minute.")
}

func (b *Bridge) write(ctx context.Context, c config.Config, who caller, tool string, args map[string]any) outcome {
	unlock, ok := b.lock(ctx)
	if !ok {
		return busy()
	}
	defer unlock()
	s, err := client(c).Open(ctx)
	if err != nil {
		return failed("", err)
	}
	defer s.Close()

	id := ""
	if rules[tool].kind != create {
		n, refused := b.prepare(ctx, c, s, who, tool, args)
		if refused != nil {
			return *refused
		}
		// From here on the note is named by id only, so that the change goes
		// to the note that was saved.
		delete(args, "title")
		args["id"] = n.ID
		id = n.ID
	}
	res, err := s.Call(ctx, tool, args)
	if err != nil {
		return failed(id, err)
	}
	if id == "" {
		id = noteID(res)
	}
	if rules[tool].kind == create && !res.IsError {
		if o := withholdLocked(id, res); o != nil {
			return *o
		}
	}
	return passed(id, res)
}

// withholdLocked refuses an answer of create_note that shows a locked note:
// with ifNotExists, Bear answers with the note that has the title already. An
// answer that leaves open what it shows is withheld too.
func withholdLocked(id string, res *mcp.CallToolResult) *outcome {
	m, _ := res.StructuredContent.(map[string]any)
	locked, known := m["locked"].(bool)
	content, _ := m["content"].(string)
	var o outcome
	switch {
	case locked:
		o = refuse(id, "locked note", "A locked note already has this title; nothing was created. Use another title.")
	case !known && content == "":
		o = refuse(id, "maybe a locked note", "Bear did not say whether its answer shows a locked note, so the answer is withheld. Use another title.")
	default:
		return nil
	}
	return &o
}

// prepare finds the note of a change, refuses the Agent guide and saves the
// note's state. Without a saved state there is no change.
func (b *Bridge) prepare(ctx context.Context, c config.Config, s *bear.Session, who caller, tool string, args map[string]any) (bear.Note, *outcome) {
	n, bad := find(ctx, s, args)
	if bad != nil {
		return n, bad
	}
	if c.GuideNoteID != "" && strings.EqualFold(n.ID, c.GuideNoteID) {
		o := refuse(n.ID, "agent guide", "This note is the Agent guide. Only the owner can change it, in Bear.")
		return n, &o
	}
	if err := b.history.Save(ctx, n.ID, state(n), tool, who.kind); err != nil {
		b.log.Error("history", "note", n.ID, "error", "the state before the change could not be saved")
		o := refuse(n.ID, "no snapshot", "The note's current state could not be saved, so nothing was changed. The owner can run \"bear-bridge doctor\" on the Mac.")
		return n, &o
	}
	return n, nil
}

// find reads the note that the arguments name. It succeeds only for a note
// that agents may read: visible in the scope and not locked.
func find(ctx context.Context, s *bear.Session, args map[string]any) (bear.Note, *outcome) {
	id, okID := text(args, "id")
	title, okTitle := text(args, "title")
	if !okID || !okTitle || (id == "") == (title == "") {
		o := refuse("", "arguments", "Name the note by either id or title.")
		return bear.Note{}, &o
	}
	n, err := s.Get(ctx, id, title)
	if err != nil {
		o := failed("", err)
		return n, &o
	}
	return n, nil
}

func text(args map[string]any, name string) (string, bool) {
	v, present := args[name]
	if !present || v == nil {
		return "", true
	}
	s, ok := v.(string)
	return s, ok
}

func state(n bear.Note) history.State {
	pins := slices.Clone(n.Pins)
	slices.Sort(pins)
	return history.State{Title: n.Title, Location: n.Location, Pins: pins, Content: n.Content}
}
