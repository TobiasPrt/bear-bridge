package setup

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
)

// doors fails unless exactly one address leads to this Mac.
func (f *fixture) onlyAt(host string) {
	f.t.Helper()
	f.api.Edit(func() {
		if len(f.api.Apps) != 1 || f.api.Apps[0]["domain"] != host || len(f.api.Scripts) != 1 || len(f.api.Services) != 1 || len(f.api.Tunnels) != 1 {
			f.t.Errorf("not only %s: %s", host, mustJSON([]any{f.api.Apps, f.api.Scripts, f.api.Services, f.api.Tunnels}))
		}
		if strings.HasSuffix(host, ".workers.dev") {
			word, _, _ := strings.Cut(host, ".")
			if s := f.api.Scripts[word]; s == nil || !s.Enabled || s.Previews || len(f.api.Records) != 0 || len(f.api.Routes) != 0 {
				f.t.Errorf("not at the free address only: %s", mustJSON([]any{f.api.Scripts, f.api.Records, f.api.Routes}))
			}
			return
		}
		if len(f.api.Records) != 1 || f.api.Records[0]["name"] != host || len(f.api.Routes) != 1 || f.api.Routes[0]["pattern"] != host+"/*" {
			f.t.Errorf("not at %s only: %s", host, mustJSON([]any{f.api.Records, f.api.Routes}))
		}
		for _, s := range f.api.Scripts {
			if s.Enabled || s.Previews {
				f.t.Error("the front door has a second address")
			}
		}
	})
}

func TestFreeAddress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onFreeAddress...)
	f.record("setup-free-address.txt")
	f.shows("Done.", "https://"+free+"/mcp")
	f.onlyAt(free)
	f.checkSecrets()
	writes := f.wrote()
	if last := writes[len(writes)-1]; last != "POST /accounts/acc1/workers/scripts/bear/subdomain" {
		t.Errorf("the address does not open last: %v", writes)
	}
	if slices.ContainsFunc(writes, func(s string) bool { return strings.Contains(s, "/zones/") }) {
		t.Errorf("changed the domain: %v", writes)
	}
	f.setup(keepAll...)
	if w := f.wrote(); len(w) != 0 {
		t.Errorf("the second run changed %v", w)
	}
	f.answer("")
	if err := f.env.Doctor(t.Context(), true); err != nil {
		t.Errorf("doctor: %v\n%s", err, f.out)
	}
	f.record("doctor-free-address.txt")
}

// Most new accounts have no domain and no name below workers.dev.
func TestFreeAddressInANewAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() { f.api.Sub, f.api.Zones, f.api.Slow = "", nil, 3 })
	//      Bear sign in, no domain, free, taken name, wrong name, name, word, email, days
	f.setup("", "2", "", "taken", "My Name", "new-name", "", "", "")
	f.record("setup-new-account.txt")
	f.shows("there is none in this account yet", "No domain at Cloudflare yet", "any name you like", "That name is taken. Try another one", "Use small letters", "Done.", "https://bear.new-name.workers.dev/mcp")
	f.onlyAt("bear.new-name.workers.dev")
}

var suggested = regexp.MustCompile(`^[a-z]+-[a-z]+-[0-9]{4}$`)

// Enter takes the suggested name. It is made up, and one that is not taken.
func TestSuggestedName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var seen []string
	f.api.Edit(func() {
		f.api.Sub, f.api.Zones = "", nil
		f.api.TakenIf = func(name string) bool { // the first three are somebody's
			if !slices.Contains(seen, name) {
				seen = append(seen, name)
			}
			return slices.Index(seen, name) < 3
		}
	})
	f.setup("", "", "", "", "", "")
	var name string
	var looked []string
	f.api.Edit(func() { name, looked = f.api.Sub, slices.Clone(seen) })
	if !suggested.MatchString(name) || len(looked) != 4 || name != looked[3] {
		t.Errorf("took %q after looking at %v", name, looked)
	}
	f.onlyAt("bear." + name + ".workers.dev")
}

// Nobody can say whether the name is free, and then it is not. Cloudflare says
// so with the status 403, which is not a missing permission.
func TestNameTakenWhenMade(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() {
		f.api.Sub, f.api.Zones = "", nil
		f.api.Taken["race"] = true
		f.api.Fail["GET /workers/subdomains/race"] = http.StatusInternalServerError
	})
	//      Bear sign in, free, name, word, free, suggested name, word, email, days
	f.setup("", "", "race", "", "", "", "", "", "")
	f.shows(`The name "race" is taken. Here is another one`, "Done.")
	if strings.Contains(f.out.String(), "permission") {
		t.Errorf("speaks of a permission:\n%s", f.out)
	}
	var name string
	f.api.Edit(func() { name = f.api.Sub })
	if !suggested.MatchString(name) {
		t.Errorf("made %q", name)
	}
}

// A 403 for the name without that code stays what it was.
func TestNameNotAllowed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() {
		f.api.Sub, f.api.Zones = "", nil
		f.api.Fail["PUT /workers/subdomain"] = http.StatusForbidden
	})
	f.answer("", "", "my-name", "")
	err := f.env.Setup(t.Context())
	if err == nil || !strings.Contains(err.Error(), "missing a permission") {
		t.Fatalf("setup: %v\n%s", err, f.out)
	}
	f.closed()
}

func TestAddressChange(t *testing.T) {
	t.Parallel()
	toFree, toOwn := []string{"", "2", "", "", ""}, []string{"", "3", "", "", ""}
	t.Run("own to free and back", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.api.Edit(func() { // the owner's own things
			f.api.Ruleset = map[string]any{"id": "ruleset-0", "rules": []any{map[string]any{"id": "rule-0", "ref": "mine", "expression": "true", "action": "rewrite"}}}
		})
		f.setup(onOwnDomain...)
		f.answer("")
		if err := f.env.TokenAdd(t.Context(), "my-bot"); err != nil {
			t.Fatal(err)
		}
		f.setup(toFree...)
		f.record("setup-change-address.txt")
		f.onlyAt(free)
		f.api.Edit(func() {
			if got := mustJSON(f.api.Ruleset["rules"]); strings.Contains(got, "noindex") || !strings.Contains(got, "mine") {
				t.Errorf("rules: %s", got)
			}
			if len(f.api.Policies[f.api.Apps[0]["id"].(string)]) != 2 {
				t.Error("the bot is shut out")
			}
		})
		f.setup(toOwn...)
		f.onlyAt(host)
		f.answer("")
		if err := f.env.Doctor(t.Context(), true); err != nil {
			t.Errorf("doctor: %v\n%s", err, f.out)
		}
	})
	t.Run("from 0.2.1", func(t *testing.T) {
		t.Parallel()
		f := oldFixture(t)
		f.setup(toFree...)
		f.onlyAt(free)
		f.api.Edit(func() {
			if strings.Contains(mustJSON(f.api.Configs), host) {
				t.Error("the tunnel still has the old address")
			}
		})
		if f.config().Cloudflare.Worker != "bear" {
			t.Error("the config does not know the front door")
		}
	})
	t.Run("cut off", func(t *testing.T) {
		cutOff(t, func(t *testing.T) *fixture { f := newFixture(t); f.setup(onOwnDomain...); return f },
			func(f *fixture) error { f.answer(toFree...); return f.env.Setup(f.t.Context()) },
			func(*fixture) {},
			func(f *fixture) {
				if f.config().Host == host {
					f.setup(toFree...)
				} else {
					f.setup(keepAll...)
				}
				f.onlyAt(free)
			})
	})
}

func TestFirstRunCutOff(t *testing.T) {
	for name, answers := range map[string][]string{host: onOwnDomain, free: onFreeAddress} {
		t.Run(name, func(t *testing.T) {
			cutOff(t, newFixture,
				func(f *fixture) error { f.answer(answers...); return f.env.Setup(f.t.Context()) },
				func(*fixture) {},
				func(f *fixture) { f.setup(keepAll...); f.onlyAt(name) })
		})
	}
}

// Another Mac of the owner had the address.
func TestTakeOver(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onFreeAddress...)
	second := newFixture(t)
	second.env.API, second.env.Dash, second.api = f.env.API, f.env.Dash, f.api
	f.api.Edit(func() { f.api.Origin = second.mac })
	second.setup("", "", "", "2", "", "notes", "", "") // no: another word
	second.shows("belongs to an earlier bear-bridge", "https://notes.example-name.workers.dev/mcp")
	if len(f.api.Scripts) != 2 {
		t.Error("the first Mac lost its front door")
	}

	third := newFixture(t)
	third.env.API, third.env.Dash, third.api = f.env.API, f.env.Dash, f.api
	f.api.Edit(func() { f.api.Origin = third.mac })
	third.setup("", "", "", "", "", "") // yes
	third.shows("Done.", "https://"+free+"/mcp")
	if len(f.api.Scripts) != 2 || len(f.api.Apps) != 2 || len(f.api.Tunnels) != 2 {
		t.Errorf("made twice: %v", f.api.Scripts)
	}
}

func TestSeveralAccountsAndDomains(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() {
		f.api.Accounts = []map[string]any{{"id": "acc0", "name": "Work"}, {"id": cftest.AccountID, "name": "Private"}}
		f.api.Zones = append(f.api.Zones, map[string]any{"id": "zone2", "name": "example.net", "status": "active", "account": map[string]any{"id": cftest.AccountID}})
	})
	f.setup("", "2", "2", "1", "", "", "")
	f.record("setup-several-accounts.txt")
	f.shows("Which account?", "Which domain?", `Account "Private"`, "Done.")
	f.onlyAt(host)
	// It stays in its account without asking again.
	f.setup(keepAll...)
	if strings.Contains(f.out.String(), "Which account?") {
		t.Error("asked for the account again")
	}
	f.api.Edit(func() { f.api.Accounts = f.api.Accounts[:1] })
	f.answer("")
	if err := f.env.Setup(t.Context()); err == nil || !strings.Contains(err.Error(), "another Cloudflare account") {
		t.Errorf("wrong account: %v", err)
	}
}

func TestSignInFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Deny = true
	f.answer("", "") // refused, then the input ends
	if err := f.env.Setup(t.Context()); !errors.Is(err, ErrStopped) {
		t.Errorf("got %v", err)
	}
	f.record("setup-sign-in-refused.txt")
	f.shows("Not connected. Nothing was changed at Cloudflare.")
	if w := f.api.Writes(); len(w) != 0 {
		t.Errorf("changed %v", w)
	}
	// The second choice helps.
	f.setup(withToken...)
	f.shows("Done.")
}
