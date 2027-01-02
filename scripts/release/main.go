// Command release publishes the version in the Homebrew formula on GitHub: an
// annotated tag and a release, both with the notes from docs/releases, and the
// Mac app.
//
//	go run ./scripts/release                             # show what would happen
//	go run ./scripts/release --plan                      # say whether an app is needed
//	go run ./scripts/release --publish --app <dmg file>  # do it
//
// Only the release job in .github/workflows/ci.yml uses --publish. It sets up
// the key that signs the tag; without one, nothing is published. The program does
// only what is missing, so that it can run again after a failure. A release is a
// draft, which only the owner sees, until the app is attached and the tag is there.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// appName is the file of the app in every release. It never changes, so that
// releases/latest/download/Bear-Bridge.dmg always leads to the newest one.
const appName = "Bear-Bridge.dmg"

func main() {
	publish := flag.Bool("publish", false, "create the tag and the release on GitHub")
	app := flag.String("app", "", "the signed app, "+appName)
	ask := flag.Bool("plan", false, "print sign=true when there is something to release, otherwise sign=false")
	flag.Parse()
	var err error
	if *ask {
		err = plan(".", os.Stdout)
	} else {
		err = release(".", *publish, *app, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

// plan says whether the app has to be signed for a release. It changes nothing.
func plan(root string, out io.Writer) error {
	if err := check(root); err != nil {
		return err
	}
	v, err := formulaVersion(root)
	if err != nil {
		return err
	}
	now, err := onGitHub(root, v)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "sign=%t\n", !now.published)
	return nil
}

// release brings GitHub in step with the formula. Without publish it only says
// what it would do. root is the top folder of the repository, app the signed app.
func release(root string, publish bool, app string, out io.Writer) error {
	// Everything that can be wrong in the files comes before the first change.
	if err := check(root); err != nil {
		return err
	}
	v, err := formulaVersion(root)
	if err != nil {
		return err
	}
	n, err := loadNotes(root, v)
	if err != nil {
		return err
	}
	if publish {
		// Also when there is nothing to release, so that a broken key is noticed
		// before the day of a release.
		if err := checkSigning(root); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(out, "Dry run, nothing is changed.\n\n")
		fmt.Fprintf(out, "===== Message of the tag %s =====\n%s\n", v.tag(), n.message())
		fmt.Fprintf(out, "===== Title of the release =====\n%s\n\n", n.title)
		fmt.Fprintf(out, "===== Text of the release =====\n%s\n===== What would happen =====\n", n.body())
	}

	now, err := onGitHub(root, v)
	if err != nil {
		return err
	}
	if now.published {
		fmt.Fprintf(out, "Nothing to do: %s has a tag and a release.\n", v.tag())
		return nil
	}
	// A draft from before the tag can hold an app of another commit.
	if !now.tagged || !now.app {
		if err := draft(root, n, now, publish, app, out); err != nil {
			return err
		}
	}
	if now.tagged {
		fmt.Fprintf(out, "The tag %s exists and stays as it is.\n", v.tag())
	} else {
		fmt.Fprintf(out, "Create the tag %s on this commit.\n", v.tag())
		if publish {
			if err := pushTag(root, n); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(out, "Publish the release %q", n.title)
	if now.latest {
		fmt.Fprint(out, " and mark it as the latest")
	}
	fmt.Fprintln(out, ".")
	if !publish {
		return nil
	}
	_, err = run(root, "", "gh", "release", "edit", v.tag(), "--verify-tag", "--draft=false", fmt.Sprintf("--latest=%t", now.latest))
	return err
}

// draft prepares the release with its app, where only the owner sees it.
func draft(root string, n notes, now state, publish bool, app string, out io.Writer) error {
	tag := n.version.tag()
	head, err := run(root, "", "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head = strings.TrimSpace(head); now.tagged && now.commit != head {
		return fmt.Errorf("the tag %s is on commit %s, but this is %s, and the app must come from the same one. Nothing was published. On GitHub, under Actions, run the job for the commit of the tag again", tag, now.commit, head)
	}
	if publish {
		if info, err := os.Stat(filepath.Join(root, app)); app == "" || err != nil || info.Size() == 0 || filepath.Base(app) != appName {
			return fmt.Errorf("the signed app %s is missing, so nothing was published. Look at the job \"sign\"", appName)
		}
	}
	if now.draft {
		fmt.Fprintln(out, "Delete the draft that a failed run left.")
		if publish {
			if _, err := run(root, "", "gh", "release", "delete", tag, "--yes"); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(out, "Prepare the release as a draft, from commit %s, with %s.\n", head, appName)
	if !publish {
		return nil
	}
	if _, err := run(root, n.body(), "gh", "release", "create", tag, app, "--draft", "--title", n.title, "--notes-file", "-"); err != nil {
		return err
	}
	if now, err = ofRelease(root, n.version); err == nil && (!now.draft || !now.app) {
		err = fmt.Errorf("GitHub does not have %s in the draft of %s, so nothing was published. Run the job again", appName, tag)
	}
	return err
}

// state is what GitHub has of a version.
type state struct {
	tagged    bool
	commit    string // of the tag
	latest    bool   // no newer version has a tag
	published bool
	draft     bool
	app       bool // the release or the draft has the whole app
}

// onGitHub asks GitHub, not the local tags: a checkout can lack some.
func onGitHub(root string, v version) (state, error) {
	tags, err := remoteTags(root)
	if err != nil {
		return state{}, err
	}
	now, err := ofRelease(root, v)
	if err != nil {
		return state{}, err
	}
	now.latest = true
	for _, t := range tags {
		now.tagged = now.tagged || t == v
		now.latest = now.latest && t.compare(v) <= 0
	}
	if now.tagged {
		// The second line, if there is one, is the commit of an annotated tag.
		ref := "refs/tags/" + v.tag()
		list, err := run(root, "", "git", "ls-remote", "origin", ref, ref+"^{}")
		if err != nil {
			return state{}, err
		}
		for line := range strings.Lines(list) {
			now.commit, _, _ = strings.Cut(line, "\t")
		}
	}
	return now, nil
}

// remoteTags lists the versions that have a tag on GitHub.
func remoteTags(root string) ([]version, error) {
	list, err := run(root, "", "git", "ls-remote", "--tags", "--refs", "origin")
	if err != nil {
		return nil, err
	}
	var all []version
	for line := range strings.Lines(list) {
		_, name, _ := strings.Cut(strings.TrimSpace(line), "refs/tags/v")
		if v, ok := parseVersion(name); ok {
			all = append(all, v)
		}
	}
	return all, nil
}

// ofRelease tells a missing release from a failed request. Only who may write
// to the repository sees a draft.
func ofRelease(root string, v version) (now state, err error) {
	text, err := run(root, "", "gh", "release", "view", v.tag(), "--json", "isDraft,assets")
	if err != nil {
		if strings.Contains(err.Error(), "release not found") {
			err = nil
		}
		return now, err
	}
	var found struct {
		IsDraft bool
		Assets  []struct{ Name, State string }
	}
	if err := json.Unmarshal([]byte(text), &found); err != nil {
		return now, fmt.Errorf("gh release view %s: %w", v.tag(), err)
	}
	now.draft, now.published = found.IsDraft, !found.IsDraft
	for _, a := range found.Assets {
		now.app = now.app || a.Name == appName && a.State == "uploaded"
	}
	return now, nil
}

// pushTag puts the signed tag of a version on GitHub.
func pushTag(root string, n notes) error {
	tag := n.version.tag()
	if err := signTag(root, tag, n.message()); err != nil {
		return err
	}
	_, err := run(root, "", "git", "push", "origin", "refs/tags/"+tag)
	return err
}

// signTag creates an annotated, signed tag on the current commit, here only, and
// checks the signature. Git would drop the "##" lines of the message as comments
// without --cleanup=verbatim. --force replaces what a failed run left.
func signTag(root, tag, message string) error {
	_, err := run(root, message, "git", "tag", "--sign", "--force", "--cleanup=verbatim", "--file=-", tag, "HEAD")
	if err == nil {
		_, err = run(root, "", "git", "verify-tag", tag)
	}
	if err != nil {
		return fmt.Errorf("the tag cannot be signed, so nothing was published. CONTRIBUTING.md says under \"Releasing\" how to replace the key: %w", err)
	}
	return nil
}

// checkSigning signs a tag that is never pushed. It wants an SSH key: with
// another setting, git could take a key that GitHub does not know.
func checkSigning(root string) error {
	format, _ := run(root, "", "git", "config", "gpg.format")
	key, _ := run(root, "", "git", "config", "user.signingKey")
	if strings.TrimSpace(format) != "ssh" || strings.TrimSpace(key) == "" {
		return errors.New("signing is not set up, so nothing was published. Only the release job on GitHub publishes")
	}
	const tag = "signing-check"
	if err := signTag(root, tag, "Is the key usable?\n"); err != nil {
		return err
	}
	_, err := run(root, "", "git", "tag", "--delete", tag)
	return err
}

// run runs a program and returns what it prints. What the program says about a
// failure is in the error.
func run(dir, input, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = errors.Join(fmt.Errorf("%s %s: %w", name, args[0], err), errors.New(strings.TrimSpace(stderr.String())))
	}
	return string(out), err
}
