package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/bear"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/history"
)

var (
	historyArgs = []string{"id", "title", "version", "limit"}
	restoreArgs = []string{"id", "version"}

	no, yes = false, true

	historyTool = &mcp.Tool{
		Name:  "note_history",
		Title: "Note History",
		Description: "List the saved versions of a note, newest first. A version is the note's state right before a change made through this server; " +
			"\"before\" names that change. Edits made in Bear itself have no version of their own. " +
			"Pass version to read the text of one version. A note in the trash or archive must be named by id.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &no},
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
			"id":{"type":"string","description":"Note ID. Mutually exclusive with title."},
			"title":{"type":"string","description":"Case-insensitive note title. Mutually exclusive with id."},
			"version":{"type":"string","description":"Return the text of this version instead of the list."},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"Maximum number of versions to list. Defaults to 20."}}}`),
	}
	restoreTool = &mcp.Tool{
		Name:  "restore_version",
		Title: "Restore Version",
		Description: "Bring a note back to a version from note_history: its text, its place (active, archive or trash) and its pins. " +
			"The state before the restore is saved too, so a restore can be undone. " +
			"Refused when it would remove an attachment that was added later.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id","version"],"properties":{
			"id":{"type":"string","description":"Note ID."},
			"version":{"type":"string","description":"Version from note_history."}}}`),
	}
)

func noVersion(note string) outcome {
	return refuse(note, "no such version", "This note has no such version. Call note_history for the list.")
}

// noteHistory answers only for a note that the agent may read right now. A
// note that was tagged #private or locked later keeps its history to itself.
func (b *Bridge) noteHistory(ctx context.Context, c config.Config, args map[string]any) outcome {
	version, ok := text(args, "version")
	limit := 20
	if v, present := args["limit"]; present {
		f, isNumber := v.(float64)
		ok = ok && isNumber && f >= 1 && f <= 100
		limit = int(f)
	}
	if !ok {
		return refuse("", "arguments", "version must be text and limit a number from 1 to 100.")
	}
	s, err := client(c).Open(ctx)
	if err != nil {
		return failed("", err)
	}
	defer s.Close()
	n, bad := find(ctx, s, args)
	if bad != nil {
		return *bad
	}
	if version != "" {
		st, err := b.history.Load(ctx, n.ID, version)
		if errors.Is(err, history.ErrNoVersion) {
			return noVersion(n.ID)
		}
		if err != nil {
			return failed(n.ID, err)
		}
		return structured(n.ID, map[string]any{"id": n.ID, "version": version, "title": st.Title,
			"location": st.Location, "pins": st.Pins, "content": st.Content})
	}
	versions, err := b.history.List(ctx, n.ID, limit)
	if err != nil {
		return failed(n.ID, err)
	}
	return structured(n.ID, map[string]any{"id": n.ID, "versions": versions})
}

func (b *Bridge) restoreVersion(ctx context.Context, c config.Config, who caller, args map[string]any) outcome {
	version, ok := text(args, "version")
	if !ok || version == "" {
		return refuse("", "arguments", "version is missing. Call note_history for the list.")
	}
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

	n, bad := b.prepare(ctx, c, s, who, restoreTool.Name, map[string]any{"id": args["id"]})
	if bad != nil {
		return *bad
	}
	want, err := b.history.Load(ctx, n.ID, version)
	if errors.Is(err, history.ErrNoVersion) {
		return noVersion(n.ID)
	}
	if err != nil {
		return failed(n.ID, err)
	}
	if err := bringBack(ctx, s, n, want); err != nil {
		if errors.Is(err, errChanged) {
			return refuse(n.ID, "changed meanwhile", "The note changed at this moment. Nothing was restored; try again.")
		}
		return failed(n.ID, err)
	}

	now, err := s.Get(ctx, n.ID, "")
	if err != nil {
		return failed(n.ID, err)
	}
	got := state(now)
	return structured(n.ID, map[string]any{"id": n.ID, "version": version, "title": got.Title, "location": got.Location,
		"exact": got.Content == want.Content && got.Location == want.Location && slices.Equal(got.Pins, want.Pins)})
}

var errChanged = errors.New("the note changed after it was saved")

// bringBack changes only what differs. The text goes first: it is the part
// that Bear can refuse, and then nothing has changed yet.
func bringBack(ctx context.Context, s *bear.Session, n bear.Note, want history.State) error {
	if n.Content != want.Content {
		hash, content, err := s.Hash(ctx, n.ID)
		if err != nil {
			return err
		}
		if content != n.Content {
			return errChanged
		}
		if err := s.Do(ctx, "overwrite_note", map[string]any{"id": n.ID, "content": want.Content, "baseHash": hash}, nil); err != nil {
			return err
		}
	}
	have := state(n).Pins
	if add := missingFrom(have, want.Pins); len(add) > 0 {
		if err := s.Do(ctx, "add_pins", map[string]any{"id": n.ID, "targets": add}, nil); err != nil {
			return err
		}
	}
	if remove := missingFrom(want.Pins, have); len(remove) > 0 {
		if err := s.Do(ctx, "remove_pins", map[string]any{"id": n.ID, "targets": remove}, nil); err != nil {
			return err
		}
	}
	if n.Location != want.Location {
		tool := map[string]string{"notes": "restore_note", "trash": "trash_note", "archive": "archive_note"}[want.Location]
		return s.Do(ctx, tool, map[string]any{"id": n.ID}, nil)
	}
	return nil
}

func missingFrom(have, want []string) []string {
	var out []string
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}
