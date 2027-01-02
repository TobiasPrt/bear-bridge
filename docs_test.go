package files_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	files "github.com/TobiasPrt/bear-bridge"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/setup"
)

// These tests keep README.md and SECURITY.md in step with the code. They check
// names, lists and numbers that have one source in the code, never wording.

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// part returns the text below a heading, up to the next heading of any level.
func part(t *testing.T, text, heading string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("README.md has no heading %q. If you renamed it, rename it in docs_test.go too", heading)
	}
	if i := regexp.MustCompile(`(?m)^#+ `).FindStringIndex(rest); i != nil {
		rest = rest[:i[0]]
	}
	return rest
}

var codeSpan = regexp.MustCompile("`([^`\n]+)`")

// spans returns what is written as code in a text.
func spans(text string) []string {
	var all []string
	for _, m := range codeSpan.FindAllStringSubmatch(text, -1) {
		all = append(all, m[1])
	}
	return all
}

// rows returns the tables of a text, as cells, without their heads.
func rows(text string) [][]string {
	var all [][]string
	head := true
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		switch {
		case !strings.HasPrefix(line, "|"):
			head = true
		case strings.HasPrefix(line, "| ---"):
			head = false
		case !head:
			var cells []string
			for _, c := range strings.Split(strings.Trim(line, "|"), "|") {
				cells = append(cells, strings.TrimSpace(c))
			}
			all = append(all, cells)
		}
	}
	return all
}

// same compares two lists without their order and says what to do.
func same(t *testing.T, what, where string, code, docs []string) {
	t.Helper()
	for _, s := range code {
		if !slices.Contains(docs, s) {
			t.Errorf("%s: add the %s %q, the code has it", where, what, s)
		}
	}
	for _, s := range docs {
		if !slices.Contains(code, s) {
			t.Errorf("%s: remove the %s %q, the code does not have it", where, what, s)
		}
	}
}

// commands reads cmd/bear-bridge/main.go: the commands that run knows, and
// those that the help shows to users and for the background jobs.
func commands(t *testing.T) (known, shown, internal []string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "cmd/bear-bridge/main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	str := func(e ast.Expr) string {
		if l, ok := e.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, _ := strconv.Unquote(l.Value)
			return s
		}
		return ""
	}
	section := ""
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			f, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || len(n.Args) == 0 {
				break
			}
			switch text := str(n.Args[0]); f.Sel.Name {
			case "Section":
				section = text
			case "Command":
				// "bear-bridge token add [name]" is the command "token add".
				text, _, _ = strings.Cut(strings.TrimPrefix(text, "bear-bridge "), " <")
				if name, option, ok := strings.Cut(text, " ["); ok {
					text = name
					if option = strings.TrimSuffix(option, "]"); strings.HasPrefix(option, "--") {
						shown = append(shown, name+" "+option)
					}
				}
				if section == "Used by the background jobs" {
					internal = append(internal, text)
				} else {
					shown = append(shown, text)
				}
			}
		case *ast.SwitchStmt:
			if tag, ok := n.Tag.(*ast.Ident); !ok || tag.Name != "command" {
				break
			}
			for _, c := range n.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					known = append(known, str(e))
				}
			}
		}
		return true
	})
	if len(known) < 5 || len(shown) < 5 || len(internal) == 0 {
		t.Fatalf("docs_test.go does not understand cmd/bear-bridge/main.go any more: %q %q %q", known, shown, internal)
	}
	return known, shown, internal
}

func TestReadmeHasEveryCommand(t *testing.T) {
	known, shown, internal := commands(t)
	for _, c := range known {
		if c != "help" && c != "--version" && !slices.Contains(shown, c) && !slices.Contains(internal, c) {
			t.Errorf(`cmd/bear-bridge/main.go: add the command "bear-bridge %s" to usage, so that "bear-bridge help" shows it`, c)
		}
	}

	// What the README tells people to type: lines in code blocks, and code in
	// the text.
	var typed []string
	code := false
	for line := range strings.Lines(read(t, "README.md")) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") {
			code = !code
			continue
		}
		list := spans(line)
		if code {
			list = []string{line}
		}
		for _, s := range list {
			if s, ok := strings.CutPrefix(s, "bear-bridge "); ok {
				typed = append(typed, s)
			} else if strings.HasPrefix(s, "--") {
				typed = append(typed, s)
			}
		}
	}
	has := func(c string) bool {
		return slices.ContainsFunc(typed, func(s string) bool { return s == c || strings.HasPrefix(s, c+" ") })
	}
	for _, c := range shown {
		if !has(c) {
			t.Errorf("README.md: explain %q, which \"bear-bridge help\" shows", c)
		}
	}
	for _, s := range typed {
		known := append(slices.Clone(known), "token", "--dir")
		if !slices.ContainsFunc(known, func(c string) bool { return s == c || strings.HasPrefix(s, c+" ") }) {
			t.Errorf("README.md: bear-bridge has no command %q", s)
		}
	}
}

func TestReadmeHasEveryConfigKey(t *testing.T) {
	var keys []string
	for f := range reflect.TypeFor[config.Config]().Fields() {
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		keys = append(keys, key)
	}
	var documented []string
	for _, r := range rows(part(t, read(t, "README.md"), "### Hide notes")) {
		documented = append(documented, spans(r[0])...)
	}
	same(t, "key", `README.md, "Everything in config.json"`, keys, documented)
}

func TestReadmeHasEverySignInAddress(t *testing.T) {
	var documented []string
	for _, r := range rows(part(t, read(t, "README.md"), "### Which apps may sign in")) {
		documented = append(documented, spans(r[1])...)
	}
	same(t, "address", `README.md, "Which apps may sign in"`, cloudflare.RedirectURIs, documented)
}

func TestReadmeHasEveryPermission(t *testing.T) {
	readme := read(t, "README.md")
	for heading, want := range map[string][]string{
		"### 3. Set it up":              setup.SetupPermissions,
		"### Bots that run without you": setup.TokenPermissions,
	} {
		var documented []string
		for _, r := range rows(part(t, readme, heading)) {
			documented = append(documented, strings.Join(r[:3], " · "))
		}
		same(t, "permission", "README.md, "+strings.TrimLeft(heading, "# "), want, documented)
	}
}

func TestReadmeHasTheRightNumbers(t *testing.T) {
	readme := read(t, "README.md")
	for _, addr := range []string{config.DefaultListen, config.DefaultMetrics} {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(part(t, readme, "## Problems"), port) {
			t.Errorf("README.md, \"Another program uses the same port\": name the port %s", port)
		}
	}
	for _, days := range []int{setup.DefaultSessionDays, setup.MaxSessionDays} {
		if !regexp.MustCompile(`\b` + strconv.Itoa(days) + `\b`).MatchString(part(t, readme, "### 3. Set it up")) {
			t.Errorf("README.md, \"Days until you have to sign in again\": name the number %d", days)
		}
	}
	m := regexp.MustCompile(`(?m)^go (\d+\.\d+)`).FindStringSubmatch(read(t, "go.mod"))
	if badge := "badge/Go-" + m[1] + "-"; !strings.Contains(readme, badge) || !strings.Contains(readme, `alt="Go `+m[1]+`"`) {
		t.Errorf("README.md: the badge at the top must say Go %s, as go.mod does", m[1])
	}
	if !slices.Contains(spans(readme), "#"+config.PrivateTag) {
		t.Errorf("README.md: say that the tag #%s hides a note", config.PrivateTag)
	}
}

// Whoever removes bear-bridge must not keep a background job.
func TestReadmeRemovesEveryJob(t *testing.T) {
	plists, err := files.Deploy.ReadDir("deploy")
	if err != nil {
		t.Fatal(err)
	}
	var jobs []string
	for _, p := range plists {
		jobs = append(jobs, strings.TrimSuffix(p.Name(), ".plist"))
	}
	m := regexp.MustCompile(`(?m)^for job in (.*); do$`).FindStringSubmatch(read(t, "README.md"))
	if m == nil {
		t.Fatal(`README.md, "How do I remove bear-bridge?": the line "for job in ...; do" is missing`)
	}
	same(t, "job", `README.md, "How do I remove bear-bridge?"`, jobs, strings.Fields(m[1]))
}

// SECURITY.md says what is stored where.
func TestSecurityHasEveryFile(t *testing.T) {
	text := read(t, "SECURITY.md")
	stored := spans(text)
	dir := reflect.ValueOf(config.Dir("/dir"))
	found := 0
	for i := range dir.NumMethod() {
		path, ok := dir.Method(i).Interface().(func() string)
		if !ok {
			continue
		}
		found++
		name := filepath.Base(path())
		if !slices.Contains(stored, name) && !slices.Contains(stored, name+"/") {
			t.Errorf("SECURITY.md, \"What is stored where\": add `%s`", name)
		}
	}
	if found < 5 {
		t.Errorf("found only %d files of config.Dir", found)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	folder, err := config.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"README.md", "SECURITY.md"} {
		if name := "~" + strings.TrimPrefix(string(folder), home); !strings.Contains(read(t, file), name) {
			t.Errorf("%s: name the folder %s", file, name)
		}
	}
}

// docs/json.md lists what a program can get.
func TestJSONPageHasEveryID(t *testing.T) {
	page := spans(read(t, "docs/json.md"))
	list, err := filepath.Glob("internal/setup/*.go")
	if err != nil {
		t.Fatal(err)
	}
	// The first argument of these functions is an id.
	calls := regexp.MustCompile(`(?:\b(?:e|r)\.(?:done|warn|fail|tell|waiting|check|result|open)\(|\.checkJob\(ctx, |\.pause\(ctx, |\bID: )"([a-z_]+)"`)
	found := 0
	for _, path := range list {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		for _, m := range calls.FindAllStringSubmatch(read(t, path), -1) {
			found++
			if strings.HasSuffix(m[1], "_") || slices.Contains([]string{"domain", "word"}, m[1]) {
				continue // the start of an id, or a question for the terminal only
			}
			if !slices.Contains(page, m[1]) {
				t.Errorf("docs/json.md: add the id `%s` of %s", m[1], path)
			}
		}
	}
	if found < 50 {
		t.Errorf("docs_test.go does not understand internal/setup any more: %d ids", found)
	}
}

// The app shows the assistants of the README, needs the same macOS as the README
// says, and belongs to its background jobs.
func TestAppAndReadmeAgree(t *testing.T) {
	type assistant struct {
		Name, Guide, First string
		Tested, Cannot     bool
	}
	var inApp []assistant
	if err := json.Unmarshal([]byte(read(t, "app/Resources/assistants.json")), &inApp); err != nil {
		t.Fatal(err)
	}
	readme := read(t, "README.md")
	link := regexp.MustCompile(`\]\(([^)]+)\)`)
	var inReadme []assistant
	for _, row := range rows(part(t, readme, "## Connect Claude, ChatGPT, Gemini or Grok to Bear")) {
		if len(row) != 3 || !strings.Contains(row[1], "](https://") {
			continue
		}
		links := link.FindAllStringSubmatch(row[1], -1)
		a := assistant{Name: row[0], Guide: links[0][1], Tested: row[2] == "✅", Cannot: row[2] == "Cannot connect yet"}
		if len(links) > 1 {
			a.First = "https://github.com/TobiasPrt/bear-bridge" + links[1][1]
		}
		inReadme = append(inReadme, a)
	}
	if len(inReadme) < 5 || !slices.Equal(inApp, inReadme) {
		t.Errorf("app/Resources/assistants.json and the table in the README differ:\n%+v\n%+v", inApp, inReadme)
	}

	plist := read(t, "app/Resources/Info.plist")
	if !strings.Contains(plist, "<string>"+setup.AppID+"</string>") {
		t.Errorf("app/Resources/Info.plist: the identifier is not %s", setup.AppID)
	}
	minimum := regexp.MustCompile(`(?m)^minimum=(\d+)\.0 `).FindStringSubmatch(read(t, "app/build.sh"))
	if minimum == nil {
		t.Fatal("docs_test.go does not understand app/build.sh any more")
	}
	for path, text := range map[string]string{
		"README.md":                "macOS " + minimum[1] + " or newer",
		"app/Package.swift":        `.macOS("` + minimum[1] + `.0")`,
		"app/Resources/Info.plist": "<key>LSMinimumSystemVersion</key>\n\t<string>" + minimum[1] + ".0</string>",
	} {
		if !strings.Contains(read(t, path), text) {
			t.Errorf("%s: the app needs macOS %s, as in app/build.sh", path, minimum[1])
		}
	}
}
