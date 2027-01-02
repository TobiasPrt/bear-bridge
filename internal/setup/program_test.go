package setup

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
)

// program runs a command like the app does. reply gets every event and returns
// the lines to send back. The events are returned.
func (f *fixture) program(name string, command func() error, reply func(event object) []any) (events []object) {
	f.t.Helper()
	toCommand, answers := io.Pipe()
	output, fromCommand := io.Pipe()
	wire := NewWire(toCommand, fromCommand)
	ui, in := f.env.UI, f.env.In
	f.env.Talk(wire)
	f.env.In = bufio.NewReader(strings.NewReader("")) // nothing may read from here
	f.env.OpenURL = func(string) error { f.t.Error("the command opened a page itself"); return nil }
	defer func() { f.env.App, f.env.UI, f.env.In, f.env.OpenURL = nil, ui, in, f.browse }()
	go func() {
		if err := command(); err != nil {
			wire.End(err)
		}
		fromCommand.Close()
	}()
	var record strings.Builder
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		var event object
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
			f.t.Fatalf("not JSON: %s", lines.Bytes())
		}
		record.WriteString("< " + lines.Text() + "\n")
		events = append(events, event)
		for _, answer := range reply(event) {
			if answer == nil {
				answers.Close()
				continue
			}
			line, ok := answer.(string)
			if !ok {
				line = mustJSON(answer)
			}
			record.WriteString("> " + line + "\n")
			go io.WriteString(answers, line+"\n")
		}
	}
	answers.Close()
	f.pages.Wait()
	if dir := os.Getenv("BEAR_TRANSCRIPTS"); dir != "" {
		text := strings.ReplaceAll(record.String(), string(f.env.Dir), "/Users/you/Library/Application Support/bear-bridge")
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(text), 0o600); err != nil {
			f.t.Error(err)
		}
	}
	if len(events) == 0 || events[len(events)-1]["event"] != "end" {
		f.t.Fatalf("no end: %v", events)
	}
	if n := len(slices.DeleteFunc(slices.Clone(events), func(e object) bool { return e["event"] != "end" })); n != 1 {
		f.t.Errorf("%d ends", n)
	}
	return events
}

// clicks answers each question with the given answers, in order, then with the
// preset. It opens pages like the app.
func (f *fixture) clicks(answers map[string][]any) func(object) []any {
	return func(event object) []any {
		id, _ := event["id"].(string)
		switch event["event"] {
		case "open":
			f.pages.Go(func() { _ = f.browse(event["url"].(string)) })
		case "question":
			if list := answers[id]; len(list) > 0 {
				answers[id] = list[1:]
				if group, ok := list[0].([]any); ok {
					return group
				}
				return []any{list[0]}
			}
			return []any{object{"id": id, "answer": event["preset"]}}
		case "checked":
			if list := answers["after "+id]; len(list) > 0 {
				answers["after "+id] = list[1:]
				return []any{list[0]}
			}
		}
		return nil
	}
}

func last(events []object) object { return events[len(events)-1] }

func (f *fixture) ended(events []object, code string) {
	f.t.Helper()
	end := last(events)
	e, _ := end["error"].(object)
	if got, _ := e["code"].(string); got != code || end["ok"] != (code == "") {
		f.t.Errorf("end: %v, want %q", end, code)
	}
}

func questions(events []object) (ids []string) {
	for _, e := range events {
		if e["event"] == "question" {
			id := e["id"].(string)
			if e["error"] != nil {
				id += "!"
			}
			ids = append(ids, id)
		}
	}
	return ids
}

func TestProgramSetup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() { f.api.Scripts["bear"] = &cftest.Script{Meta: map[string]any{}} })
	events := f.program("setup", func() error { return f.env.Setup(t.Context()) }, f.clicks(map[string][]any{
		// The person types, and the app asks at once whether the address is free.
		"address": {
			object{"id": "address", "check": free},
			object{"id": "address", "answer": "notes." + cftest.Subdomain + ".workers.dev"},
		},
		"after address": {
			object{"id": "address", "check": "notes." + cftest.Subdomain + ".workers.dev"},
			object{"id": "address", "answer": "notes." + cftest.Subdomain + ".workers.dev"},
		},
		// Back from the second page and on again, a wrong answer, then days as a number.
		"email":        {object{"id": "email", "back": true}, object{"id": "email", "answer": "nobody"}},
		"session_days": {"no JSON", object{"id": "other", "answer": "x"}, object{"id": "session_days", "answer": 90}},
	}))
	f.ended(events, "")
	if got, want := questions(events), []string{"sign_in", "address", "email", "address", "email", "email!", "session_days", "session_days!", "session_days!"}; !slices.Equal(got, want) {
		t.Errorf("questions: %v\nwant:      %v", got, want)
	}
	result := last(events)["result"].(object)
	if result["address"] != "https://notes.example-name.workers.dev/mcp" || result["works"] != true {
		t.Errorf("result: %v", result)
	}
	if c := f.config(); c.SessionDays != 90 || c.AllowedEmails[0] != email {
		t.Errorf("config: %+v", c)
	}
	var checked, steps []string
	states := map[string]string{}
	for _, e := range events {
		switch e["event"] {
		case "start":
			if e["protocol"] != 1.0 || e["command"] != "setup" || e["again"] != false {
				t.Errorf("start: %v", e)
			}
		case "checked":
			checked = append(checked, mustJSON(e))
		case "step":
			steps = append(steps, e["id"].(string))
		case "check":
			states[e["id"].(string)] = e["state"].(string)
		case "question":
			if e["id"] == "address" && mustJSON([]any{e["kind"], e["subdomain"], e["domains"], e["preset"]}) != `["address","example-name",["example.com"],"bear.example-name.workers.dev"]` && e["preset"] != "notes.example-name.workers.dev" {
				t.Errorf("address: %v", e)
			}
		}
	}
	if len(checked) != 2 || !strings.Contains(checked[0], `"ok":false`) || !strings.Contains(checked[0], "Already used") || !strings.Contains(checked[1], `"ok":true`) {
		t.Errorf("checked: %v", checked)
	}
	if !slices.Equal(steps, []string{"mac", "cloudflare", "choices", "install", "test"}) {
		t.Errorf("steps: %v", steps)
	}
	for id, state := range states {
		if state != stateDone {
			t.Errorf("%s ends with %s", id, state)
		}
	}
	for _, id := range []string{"bear_installed", "bear_readable", "awake", "cloudflared", "sign_in", "account", "zero_trust", "address", "line", "login", "guide", "start", "door", "local", "line_test", "public", "way"} {
		if states[id] == "" {
			t.Errorf("no state of %s", id)
		}
	}
	if strings.Contains(mustJSON(events), "made-up-sign-in-token") || strings.Contains(mustJSON(events), cftest.TunnelKey) {
		t.Error("a secret was sent")
	}
	f.closed()
}

func TestProgramStops(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		id     string
		answer any // nil closes the input, as when the app quits
	}{
		"cancel a question":  {"address", object{"id": "address", "cancel": true}},
		"the app quits":      {"email", nil},
		"cancel without id":  {"session_days", object{"cancel": true}},
		"quits at the start": {"sign_in", nil},
		"cancel the sign-in": {"sign_in", object{"cancel": true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			events := f.program("stop-"+strings.ReplaceAll(name, " ", "-"), func() error { return f.env.Setup(t.Context()) }, f.clicks(map[string][]any{tt.id: {[]any{tt.answer}}}))
			f.ended(events, "stopped")
			if w := f.api.Writes(); len(w) != 0 {
				t.Errorf("changed %v", w)
			}
			f.closed()
		})
	}

	// While it waits for the browser, the app can stop that and try again.
	f := newFixture(t)
	opened := 0
	inner := f.clicks(map[string][]any{})
	events := f.program("sign-in-again", func() error { return f.env.Setup(t.Context()) }, func(e object) []any {
		if e["event"] == "open" {
			if opened++; opened == 1 {
				return []any{object{"cancel": true}}
			}
		}
		return inner(e)
	})
	f.ended(events, "")
	if got := questions(events); got[0] != "sign_in" || got[1] != "sign_in" {
		t.Errorf("questions: %v", got)
	}
	f.closed()
}

// The person adds a domain while the question waits.
func TestProgramLooksAgain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	zones := f.api.Zones
	f.api.Edit(func() { f.api.Zones = nil })
	var offered []string
	clicks := f.clicks(map[string][]any{"address": {object{"id": "address", "again": true}}})
	events := f.program("setup-again", func() error { return f.env.Setup(t.Context()) }, func(e object) []any {
		if e["event"] == "question" && e["id"] == "address" {
			offered = append(offered, mustJSON(e["domains"]))
			f.api.Edit(func() { f.api.Zones = zones })
		}
		return clicks(e)
	})
	f.ended(events, "")
	if want := []string{`[]`, `["example.com"]`}; !slices.Equal(offered, want) {
		t.Errorf("domains: %v, want %v", offered, want)
	}
}

// In an account without a name for free addresses, the app gets one to start
// with, and hears at once whether the name on its screen is free.
func TestProgramName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() {
		f.api.Sub, f.api.Zones = "", nil
		f.api.Taken["somebody"], f.api.Taken["race"] = true, true
		f.api.Fail["GET /workers/subdomains/race"] = http.StatusInternalServerError
		f.api.Fail["GET /workers/subdomains/unknown"] = http.StatusForbidden // any other answer
	})
	check := func(host string) object { return object{"id": "address", "check": host} }
	clicks := f.clicks(map[string][]any{
		"address":       {check("bear.somebody.workers.dev"), object{"id": "address", "answer": "bear.race.workers.dev"}},
		"after address": {check("bear.unknown.workers.dev"), check("bear.race.workers.dev"), check("bear.free-name.workers.dev"), object{"id": "address", "answer": "bear.race.workers.dev"}},
	})
	var asked []object
	var checked []string
	events := f.program("setup-name", func() error { return f.env.Setup(t.Context()) }, func(e object) []any {
		switch {
		case e["event"] == "question" && e["id"] == "address":
			asked = append(asked, e)
			if len(asked) == 2 {
				return []any{object{"id": "address", "answer": "bear." + e["suggestion"].(string) + ".workers.dev"}}
			}
		case e["event"] == "checked":
			checked = append(checked, fmt.Sprintf("%v %v %v %v", e["value"], e["ok"], e["unsure"] == true, e["error"]))
		}
		return clicks(e)
	})
	f.ended(events, "")
	want := []string{
		"bear.somebody.workers.dev false false That name is taken. Try another one",
		"bear.unknown.workers.dev true true <nil>",
		"bear.race.workers.dev true true <nil>",
		"bear.free-name.workers.dev true false <nil>",
	}
	if !slices.Equal(checked, want) {
		t.Errorf("checked: %q", checked)
	}
	if len(asked) != 2 {
		t.Fatalf("asked %d times: %v", len(asked), asked)
	}
	first, _ := asked[0]["suggestion"].(string)
	second, _ := asked[1]["suggestion"].(string)
	if !suggested.MatchString(first) || !suggested.MatchString(second) || first == second {
		t.Errorf("suggested %q and %q", first, second)
	}
	if asked[1]["taken"] != "race" || asked[1]["error"] != `The name "race" is taken. Here is another one` {
		t.Errorf("after the name was taken: %v", asked[1])
	}
	f.onlyAt("bear." + second + ".workers.dev")
}

func TestProgramOtherCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	none := map[string][]any{}

	events := f.program("doctor-not-installed", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(none))
	f.ended(events, "problems")
	events = f.program("remove-not-installed", func() error { f.env.Dir = f.env.Dir + "-none"; return f.env.Remove(t.Context()) }, f.clicks(none))
	f.ended(events, "not_installed")
	f.env.Dir = f.env.Dir[:len(f.env.Dir)-len("-none")]

	// Is this Mac ready?
	f.sleeps = "15"
	events = f.program("check", func() error { return f.env.Check(t.Context()) }, f.clicks(none))
	f.ended(events, "")
	states := map[string]any{}
	for _, e := range events {
		if e["event"] == "check" {
			states[e["id"].(string)] = e["state"]
		}
	}
	if got := mustJSON(states); got != `{"awake":"warning","bear_installed":"done","bear_lock":"done","bear_pro":"done","bear_readable":"done","cloudflared":"done","icloud":"done"}` {
		t.Errorf("states: %s", got)
	}
	// What macOS does not say is not fine.
	f.sleeps = "?"
	events = f.program("check-unknown", func() error { return f.env.Check(t.Context()) }, f.clicks(none))
	f.ended(events, "")
	if !slices.ContainsFunc(events, func(e object) bool {
		return e["id"] == "awake" && e["state"] == stateUnknown && e["reason"] == reasonMissing && e["fix"] != nil
	}) {
		t.Errorf("awake is not unknown: %v", events)
	}
	f.sleeps = "0"
	f.env.Look = func(string) (string, error) { return "", errors.New("none") }
	events = f.program("check-problem", func() error { return f.env.Check(t.Context()) }, f.clicks(none))
	f.ended(events, "problems")
	f.env.Look = func(string) (string, error) { return "/opt/homebrew/bin/cloudflared", nil }

	f.setup(onFreeAddress...)
	events = f.program("doctor", func() error { return f.env.Doctor(t.Context(), false) }, f.clicks(none))
	f.ended(events, "")
	if r := last(events)["result"].(object); r["address"] != "https://"+free+"/mcp" || r["update"] != false {
		t.Errorf("result: %v", r)
	}

	events = f.program("token-add", func() error { return f.env.TokenAdd(t.Context(), "") }, f.clicks(map[string][]any{
		"bot": {object{"id": "bot", "answer": "My Bot"}, object{"id": "bot", "answer": "my-bot"}},
	}))
	f.ended(events, "")
	r := last(events)["result"].(object)
	if r["client_secret"] != cftest.Secret || r["name"] != "my-bot" || r["address"] != "https://"+free+"/mcp" || !strings.HasPrefix(r["client_id"].(string), "made-up-client-") {
		t.Errorf("result: %v", r)
	}
	events = f.program("token-list", func() error { return f.env.TokenList(t.Context()) }, f.clicks(none))
	f.ended(events, "")
	if got := mustJSON(last(events)["result"]); !strings.Contains(got, `"ends_soon":false`) || !strings.Contains(got, `"name":"my-bot"`) || strings.Contains(got, "secret") {
		t.Errorf("bots: %s", got)
	}
	events = f.program("token-remove", func() error { return f.env.TokenRemove(t.Context(), "my-bot") }, f.clicks(none))
	f.ended(events, "")
	events = f.program("restart", func() error { return f.env.Restart(t.Context()) }, f.clicks(none))
	f.ended(events, "")

	events = f.program("remove", func() error { return f.env.Remove(t.Context()) }, f.clicks(map[string][]any{
		"remove": {object{"id": "remove", "answer": "keep_history"}},
	}))
	f.ended(events, "")
	if got := last(events)["result"].(object)["history"]; got != f.env.Dir.History() {
		t.Errorf("kept: %v", got)
	}
	f.gone()
}

// What a person and a program get comes from the same steps.
func TestProgramUpgradeGoesBack(t *testing.T) {
	t.Parallel()
	f := oldFixture(t)
	f.noUDP = true
	events := f.program("upgrade-goes-back", func() error { return f.env.Setup(t.Context()) }, f.clicks(map[string][]any{}))
	f.ended(events, "moved_back")
	f.botReaches("after the way back")
}

func TestTokenListAndCheckInATerminal(t *testing.T) {
	t.Parallel()
	f := oldFixture(t)
	f.answer()
	if err := f.env.TokenList(t.Context()); err != nil {
		t.Error(err)
	}
	f.shows("my-bot", "until 1 January 2099")
	f.record("token-list.txt")
	f.answer()
	if err := f.env.Check(t.Context()); err != nil {
		t.Error(err)
	}
	f.shows("✓ Bear is installed", "✓ This Mac stays awake", "✓ Bear Pro is active", "✓ iCloud sync is on", "✓ Bear's app lock is off")
	f.record("check.txt")
}

// A sign-in that may only edit Workers cannot make the front door. The failed
// step says so, and that it is worth a report.
func TestProgramSignInLacksAPermission(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.api.Edit(func() { f.api.Lacks = "workers-scripts.admin" })
	events := f.program("setup-lacks-permission", func() error { return f.env.Setup(t.Context()) }, f.clicks(map[string][]any{}))
	f.ended(events, "not_allowed")
	e := lastCheck(events, "door")
	if said, _ := e["error"].(string); e["state"] != stateFailed || !strings.Contains(said, "missing a permission") || !strings.Contains(said, "report it") ||
		!strings.Contains(said, "No access to the specified resource") || strings.Contains(said, "\n") {
		t.Errorf("door: %v", e)
	}
	f.closed()

	// An API token has another permission, which is enough.
	f.setup(append([]string{"2", cftest.Token}, onFreeAddress[1:]...)...)
}
