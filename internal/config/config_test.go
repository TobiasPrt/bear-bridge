package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const valid = `{"listen":"127.0.0.1:8377","team_domain":"https://team.example.com","audience":"made-up"`

func TestLoad(t *testing.T) {
	for name, tt := range map[string]struct{ json, problem string }{
		"valid":                {valid + `}`, ""},
		"mistyped key":         {valid + `,"exclude_tag":["private"]}`, "unknown key"},
		"no audience":          {`{"listen":"127.0.0.1:1","team_domain":"https://team.example.com"}`, "audience"},
		"plain http team":      {`{"listen":"127.0.0.1:1","team_domain":"http://team.example.com","audience":"x"}`, "team_domain"},
		"open to the network":  {strings.Replace(valid, "127.0.0.1", "0.0.0.0", 1) + `}`, "loopback"},
		"host name":            {strings.Replace(valid, "127.0.0.1", "localhost", 1) + `}`, "loopback"},
		"no host at all":       {strings.Replace(valid, "127.0.0.1", "", 1) + `}`, "loopback"},
		"empty tag":            {valid + `,"exclude_tags":["#"]}`, "tag"},
		"two tags in one":      {valid + `,"exclude_tags":["a,b"]}`, "tag"},
		"token name for a log": {valid + `,"service_tokens":[{"name":"a b"}]}`, "invalid name"},
	} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			if err := os.WriteFile(d.Config(), []byte(tt.json), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := d.Load()
			if tt.problem == "" && err != nil || tt.problem != "" && (err == nil || !strings.Contains(err.Error(), tt.problem)) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestPrivateIsHiddenUnlessSwitchedOff(t *testing.T) {
	if got := (Config{}).Excluded(); len(got) != 1 || got[0] != "private" {
		t.Errorf("left out: %v", got)
	}
	if got := (Config{ExcludeTags: &[]string{}}).Excluded(); len(got) != 0 {
		t.Errorf("empty list: %v", got)
	}
	// The difference survives saving.
	d := Dir(filepath.Join(t.TempDir(), "new"))
	for _, c := range []Config{{}, {ExcludeTags: &[]string{}}} {
		if err := d.Save(c); err != nil {
			t.Fatal(err)
		}
		got, err := d.Read()
		if err != nil || len(got.Excluded()) != len(c.Excluded()) {
			t.Errorf("%v %v", got.Excluded(), err)
		}
	}
	for path, want := range map[string]os.FileMode{string(d): 0o700, d.Config(): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, info.Mode(), err)
		}
	}
}
