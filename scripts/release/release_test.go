package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const top = "../.." // the top folder of this repository

// TestReadyToRelease checks the files of this repository. It fails when the
// formula has a version without everything that its release needs.
func TestReadyToRelease(t *testing.T) {
	if err := check(top); err != nil {
		t.Error(err)
	}
	all, err := versions(top)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range all {
		if _, err := loadNotes(top, v); err != nil {
			t.Error(err)
		}
	}
}

// The text of 0.2.0 was written by hand on GitHub and is the model for all
// that follow.
func TestTextOfARelease(t *testing.T) {
	want, err := os.ReadFile("testdata/v0.2.0.md")
	if err != nil {
		t.Fatal(err)
	}
	n, err := loadNotes(top, version{0, 2, 0})
	if err != nil {
		t.Fatal(err)
	}
	if got := n.body(); got != string(want) {
		t.Errorf("got:\n%s", got)
	}
}

func TestVersionsAreNumbers(t *testing.T) {
	a, _ := parseVersion("0.9.0")
	b, _ := parseVersion("0.10.0")
	if a.compare(b) >= 0 {
		t.Error("0.10.0 must come after 0.9.0")
	}
	for _, s := range []string{"", "1.2", "1.2.3.4", "01.2.3", "1.2.3-rc1", "v1.2.3", "1.-2.3"} {
		if v, ok := parseVersion(s); ok {
			t.Errorf("%q was read as %s", s, v)
		}
	}
}

// project is a throwaway repository with a bare remote, and a gh that keeps
// its releases in a folder.
type project struct {
	t      *testing.T
	dir    string
	remote string
	gh     string // one file per release, and the calls
	keys   string // the public key that signatures are checked with
}

// The text of a release is in a file with its tag. Next to it are its app and,
// while it is a draft, a file that says so.
const fakeGH = `#!/bin/sh
echo "$*" >> "$FAKE_GH/calls"
[ -e "$FAKE_GH/broken" ] && { echo "HTTP 502: Bad gateway" >&2; exit 1; }
here="$FAKE_GH/$3"
case "$1 $2" in
"release view")
	[ -e "$here" ] || { echo "release not found" >&2; exit 1; }
	draft=false assets=
	[ -e "$here.draft" ] && draft=true
	[ -s "$here.app" ] && assets='{"name":"Bear-Bridge.dmg","state":"uploaded"}'
	[ -e "$FAKE_GH/half" ] && assets='{"name":"Bear-Bridge.dmg","state":"starter"}'
	echo "{\"isDraft\":$draft,\"assets\":[$assets]}" ;;
"release create")
	[ -e "$FAKE_GH/refuses" ] && { echo "HTTP 500" >&2; exit 1; }
	[ -e "$here" ] && { echo "it exists already" >&2; exit 1; }
	[ "$5" = --draft ] || { echo "visible without its tag" >&2; exit 1; }
	cat > "$here" && cp "$4" "$here.app" && : > "$here.draft" ;;
"release delete")
	[ -e "$here.draft" ] || { echo "not a draft" >&2; exit 1; }
	rm "$here" "$here.app" "$here.draft" ;;
"release edit")
	[ -e "$FAKE_GH/stays" ] && { echo "HTTP 500" >&2; exit 1; }
	[ -n "$(git ls-remote --tags origin "$3")" ] || { echo "no tag" >&2; exit 1; }
	rm "$here.draft" ;;
*) echo "unknown: $*" >&2; exit 1 ;;
esac
`

const notes110 = `v1.1.0: Better

## What is new

- **Faster.** It is fast.

` + "```sh\n## not a heading\n```" + `

Nothing else.

## How to upgrade

Run setup once.
`

func newProject(t *testing.T) *project {
	p := &project{t: t, dir: t.TempDir(), remote: t.TempDir(), gh: t.TempDir()}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o700); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"PATH": bin + ":" + os.Getenv("PATH"), "FAKE_GH": p.gh,
		// Nothing of the real git settings, such as signing.
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.com",
		"SSH_AUTH_SOCK": "", // no keys of the real ssh-agent
	} {
		t.Setenv(k, v)
	}
	p.git("init", "--quiet", "--initial-branch=main")
	p.git("init", "--quiet", "--bare", p.remote)
	p.git("remote", "add", "origin", p.remote)
	p.write("docs/releases/v1.0.0.md", "v1.0.0: First\n\n## What is new\n\n- **All.** Everything.\n")
	p.write("docs/releases/v0.1.0.md", "v0.1.0: Start\n\nThe whole text.\n")
	p.write("docs/releases/v1.1.0.md", notes110)
	p.write("CHANGELOG.md", `# Changelog

## [Unreleased]

## [1.1.0] - 2027-01-02

- Faster.

## [1.0.0] - 2027-01-01

- All.

[1.1.0]: `+repository+`/compare/v1.0.0...v1.1.0
`)
	p.write(".gitignore", appName)
	p.write(appName, "signed")
	p.formula("1.1.0")
	p.commit()
	p.keys = filepath.Join(t.TempDir(), "keys")
	p.sign(newKey(t))
	return p
}

// newKey makes a throwaway key for signing.
func newKey(t *testing.T) string {
	t.Helper()
	key := filepath.Join(t.TempDir(), "key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "throwaway", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	return key
}

// sign sets signing up as the release job does, and makes this the one key that
// is valid.
func (p *project) sign(key string) {
	p.t.Helper()
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(p.keys, append([]byte("test@example.com "), public...), 0o600); err != nil {
		p.t.Fatal(err)
	}
	p.git("config", "gpg.format", "ssh")
	p.git("config", "user.signingKey", key)
	p.git("config", "gpg.ssh.allowedSignersFile", p.keys)
}

func (p *project) git(args ...string) string {
	p.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = p.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		p.t.Fatalf("git %s: %v\n%s", args[0], err, out)
	}
	return string(out)
}

func (p *project) write(name, text string) {
	p.t.Helper()
	path := filepath.Join(p.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) formula(v string) {
	p.write(formula, fmt.Sprintf("class BearBridge < Formula\n  url \"%s.git\", tag: \"v%s\"\nend\n", repository, v))
}

func (p *project) commit() {
	p.git("add", "--all")
	p.git("commit", "--quiet", "--message=change")
	p.git("push", "--quiet", "origin", "main")
}

// flag switches a failure of gh on.
func (p *project) flag(name string, on bool) {
	path := filepath.Join(p.gh, name)
	err := os.Remove(path)
	if on {
		err = os.WriteFile(path, nil, 0o600)
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) release(publish bool) (string, error) {
	var out bytes.Buffer
	err := release(p.dir, publish, appName, &out)
	return out.String(), err
}

// published returns the tag object on the remote, and the text and the app of
// the release that everybody sees. They are empty when there is none.
func (p *project) published(tag string) (object, text, app string) {
	p.t.Helper()
	if strings.Contains(p.git("ls-remote", "--tags", "origin"), "refs/tags/"+tag+"\n") {
		object = p.git("--git-dir="+p.remote, "cat-file", "-p", "refs/tags/"+tag)
		object = p.git("--git-dir="+p.remote, "cat-file", "-t", "refs/tags/"+tag) + object
	}
	if _, err := os.Stat(filepath.Join(p.gh, tag+".draft")); err == nil {
		return object, "", ""
	}
	data, _ := os.ReadFile(filepath.Join(p.gh, tag))
	dmg, _ := os.ReadFile(filepath.Join(p.gh, tag+".app"))
	return object, string(data), string(dmg)
}

// changes are the calls of gh that change something.
func (p *project) changes() string {
	calls, _ := os.ReadFile(filepath.Join(p.gh, "calls"))
	var all []string
	for line := range strings.Lines(string(calls)) {
		if !strings.HasPrefix(line, "release view ") {
			all = append(all, strings.TrimSpace(line))
		}
	}
	return strings.Join(all, "\n")
}

// The release of 1.1.0, as it must look each time.
func (p *project) isPublished(latest bool) {
	p.t.Helper()
	object, text, app := p.published("v1.1.0")
	kind, rest, _ := strings.Cut(object, "\n")
	_, message, _ := strings.Cut(rest, "\n\n")
	if kind != "tag" {
		p.t.Errorf("the tag is a %q, not annotated", kind)
	}
	message, signature, _ := strings.Cut(message, "-----BEGIN SSH SIGNATURE-----\n")
	if signature == "" {
		p.t.Error("the tag is not signed")
	}
	p.git("--git-dir="+p.remote, "-c", "gpg.ssh.allowedSignersFile="+p.keys, "verify-tag", "v1.1.0")
	if message != notes110 {
		p.t.Errorf("message of the tag:\n%s", message)
	}
	if !strings.Contains(rest, "object "+strings.TrimSpace(p.git("rev-parse", "HEAD"))+"\ntype commit") {
		p.t.Errorf("the tag is on another commit:\n%s", rest)
	}
	create := "release create v1.1.0 Bear-Bridge.dmg --draft --title v1.1.0: Better --notes-file -\nrelease edit "
	edit := "\nrelease edit v1.1.0 --verify-tag --draft=false --latest=" + fmt.Sprint(latest)
	if !strings.Contains(p.changes(), create) || !strings.HasSuffix(p.changes(), edit) {
		p.t.Errorf("gh was called with:\n%s", p.changes())
	}
	if app != "signed" {
		p.t.Errorf("the app is %q", app)
	}
	for _, want := range []string{
		"## What is new\n\n- **Faster.** It is fast.\n",
		"## How to upgrade\n\n**The app:** download `Bear-Bridge.dmg` below, drag Bear Bridge into Applications, in place of an older one, and open it once.\n\n**With Homebrew:**\n\n```sh\nbrew update && brew upgrade bear-bridge\nbear-bridge restart\n```\n\nRun setup once.\n",
		"## How to install\n\n**The app:** download [Bear-Bridge.dmg](" + repository + "/releases/latest/download/Bear-Bridge.dmg)",
		"**All changes:** " + repository + "/compare/v1.0.0...v1.1.0\n",
	} {
		if !strings.Contains(text, want) {
			p.t.Errorf("the release lacks %q:\n%s", want, text)
		}
	}
}

func (p *project) nothingPublished() {
	p.t.Helper()
	if object, text, app := p.published("v1.1.0"); object != "" || text != "" || app != "" {
		p.t.Errorf("published: %q %q %q", object, text, app)
	}
}

func TestNewVersion(t *testing.T) {
	p := newProject(t)
	out, err := p.release(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Dry run", notes110, "with Bear-Bridge.dmg", "Create the tag v1.1.0", `Publish the release "v1.1.0: Better" and mark it as the latest.`} {
		if !strings.Contains(out, want) {
			t.Errorf("the dry run lacks %q:\n%s", want, out)
		}
	}
	p.nothingPublished()
	if p.changes() != "" {
		t.Errorf("the dry run called gh: %s", p.changes())
	}
	if tags := p.git("tag"); tags != "" {
		t.Errorf("the dry run made a tag: %s", tags)
	}

	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	p.isPublished(true)

	before := p.git("ls-remote", "origin")
	out, err = p.release(true)
	if err != nil || !strings.Contains(out, "Nothing to do") {
		t.Errorf("second run: %v\n%s", err, out)
	}
	if p.git("ls-remote", "origin") != before {
		t.Error("the second run changed something")
	}
}

// GitHub's checkout has only the newest commit and no tags.
func TestShallowCheckout(t *testing.T) {
	p := newProject(t)
	p.write("more", "more")
	p.commit()
	shallow := t.TempDir()
	p.git("clone", "--quiet", "--depth=1", "--branch=main", "file://"+p.remote, shallow)
	key := strings.TrimSpace(p.git("config", "user.signingKey"))
	p.dir = shallow
	p.write(appName, "signed")
	p.sign(key)
	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	p.isPublished(true)
}

// A tag that exists stays, whoever made it.
func TestTagWithoutRelease(t *testing.T) {
	p := newProject(t)
	p.git("tag", "v1.1.0")
	p.git("push", "--quiet", "origin", "v1.1.0")
	p.git("tag", "--delete", "v1.1.0") // as in a checkout without tags
	before := p.git("ls-remote", "origin")
	if out, err := p.release(true); err != nil || !strings.Contains(out, "stays as it is") {
		t.Fatalf("%v\n%s", err, out)
	}
	if p.git("ls-remote", "origin") != before {
		t.Error("the tag was changed")
	}
	if _, text, _ := p.published("v1.1.0"); !strings.Contains(text, "## What is new") {
		t.Errorf("no release: %q", text)
	}
}

// Without a good signature nothing is published, and a run with nothing to
// release fails too.
func TestSigningFails(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(p *project)
		want  string
	}{
		"not set up": {func(p *project) { p.git("config", "--unset", "user.signingKey") }, "signing is not set up"},
		"other kind": {func(p *project) { p.git("config", "gpg.format", "openpgp") }, "signing is not set up"},
		"no key":     {func(p *project) { p.git("config", "user.signingKey", filepath.Join(p.gh, "none")) }, "cannot be signed"},
		"broken key": {func(p *project) {
			bad := filepath.Join(p.gh, "bad")
			if err := os.WriteFile(bad, []byte("not a key\n"), 0o600); err != nil {
				p.t.Fatal(err)
			}
			p.git("config", "user.signingKey", bad)
		}, "cannot be signed"},
		"another key": {func(p *project) { p.git("config", "user.signingKey", newKey(p.t)) }, "cannot be signed"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProject(t)
			key := strings.TrimSpace(p.git("config", "user.signingKey"))
			c.spoil(p)
			if _, err := p.release(true); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			p.nothingPublished()

			p.sign(key)
			if _, err := p.release(true); err != nil {
				t.Fatal(err)
			}
			p.isPublished(true)
			c.spoil(p)
			if _, err := p.release(true); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("nothing to release: got %v, want %q", err, c.want)
			}
		})
	}
}

// The tag that tests the key stays here, and only for a moment.
func TestSigningCheckLeavesNothing(t *testing.T) {
	p := newProject(t)
	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(p.git("tag")); got != "v1.1.0" {
		t.Errorf("tags here: %q", got)
	}
	if got := p.git("ls-remote", "--tags", "--refs", "origin"); strings.Count(got, "\n") != 1 || !strings.Contains(got, "refs/tags/v1.1.0") {
		t.Errorf("tags on the remote: %q", got)
	}
}

func TestRunAgainAfterAFailure(t *testing.T) {
	p := newProject(t)

	// The tag cannot be pushed.
	p.git("remote", "set-url", "--push", "origin", filepath.Join(p.remote, "missing"))
	if _, err := p.release(true); err == nil {
		t.Error("no error without a remote")
	}
	p.nothingPublished()
	p.git("remote", "set-url", "--push", "origin", p.remote)

	// There is a draft without a tag now. The next run may be of another commit,
	// so it starts again, and fails before the tag.
	p.write("fix", "fix")
	p.commit()
	for _, failure := range []string{"refuses", "half"} {
		p.flag(failure, true)
		if _, err := p.release(true); err == nil {
			t.Errorf("no error although GitHub %s", failure)
		}
		p.nothingPublished()
		p.flag(failure, false)
	}

	// The draft and the tag are there, but nobody sees the release.
	p.flag("stays", true)
	if _, err := p.release(true); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("got %v", err)
	}
	if object, text, _ := p.published("v1.1.0"); object == "" || text != "" {
		t.Errorf("tag %q, release %q", object, text)
	}
	p.flag("stays", false)

	// GitHub does not say whether there is a release.
	p.flag("broken", true)
	if _, err := p.release(true); err == nil || !strings.Contains(err.Error(), "Bad gateway") {
		t.Errorf("got %v", err)
	}
	p.flag("broken", false)

	// All that is missing is to publish it, and this needs no app.
	before := p.changes()
	if err := os.Remove(filepath.Join(p.dir, appName)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(p.changes(), before); got != "\nrelease edit v1.1.0 --verify-tag --draft=false --latest=true" {
		t.Errorf("gh was called with: %s", got)
	}
	p.isPublished(true)
}

// Without the signed app there is no tag and no release, not even a draft.
func TestNoReleaseWithoutTheApp(t *testing.T) {
	p := newProject(t)
	for name, app := range map[string]string{"none": "", "missing": "no/" + appName, "other name": "other.dmg", "empty": "empty/" + appName} {
		p.write("other.dmg", "signed")
		p.write("empty/"+appName, "")
		if err := release(p.dir, true, app, io.Discard); err == nil || !strings.Contains(err.Error(), "nothing was published") {
			t.Errorf("%s: got %v", name, err)
		}
		p.nothingPublished()
		if p.changes() != "" {
			t.Errorf("%s: gh was called with %s", name, p.changes())
		}
	}
}

// The app must come from the commit of the tag.
func TestTagOfAnotherCommit(t *testing.T) {
	p := newProject(t)
	p.git("tag", "--annotate", "--message=x", "v1.1.0")
	p.git("push", "--quiet", "origin", "v1.1.0")
	tagged := strings.TrimSpace(p.git("rev-parse", "HEAD"))
	p.write("more", "more")
	p.commit()
	if _, err := p.release(true); err == nil || !strings.Contains(err.Error(), "is on commit "+tagged) {
		t.Errorf("got %v", err)
	}
	if p.changes() != "" {
		t.Errorf("gh was called with %s", p.changes())
	}
	p.git("reset", "--quiet", "--hard", tagged)
	if _, err := p.release(true); err != nil {
		t.Error(err)
	}
}

// The app is signed only when there is something to release.
func TestPlan(t *testing.T) {
	p := newProject(t)
	ask := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := plan(p.dir, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := ask(); got != "sign=true\n" {
		t.Errorf("new version: %q", got)
	}
	if p.changes() != "" {
		t.Errorf("gh was called with %s", p.changes())
	}
	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	if got := ask(); got != "sign=false\n" {
		t.Errorf("released: %q", got)
	}
	p.flag("broken", true)
	if err := plan(p.dir, io.Discard); err == nil {
		t.Error("no error although GitHub does not answer")
	}
	p.flag("broken", false)
	p.formula("1.2.0")
	if err := plan(p.dir, io.Discard); err == nil || !strings.Contains(err.Error(), "v1.2.0.md is missing") {
		t.Errorf("got %v", err)
	}
}

// A late run of an older version must not take the "latest" from a newer one.
func TestOlderVersionIsNotTheLatest(t *testing.T) {
	p := newProject(t)
	p.git("tag", "v1.10.0")
	p.git("push", "--quiet", "origin", "v1.10.0")
	if _, err := p.release(true); err != nil {
		t.Fatal(err)
	}
	p.isPublished(false)
}

// What is missing or wrong is said before anything is published.
func TestWhatAReleaseNeeds(t *testing.T) {
	const file = "docs/releases/v1.1.0.md"
	for name, c := range map[string]struct {
		file, old, new string // an empty old removes the file
		want           string
	}{
		"no notes":            {file, "", "", "docs/releases/v1.1.0.md is missing. Write it"},
		"other version":       {file, "v1.1.0: Better", "v1.0.9: Better", `the first line must be "v1.1.0: Headline"`},
		"no headline":         {file, "v1.1.0: Better", "v1.1.0", "the first line must be"},
		"other heading":       {file, "## What is new", "## News", "it may have only"},
		"one heading more":    {file, "Nothing else.", "## Thanks\n\nTo all.", "it may have only"},
		"usual commands":      {file, "Run setup once.", "Run `brew upgrade bear-bridge`.", "leave out the brew commands"},
		"no bold lead":        {file, "- **Faster.** It", "- It", "start this point with a few bold words"},
		"no points":           {file, "- **Faster.** It", "It", "list what is new, in points"},
		"bad name":            {"docs/releases/next.md", "", "x", "name it after its version"},
		"newer notes":         {"docs/releases/v1.2.0.md", "", "x", `docs/releases/v1.2.0.md is for a newer version than Formula/bear-bridge.rb has. Write tag: "v1.2.0"`},
		"not in changelog":    {"CHANGELOG.md", "## [1.1.0] - 2027-01-02", "", "the newest version must be 1.1.0"},
		"no date":             {"CHANGELOG.md", "## [1.1.0] - 2027-01-02", "## [1.1.0]", "write the day of the release"},
		"impossible date":     {"CHANGELOG.md", "2027-01-02", "2027-02-30", "write the day of the release"},
		"nothing changed":     {"CHANGELOG.md", "- Faster.", "", "say what changed in 1.1.0"},
		"no link":             {"CHANGELOG.md", "[1.1.0]: ", "[1.1]: ", "[1.1.0]: " + repository + "/compare/v1.0.0...v1.1.0"},
		"formula in a mess":   {formula, `tag: "v1.1.0"`, `tag: "next"`, "write the version in the url line"},
		"formula not in step": {formula, `tag: "v1.1.0"`, `tag: "v1.1.1"`, "docs/releases/v1.1.1.md is missing"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProject(t)
			switch {
			case c.old != "":
				data, err := os.ReadFile(filepath.Join(p.dir, c.file))
				if err != nil || strings.Count(string(data), c.old) != 1 {
					t.Fatalf("%v, %q is not there once", err, c.old)
				}
				p.write(c.file, strings.Replace(string(data), c.old, c.new, 1))
			case c.new != "":
				p.write(c.file, c.new)
			default:
				if err := os.Remove(filepath.Join(p.dir, c.file)); err != nil {
					t.Fatal(err)
				}
			}
			p.commit()
			if _, err := p.release(true); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			p.nothingPublished()
		})
	}
}
