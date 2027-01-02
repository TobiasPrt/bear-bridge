package cloudflare_test

import (
	"strings"
	"testing"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
)

func TestNames(t *testing.T) {
	c := &cloudflare.Client{}
	long := strings.Repeat("a", 60) + ".example.com"
	for host, want := range map[string]string{"bear.example.com": "bear-bridge-bear-example-com", "bear.my-name.workers.dev": "bear"} {
		if got := c.DoorOf("a", "z", host); got.Script != want || cloudflare.IsFree(host) != (got.Zone == "") {
			t.Errorf("%s: %+v", host, got)
		}
	}
	if s := c.DoorOf("a", "z", long).Script; len(s) > 63 || !cloudflare.IsLabel(s) || s == c.DoorOf("a", "z", "a"+long[2:]).Script {
		t.Errorf("long name: %s", s)
	}
	for _, s := range []string{"", "-a", "a-", "A", "a.b", "ä", strings.Repeat("a", 64)} {
		if cloudflare.IsLabel(s) {
			t.Errorf("%q is accepted", s)
		}
	}
}
