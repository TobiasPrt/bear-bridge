// Command release publishes the version in the Homebrew formula on GitHub: an
// annotated tag and a release, both with the notes from docs/releases.
//
//	go run ./scripts/release            # show what would happen
//	go run ./scripts/release --publish  # do it
//
// Only the release job in .github/workflows/ci.yml uses --publish. It sets up
// the key that signs the tag; without one, nothing is published. The program does
// only what is missing, so that it can run again after a failure.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

func main() {
	publish := flag.Bool("publish", false, "create the tag and the release on GitHub")
	flag.Parse()
	if err := release(".", *publish, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

// release brings GitHub in step with the formula. Without publish it only says
// what it would do. root is the top folder of the repository.
func release(root string, publish bool, out io.Writer) error {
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

	// GitHub decides, not the local tags: a checkout can lack some.
	tags, err := remoteTags(root)
	if err != nil {
		return err
	}
	tagged, latest := false, true
	for _, t := range tags {
		tagged = tagged || t == v
		latest = latest && t.compare(v) <= 0
	}
	released := false
	if tagged {
		if released, err = hasRelease(root, v); err != nil {
			return err
		}
	}

	if tagged && released {
		fmt.Fprintf(out, "Nothing to do: %s has a tag and a release.\n", v.tag())
		return nil
	}
	if !tagged {
		head, err := run(root, "", "git", "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Create the tag %s on %s.\n", v.tag(), strings.TrimSpace(head))
		if publish {
			if err := pushTag(root, n); err != nil {
				return err
			}
		}
	} else {
		fmt.Fprintf(out, "The tag %s exists and stays as it is.\n", v.tag())
	}
	fmt.Fprintf(out, "Create the release %q", n.title)
	if latest {
		fmt.Fprint(out, " and mark it as the latest")
	}
	fmt.Fprintln(out, ".")
	if !publish {
		return nil
	}
	_, err = run(root, n.body(), "gh", "release", "create", v.tag(), "--verify-tag",
		"--title", n.title, "--notes-file", "-", fmt.Sprintf("--latest=%t", latest))
	return err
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

// hasRelease tells a missing release from a failed request.
func hasRelease(root string, v version) (bool, error) {
	_, err := run(root, "", "gh", "release", "view", v.tag(), "--json", "tagName")
	if err != nil && strings.Contains(err.Error(), "release not found") {
		return false, nil
	}
	return err == nil, err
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
