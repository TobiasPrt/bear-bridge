package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	repository = "https://github.com/TobiasPrt/bear-bridge"
	formula    = "Formula/bear-bridge.rb"
	changelog  = "CHANGELOG.md"

	whatIsNew    = "## What is new"
	howToUpgrade = "## How to upgrade"
)

// The parts that every release has. They are here and not in the notes, so
// that they are the same everywhere.
const (
	upgrade = "```sh\nbrew update && brew upgrade bear-bridge\nbear-bridge restart\n```"
	install = `## How to install

` + "```sh" + `
brew tap TobiasPrt/bear-bridge ` + repository + `
brew install TobiasPrt/bear-bridge/bear-bridge
bear-bridge setup
` + "```" + `

The [quick start](` + repository + `#quick-start) says what you need and how to create the Cloudflare token.`

	upgradeApp = "**The app:** download `" + appName + "` below, drag Bear Bridge into Applications, in place of an older one, and open it once.\n\n**With Homebrew:**\n\n" + upgrade
	installApp = `## How to install

**The app:** download [` + appName + `](` + repository + `/releases/latest/download/` + appName + `), drag Bear Bridge into Applications and open it. It needs macOS 15 or newer.

**With Homebrew:**

` + "```sh" + `
brew tap TobiasPrt/bear-bridge ` + repository + `
brew install TobiasPrt/bear-bridge/bear-bridge
bear-bridge setup
` + "```" + `

The [quick start](` + repository + `#quick-start) says what you need.`
)

// lastWithoutApp is the last version before the Mac app.
var lastWithoutApp = version{0, 2, 1}

// version is X.Y.Z as numbers, so that 0.10.0 comes after 0.9.0.
type version [3]int

// firstVersion was released before there was a format. Its file is the whole
// text of the release.
var firstVersion = version{0, 1, 0}

func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }
func (v version) tag() string    { return "v" + v.String() }
func (v version) file() string   { return "docs/releases/" + v.tag() + ".md" }

func (v version) compare(w version) int { return slices.Compare(v[:], w[:]) }

var versionNumbers = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

// parseVersion reads X.Y.Z.
func parseVersion(s string) (v version, ok bool) {
	m := versionNumbers.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, v.String() == s // no leading zeros
}

var formulaTag = regexp.MustCompile(`(?m)^\s*url .*\btag: "v([^"]*)"`)

// formulaVersion is the version that Homebrew installs, and so the one to
// release.
func formulaVersion(root string) (version, error) {
	data, err := os.ReadFile(filepath.Join(root, formula))
	if err != nil {
		return version{}, err
	}
	m := formulaTag.FindAllSubmatch(data, -1)
	if len(m) == 1 {
		if v, ok := parseVersion(string(m[0][1])); ok {
			return v, nil
		}
	}
	return version{}, fmt.Errorf(`%s: write the version in the url line, such as tag: "v1.2.3"`, formula)
}

// versions lists the versions with a notes file, oldest first.
func versions(root string) ([]version, error) {
	files, err := filepath.Glob(filepath.Join(root, "docs/releases/*.md"))
	if err != nil {
		return nil, err
	}
	var all []version
	for _, f := range files {
		name := filepath.Base(f)
		v, ok := parseVersion(strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".md"))
		if !ok || filepath.Base(v.file()) != name {
			return nil, fmt.Errorf("docs/releases/%s: name it after its version, such as v1.2.3.md", name)
		}
		all = append(all, v)
	}
	slices.SortFunc(all, version.compare)
	return all, nil
}

// notes is what docs/releases has about one version.
type notes struct {
	version  version
	previous version // the release before it
	title    string
	text     string // all below the title
	news     string // "What is new", with its heading
	upgrade  string // what to do for this release beyond the usual commands
}

// loadNotes reads the notes of a version and checks that they can be rendered.
func loadNotes(root string, v version) (notes, error) {
	n := notes{version: v}
	data, err := os.ReadFile(filepath.Join(root, v.file()))
	if errors.Is(err, os.ErrNotExist) {
		return n, fmt.Errorf("%s is missing. Write it for the release of %s: CONTRIBUTING.md shows the format under \"Releasing\"", v.file(), v)
	}
	if err != nil {
		return n, err
	}
	bad := func(format string, args ...any) (notes, error) {
		return n, fmt.Errorf("%s: %s", v.file(), fmt.Sprintf(format, args...))
	}
	var rest string
	n.title, rest, _ = strings.Cut(strings.TrimSpace(string(data)), "\n")
	headline, ok := strings.CutPrefix(n.title, v.tag()+": ")
	if !ok || strings.TrimSpace(headline) == "" {
		return bad("the first line must be %q", v.tag()+": Headline")
	}
	if n.text = strings.TrimSpace(rest); !strings.HasPrefix(rest, "\n") || n.text == "" {
		return bad("put an empty line and the text below the title")
	}
	if v == firstVersion {
		return n, nil
	}

	all, err := versions(root)
	if err != nil {
		return n, err
	}
	i, _ := slices.BinarySearchFunc(all, v, version.compare)
	if i == 0 {
		return bad("there is no older file in docs/releases to compare with")
	}
	n.previous = all[i-1]

	for i, s := range sections(n.text) {
		heading, body, _ := strings.Cut(s, "\n")
		body = strings.TrimSpace(body)
		switch {
		case i == 0 && heading == whatIsNew && body != "":
			n.news = s
		case i == 1 && heading == howToUpgrade && body != "":
			n.upgrade = body
		default:
			return bad("it may have only %q, and below it %q with text that is special to this release. The usual commands are added when it is published", whatIsNew, howToUpgrade)
		}
	}
	if strings.Contains(n.text, "brew upgrade") || strings.Contains(n.text, "brew install") {
		return bad("leave out the brew commands, they are added when it is published")
	}
	return n, nil
}

// sections cuts a text before each "## " line that is not in a code block.
func sections(text string) []string {
	var all []string
	code := false
	for i, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "```") {
			code = !code
		}
		if i == 0 || strings.HasPrefix(line, "## ") && !code {
			all = append(all, line)
		} else {
			all[len(all)-1] += "\n" + line
		}
	}
	for i := range all {
		all[i] = strings.TrimSpace(all[i])
	}
	return all
}

// body is the text of the release on GitHub.
func (n notes) body() string {
	if n.version == firstVersion {
		return n.text + "\n"
	}
	upgrade, install := upgrade, install
	if n.version.compare(lastWithoutApp) > 0 {
		upgrade, install = upgradeApp, installApp
	}
	parts := []string{n.news, howToUpgrade, upgrade}
	if n.upgrade != "" {
		parts = append(parts, n.upgrade)
	}
	parts = append(parts, install, "**All changes:** "+compareLink(n.previous, n.version))
	return strings.Join(parts, "\n\n") + "\n"
}

// message is the text of the tag.
func (n notes) message() string { return n.title + "\n\n" + n.text + "\n" }

func compareLink(from, to version) string {
	return repository + "/compare/" + from.tag() + "..." + to.tag()
}

// checkBullets wants a list in "What is new" whose points all start with a few
// bold words. The notes of 0.1.1 are older than this rule.
func (n notes) checkBullets() error {
	points := 0
	for line := range strings.Lines(n.news) {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		points++
		if lead, _, ok := strings.Cut(strings.TrimPrefix(line, "- **"), "**"); !strings.HasPrefix(line, "- **") || !ok || lead == "" {
			return fmt.Errorf("%s: start this point with a few bold words, such as \"- **Easier to read.** ...\": %s", n.version.file(), strings.TrimSpace(line))
		}
	}
	if points == 0 {
		return fmt.Errorf("%s: list what is new, in points such as \"- **Easier to read.** ...\"", n.version.file())
	}
	return nil
}

var changelogHeading = regexp.MustCompile(`(?m)^## \[([^\]]*)\](.*)$`)

// checkChangelog wants the version as the newest one in the changelog, with a
// date, a text and a link. "Unreleased" may stand above it.
func checkChangelog(text string, v, previous version) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%s: %s", changelog, fmt.Sprintf(format, args...))
	}
	found := changelogHeading.FindAllStringSubmatchIndex(text, -1)
	if len(found) > 0 && text[found[0][2]:found[0][3]] == "Unreleased" {
		found = found[1:]
	}
	if len(found) == 0 || text[found[0][2]:found[0][3]] != v.String() {
		return bad("the newest version must be %s, as in %s. Rename \"## [Unreleased]\" to \"## [%s] - %s\"", v, formula, v, "YYYY-MM-DD")
	}
	date, ok := strings.CutPrefix(text[found[0][4]:found[0][5]], " - ")
	if _, err := time.Parse(time.DateOnly, date); !ok || err != nil {
		return bad("write the day of the release behind the version: \"## [%s] - YYYY-MM-DD\"", v)
	}
	end := len(text)
	if len(found) > 1 {
		end = found[1][0]
	}
	if !strings.Contains(text[found[0][1]:end], "\n- ") {
		return bad("say what changed in %s", v)
	}
	link := fmt.Sprintf("[%s]: %s", v, compareLink(previous, v))
	if !slices.Contains(strings.Split(text, "\n"), link) {
		return bad("add this line to the links at the end:\n%s", link)
	}
	return nil
}

// check looks at everything that a release of the formula's version needs.
func check(root string) error {
	v, err := formulaVersion(root)
	if err != nil {
		return err
	}
	n, err := loadNotes(root, v)
	if err != nil {
		return err
	}
	text, err := os.ReadFile(filepath.Join(root, changelog))
	if err != nil {
		return err
	}
	all, err := versions(root)
	if err != nil {
		return err
	}
	if newest := slices.MaxFunc(all, version.compare); newest != v {
		err = fmt.Errorf("%s is for a newer version than %s has. Write tag: %q there to release it", newest.file(), formula, newest.tag())
	}
	return cmp.Or(err, n.checkBullets(), checkChangelog(string(text), v, n.previous))
}
