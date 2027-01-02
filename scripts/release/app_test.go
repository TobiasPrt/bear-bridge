package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A stand-in for Apple: its answer is in a file, and it notes what it is asked.
const fakeXcrun = `#!/bin/sh
echo "$*" >> "$FAKE_APPLE/calls"
case "$1 $2" in
"notarytool submit")
	while [ "$1" != --key ]; do shift; done
	cat "$2" > "$FAKE_APPLE/key"
	cat "$FAKE_APPLE/answer"
	[ ! -e "$FAKE_APPLE/problem" ] || { cat "$FAKE_APPLE/problem" >&2; exit 1; } ;;
"notarytool log") echo "The signature is invalid." ;;
"stapler staple") [ ! -e "$FAKE_APPLE/no-ticket" ] ;;
*) exit 64 ;;
esac
`

func TestNotarize(t *testing.T) {
	const accepted = `{"id":"1-2","status":"Accepted"}`
	secrets := map[string]string{"NOTARY_KEY": "made-up-key", "NOTARY_KEY_ID": "MADEUPID", "NOTARY_ISSUER_ID": "made-up-issuer"}
	for name, c := range map[string]struct {
		answer, problem, without, extra string
		want                            string // empty when it works
	}{
		"accepted":      {answer: accepted},
		"invalid":       {answer: `{"id":"1-2","status":"Invalid"}`, want: "Apple does not accept Bear-Bridge.dmg"},
		"wrong key":     {problem: "Error: HTTP status code: 401. Unauthenticated", want: "Apple does not know the key"},
		"new agreement": {problem: "Error: HTTP status code: 403. A required agreement is missing", want: "accept new agreements"},
		"slow":          {answer: `{"id":"1-2","status":"In Progress"}`, want: "has not finished the check yet"},
		"no network":    {problem: "Error: The Internet connection appears to be offline.", want: "did not arrive"},
		"not attached":  {answer: accepted, extra: "no-ticket", want: "could not be attached"},
		"no key":        {answer: accepted, without: "NOTARY_KEY", want: "The secret NOTARY_KEY is missing"},
		"no issuer":     {answer: accepted, without: "NOTARY_ISSUER_ID", want: "The secret NOTARY_ISSUER_ID is missing"},
	} {
		t.Run(name, func(t *testing.T) {
			bin, apple, temp := t.TempDir(), t.TempDir(), t.TempDir()
			write := func(path, text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(bin, "xcrun"), fakeXcrun)
			write(filepath.Join(apple, "answer"), c.answer)
			if c.problem != "" {
				write(filepath.Join(apple, "problem"), c.problem)
			}
			if c.extra != "" {
				write(filepath.Join(apple, c.extra), "")
			}
			dmg := filepath.Join(t.TempDir(), appName)
			write(dmg, "signed")

			cmd := exec.Command(filepath.Join(top, "app/notarize.sh"), dmg)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "FAKE_APPLE="+apple, "TMPDIR="+temp, "GITHUB_ACTIONS=true")
			for k, v := range secrets {
				if k == c.without {
					v = ""
				}
				cmd.Env = append(cmd.Env, k+"="+v)
			}
			data, err := cmd.CombinedOutput()
			out := string(data)
			if c.want == "" && (err != nil || !strings.Contains(out, "Apple accepted Bear-Bridge.dmg.")) {
				t.Errorf("%v\n%s", err, out)
			}
			if c.want != "" && (err == nil || !strings.Contains(out, "::error::") || !strings.Contains(out, c.want) || !strings.Contains(out, "Nothing was published.")) {
				t.Errorf("want %q, got %v\n%s", c.want, err, out)
			}
			if name == "invalid" && !strings.Contains(out, "The signature is invalid.") {
				t.Errorf("the reason is missing:\n%s", out)
			}
			for _, v := range secrets {
				if strings.Contains(out, v) {
					t.Errorf("%s was printed:\n%s", v, out)
				}
			}
			if key, _ := os.ReadFile(filepath.Join(apple, "key")); c.without == "" && string(key) != "made-up-key\n" {
				t.Errorf("Apple got the key %q", key)
			}
			if left, _ := os.ReadDir(temp); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
			calls, _ := os.ReadFile(filepath.Join(apple, "calls"))
			if stapled := strings.Contains(string(calls), "stapler staple"); stapled != (c.want == "" || c.extra != "") {
				t.Errorf("calls:\n%s", calls)
			}
		})
	}
}

// Without its secrets, nothing is signed, and the log says which one is missing.
func TestCertificateIsMissing(t *testing.T) {
	keychain := filepath.Join(t.TempDir(), "app.keychain-db")
	for _, missing := range []string{"APP_CERTIFICATE", "APP_CERTIFICATE_PASSWORD"} {
		cmd := exec.Command(filepath.Join(top, "app/certificate.sh"), "add")
		cmd.Env = append(os.Environ(), "KEYCHAIN="+keychain, "APP_CERTIFICATE=x", "APP_CERTIFICATE_PASSWORD=x", missing+"=")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "The secret "+missing+" is missing") {
			t.Errorf("%v\n%s", err, out)
		}
		if _, err := os.Stat(keychain); err == nil {
			t.Error("there is a keychain")
		}
	}
}
