package bridge

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/bear"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
)

// Bear shows the metadata of a locked note and refuses only its text. Agents
// get neither: for them a locked note is a note that does not exist.

const pageSize = 1000

// unseen is the one answer for a note that does not exist and for a locked
// one, so that an agent cannot tell them apart. result is for the log.
func unseen(note, result string) outcome {
	return outcome{res: codedError("note_not_found", "There is no note with this id or title that you may read. A note in the trash or archive must be named by id."),
		note: note, result: result}
}

// codedError is a refusal in Bear's own form.
func codedError(code, text string) *mcp.CallToolResult {
	return errorResult(`{"error":{"code":"` + code + `","message":"` + text + `"}}`)
}

// lockedCode says whether Bear refused because of a lock. Its text can name the
// note and is not passed on. ("blocked", as in attachment_removal_blocked, is
// something else.)
func lockedCode(code string) bool {
	return strings.HasPrefix(code, "lock") || strings.Contains(code, "_lock")
}

// unfound turns an error of looking a note up into an answer, without Bear's
// own text: it can have the id or title of a note that the agent may not see.
func unfound(err error) outcome {
	var refused *bear.Refused
	switch {
	case errors.Is(err, bear.ErrLocked):
		return unseen("", "refused: locked note")
	case !errors.As(err, &refused):
		return failed("", err)
	case refused.Code == "out_of_scope":
		return outcome{res: codedError(refused.Code, "The owner hides this note from agents."), result: "bear: " + refused.Code}
	}
	return unseen("", "bear: "+refused.Code)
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
	var refused *bear.Refused
	if errors.As(err, &refused) && refused.Code == "title_ambiguous" {
		// Bear counts locked notes too. Only the others matter here.
		var o *outcome
		if id, o = openTitle(ctx, s, title); o != nil {
			return n, o
		}
		n, err = s.Get(ctx, id, "")
	}
	if err != nil {
		o := unfound(err)
		return n, &o
	}
	return n, nil
}

// openTitle returns the id of the only note with a title that is not locked.
func openTitle(ctx context.Context, s *bear.Session, title string) (string, *outcome) {
	l, bad := open(ctx, s, "list_notes", map[string]any{})
	if bad != nil {
		return "", bad
	}
	id := ""
	for _, e := range l.entries {
		m := metadata(e)
		if t, _ := m["title"].(string); !strings.EqualFold(t, title) {
			continue
		}
		if id != "" {
			return "", &outcome{res: codedError("title_ambiguous", "Several notes have this title. Use the note ID."), result: "bear: title_ambiguous"}
		}
		id, _ = m["id"].(string)
	}
	if id == "" {
		o := unseen("", "refused: locked note")
		return "", &o
	}
	return id, nil
}

// readNote answers a read tool about one note.
func readNote(ctx context.Context, s *bear.Session, tool string, args map[string]any) outcome {
	n, bad := find(ctx, s, args)
	if bad != nil {
		return *bad
	}
	delete(args, "title")
	args["id"] = n.ID
	res, err := s.Call(ctx, tool, args)
	if err != nil {
		return failed(n.ID, err)
	}
	return passed(n.ID, res)
}

// unknownAnswer withholds an answer of Bear that could show anything.
func unknownAnswer() outcome {
	return refuse("", "unknown answer", "Bear's answer has an unknown form and is withheld. The owner can run \"bear-bridge doctor\" on the Mac.")
}

// namesNote says whether the arguments name a note. list_tags and list_pins
// also work without one.
func namesNote(args map[string]any) bool {
	id, okID := text(args, "id")
	title, okTitle := text(args, "title")
	return !okID || !okTitle || id != "" || title != ""
}

// metadata returns the description of a note inside an entry. Bear 3.0.8 has
// four forms: the description itself, {metadata, content},
// {metadata, matchCount} and {note: {metadata, content}, matchCount}.
func metadata(entry any) map[string]any {
	m, _ := entry.(map[string]any)
	if note, ok := m["note"].(map[string]any); ok {
		m = note
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		m = meta
	}
	return m
}

// isOpen is true only for an entry that says that its note is not locked.
func isOpen(entry any) bool {
	locked, known := metadata(entry)["locked"].(bool)
	return known && !locked
}

// listing is every note that a list or search finds, without the locked ones.
type listing struct {
	entries []any
	scope   any
}

// open reads the whole result of list_notes or search_notes, without note
// texts. Anything in the answer that it does not know is left out.
func open(ctx context.Context, s *bear.Session, tool string, args map[string]any) (listing, *outcome) {
	var l listing
	query := map[string]any{}
	for k, v := range args {
		if k != "limit" && k != "offset" && k != "includeContent" {
			query[k] = v
		}
	}
	query["limit"] = pageSize
	for seen := 0; ; {
		query["offset"] = seen
		res, err := s.Call(ctx, tool, query)
		if err != nil {
			o := failed("", err)
			return l, &o
		}
		if res.IsError {
			o := passed("", res)
			return l, &o
		}
		answer, _ := res.StructuredContent.(map[string]any)
		page, ok := answer[map[string]string{"list_notes": "metadata", "search_notes": "results"}[tool]].([]any)
		if !ok {
			o := unknownAnswer()
			return l, &o
		}
		for _, e := range page {
			if isOpen(e) {
				l.entries = append(l.entries, e)
			}
		}
		l.scope = answer["scope"]
		seen += len(page)
		total, err := strconv.Atoi(fmt.Sprint(answer["total"])) // a json.Number or float64
		if len(page) == 0 || err == nil && seen >= total {
			return l, nil
		}
	}
}

// listNotes answers list_notes and search_notes. It counts and pages by itself:
// with Bear's pages, a gap or the total would show that a locked note matches.
func listNotes(ctx context.Context, s *bear.Session, tool string, args map[string]any) outcome {
	limit, okLimit := count(args, "limit", math.MaxInt32)
	offset, okOffset := count(args, "offset", 0)
	content, okContent := args["includeContent"].(bool)
	if !okLimit || !okOffset || !okContent && args["includeContent"] != nil {
		return refuse("", "arguments", "limit and offset must be whole numbers from 0, and includeContent true or false.")
	}
	l, bad := open(ctx, s, tool, args)
	if bad != nil {
		return *bad
	}
	total := len(l.entries)
	page := l.entries[min(offset, total):]
	page = page[:min(limit, len(page))]

	key := map[string]string{"list_notes": "metadata", "search_notes": "results"}[tool]
	if content {
		key = map[string]string{"list_notes": "notes", "search_notes": "resultsWithContent"}[tool]
		withText := []any{}
		for _, e := range page {
			meta := metadata(e)
			id, _ := meta["id"].(string)
			n, err := s.Get(ctx, id, "")
			if errors.Is(err, bear.ErrUnavailable) {
				return failed("", err)
			}
			if err != nil { // locked, hidden or deleted since it was listed
				total--
				continue
			}
			note := map[string]any{"metadata": meta, "content": n.Content}
			if tool == "search_notes" {
				note = map[string]any{"note": note, "matchCount": e.(map[string]any)["matchCount"]}
			}
			withText = append(withText, note)
		}
		page = withText
	}
	if page == nil {
		page = []any{}
	}
	answer := map[string]any{key: page, "total": total}
	if l.scope != nil {
		answer["scope"] = l.scope
	}
	return structured("", answer)
}

// listUsed answers list_tags and list_pins without a note. Of Bear's answer it
// keeps only what a note uses that the agent may read: Bear also names the tags
// and pins of locked notes, and the pins of notes outside the scope.
func listUsed(ctx context.Context, s *bear.Session, tool string, args map[string]any) outcome {
	res, err := s.Call(ctx, tool, args)
	if err != nil {
		return failed("", err)
	}
	if res.IsError {
		return passed("", res)
	}
	field := strings.TrimPrefix(tool, "list_") // the same in this answer and in a note's metadata
	answer, _ := res.StructuredContent.(map[string]any)
	all, ok := answer[field].([]any)
	if !ok {
		return unknownAnswer()
	}

	// Bear 3.0.8 looks at the archive and the trash too, except for tags when no
	// scope is set. Then a tag that an open note has only there is in the answer
	// because of another note, which can be a locked one.
	where := "all"
	if answer["scope"] == nil && tool == "list_tags" {
		where = "notes"
	}
	l, bad := open(ctx, s, "list_notes", map[string]any{"location": where})
	if bad != nil {
		return *bad
	}
	used := map[string]bool{}
	for _, e := range l.entries {
		names, _ := metadata(e)[field].([]any) // tags come with their parents: a/b and a
		for _, v := range names {
			if name, ok := v.(string); ok {
				used[name] = true
			}
		}
	}
	kept := []any{}
	for _, v := range all {
		if name, ok := v.(string); ok && used[name] {
			kept = append(kept, name)
		}
	}
	out := map[string]any{field: kept}
	if answer["scope"] != nil {
		out["scope"] = answer["scope"]
	}
	return structured("", out)
}

// count reads an optional whole number from 0.
func count(args map[string]any, name string, preset int) (int, bool) {
	v := args[name]
	if v == nil {
		return preset, true
	}
	f, ok := v.(float64)
	if !ok || f < 0 || f != math.Trunc(f) {
		return 0, false
	}
	return int(min(f, math.MaxInt32)), true
}

// read answers every read tool.
func (b *Bridge) read(ctx context.Context, c config.Config, tool string, args map[string]any) outcome {
	s, err := client(c).Open(ctx)
	if err != nil {
		return failed("", err)
	}
	defer s.Close()
	switch {
	case tool == "list_notes" || tool == "search_notes":
		return listNotes(ctx, s, tool, args)
	case (tool == "list_tags" || tool == "list_pins") && !namesNote(args):
		return listUsed(ctx, s, tool, args)
	}
	return readNote(ctx, s, tool, args)
}
