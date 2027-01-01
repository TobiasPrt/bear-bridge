// Package uitest shows what a terminal would show.
package uitest

import (
	"regexp"
	"strings"
	"testing"
)

var (
	style  = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	cursor = regexp.MustCompile(`\x1b\[\?25[lh]`)
)

// Screen returns the text that is left after all control codes. It fails when
// there is a code that it does not know, or when the cursor stays hidden.
func Screen(t *testing.T, out string) string {
	t.Helper()
	if codes := cursor.FindAllString(out, -1); len(codes) > 0 && codes[len(codes)-1] != "\x1b[?25h" {
		t.Error("the cursor stays hidden")
	}
	out = cursor.ReplaceAllString(style.ReplaceAllString(out, ""), "")
	var lines []string
	for line := range strings.SplitSeq(out, "\n") {
		shown := []rune{}
		for i, part := range strings.Split(line, "\r") {
			part, cleared := strings.CutSuffix(part, "\x1b[K")
			if i > 0 && strings.HasPrefix(part, "\x1b[K") {
				part, shown = strings.TrimPrefix(part, "\x1b[K"), nil
			}
			r := []rune(part)
			if cleared || len(r) >= len(shown) {
				shown = r
			} else {
				copy(shown, r)
			}
		}
		lines = append(lines, string(shown))
	}
	text := strings.Join(lines, "\n")
	if i := strings.IndexByte(text, '\x1b'); i >= 0 {
		t.Errorf("unknown control code: %q", text[i:min(i+10, len(text))])
	}
	return text
}
