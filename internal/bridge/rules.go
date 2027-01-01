package bridge

import (
	"maps"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type kind int

const (
	read   kind = iota // passed on
	create             // passed on, one at a time
	change             // one at a time, after the note's state was saved
)

type rule struct {
	kind kind
	args []string // what was reviewed; anything else is refused
}

// rules is the allowlist, reviewed against Bear 3.0.8. A tool or an argument
// that a Bear update adds stays off until it is added here.
var rules = map[string]rule{
	"get_note":          {read, []string{"id", "title", "includeContent"}},
	"read_note_content": {read, []string{"id", "title", "address", "offset", "limit"}},
	"read_note_outline": {read, []string{"id", "title", "address"}},
	"list_notes":        {read, []string{"includeContent", "limit", "location", "offset", "sort", "tag"}},
	"search_notes":      {read, []string{"query", "includeContent", "limit", "location", "offset", "sort"}},
	"search_in_note":    {read, []string{"id", "title", "string", "address", "context", "limit"}},
	"list_pins":         {read, []string{"id", "title"}},
	"list_tags":         {read, []string{"id", "title"}},
	"list_attachments":  {read, []string{"id", "title"}},

	"create_note": {create, []string{"title", "content", "tags", "ifNotExists"}},

	"append_to_note": {change, []string{"id", "title", "content", "address", "position"}},
	"overwrite_note": {change, []string{"id", "title", "content", "address", "baseHash"}},
	"edit_note":      {change, []string{"id", "title", "edits", "address"}},
	"add_pins":       {change, []string{"id", "title", "targets"}},
	"remove_pins":    {change, []string{"id", "title", "targets"}},
	"add_tags":       {change, []string{"id", "title", "tags"}},
	"remove_tags":    {change, []string{"id", "title", "tags"}},
	"archive_note":   {change, []string{"id", "title"}},
	"trash_note":     {change, []string{"id", "title"}},
	"restore_note":   {change, []string{"id", "title"}},
}

// off lists what was reviewed and left out on purpose.
var off = map[string]string{
	"rename_tag":              "changes many notes at once",
	"delete_tag":              "changes many notes at once",
	"delete_attachment":       "cannot be undone",
	"add_attachment_from_url": "makes the Mac fetch any address, which can carry note text out",
	"app_open_note":           "acts on the Mac's screen",
	"app_get_selection":       "acts on the Mac's screen",
}

// attachmentArg declares that a change removes attachments. Their bytes are
// not in the history, so no call may carry it.
const attachmentArg = "expectedRemovedAttachments"

// Review compares the tools of the installed Bear with the allowlist, for
// doctor.
func Review(tools []*mcp.Tool) (missing, unknown []string) {
	have := map[string]bool{}
	for _, t := range tools {
		have[t.Name] = true
		r, allowed := rules[t.Name]
		if !allowed {
			if _, known := off[t.Name]; !known {
				unknown = append(unknown, t.Name)
			}
			continue
		}
		for arg := range properties(t) {
			if !slices.Contains(r.args, arg) && arg != attachmentArg {
				unknown = append(unknown, t.Name+"."+arg)
			}
		}
	}
	for name := range rules {
		if !have[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	slices.Sort(unknown)
	return missing, unknown
}

func properties(t *mcp.Tool) map[string]any {
	schema, _ := t.InputSchema.(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	return props
}

// present returns the tool as agents see it: without the arguments that are
// refused and without advice about tools that are off.
func present(t *mcp.Tool) *mcp.Tool {
	r, ok := rules[t.Name]
	schema, isMap := t.InputSchema.(map[string]any)
	if !ok || !isMap || schema["type"] != "object" {
		return nil
	}
	props := map[string]any{}
	for name, p := range properties(t) {
		if slices.Contains(r.args, name) {
			props[name] = p
		}
	}
	schema = maps.Clone(schema)
	schema["properties"] = props
	schema["additionalProperties"] = false

	out := *t
	out.InputSchema = schema
	first, rest, cut := strings.Cut(t.Description, "\n\n")
	out.Description = withoutOffTools(first)
	if r.kind == change {
		out.Description += " The note's state before the change is saved: see note_history and restore_version."
		if _, ok := properties(t)[attachmentArg]; ok {
			out.Description += " A change that would remove an attachment is refused."
		}
	}
	if cut {
		out.Description += "\n\n" + rest
	}
	return &out
}

func withoutOffTools(text string) string {
	sentences := strings.SplitAfter(text, ". ")
	return strings.TrimSpace(strings.Join(slices.DeleteFunc(sentences, func(s string) bool {
		if strings.Contains(s, attachmentArg) || strings.Contains(s, "the replaced content is lost") {
			return true
		}
		for name := range off {
			if strings.Contains(s, name) {
				return true
			}
		}
		return false
	}), ""))
}
