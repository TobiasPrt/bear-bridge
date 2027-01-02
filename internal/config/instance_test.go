package config

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func instance(t *testing.T, vars map[string]string) (Instance, error) {
	t.Helper()
	return InstanceFrom(func(s string) string { return vars[s] })
}

func TestInstance(t *testing.T) {
	real, err := instance(t, nil)
	if err != nil || real.Test() || real.Name != "bear-bridge" || real.Listen != DefaultListen || real.Metrics != DefaultMetrics || real.Variables() != nil {
		t.Errorf("without variables: %+v %v", real, err)
	}
	vars := map[string]string{"BEAR_BRIDGE_TEST": "one", "BEAR_BRIDGE_TEST_PORT": "20000", "BEAR_BRIDGE_TEST_CLOUDFLARE": "http://127.0.0.1:9000", "BEAR_BRIDGE_TEST_CLOUDFLARED": "/x", "BEAR_BRIDGE_TEST_MAC": "/mac"}
	one, err := instance(t, vars)
	if err != nil || !one.Test() || one.Name != "bear-bridge-test-one" || one.Listen != "127.0.0.1:20000" || one.Metrics != "127.0.0.1:20001" || one.Cloudflared != "/x" || one.Mac != "/mac" {
		t.Errorf("test setup: %+v %v", one, err)
	}
	a, _ := real.Dir()
	b, _ := one.Dir()
	if a == b || !strings.HasSuffix(string(b), "/bear-bridge-test-one") {
		t.Errorf("folders: %s, %s", a, b)
	}
	// The background jobs are the same instance again.
	if again, err := instance(t, one.Variables()); err != nil || again.Name != one.Name || again.Cloudflare != one.Cloudflare || again.Mac != one.Mac {
		t.Errorf("in a background job: %+v %v", again, err)
	}

	for name, vars := range map[string]map[string]string{
		"no name":               {"BEAR_BRIDGE_TEST_CLOUDFLARE": "http://127.0.0.1:9000"},
		"only a port":           {"BEAR_BRIDGE_TEST_PORT": "9000"},
		"a path as name":        {"BEAR_BRIDGE_TEST": "../x"},
		"another computer":      {"BEAR_BRIDGE_TEST": "x", "BEAR_BRIDGE_TEST_CLOUDFLARE": "http://192.0.2.1:9000"},
		"a path in the address": {"BEAR_BRIDGE_TEST": "x", "BEAR_BRIDGE_TEST_CLOUDFLARE": "http://127.0.0.1:9000/x"},
		"cloudflared alone":     {"BEAR_BRIDGE_TEST": "x", "BEAR_BRIDGE_TEST_CLOUDFLARED": "/x"},
		"a Mac alone":           {"BEAR_BRIDGE_TEST": "x", "BEAR_BRIDGE_TEST_MAC": "/x"},
		"a Mac somewhere":       {"BEAR_BRIDGE_TEST": "x", "BEAR_BRIDGE_TEST_CLOUDFLARE": "http://127.0.0.1:9000", "BEAR_BRIDGE_TEST_MAC": "x"},
		"no port":               {"BEAR_BRIDGE_TEST": "x", "BEAR_BRIDGE_TEST_PORT": "80"},
	} {
		if i, err := instance(t, vars); err == nil {
			t.Errorf("%s: no error, %+v", name, i)
		}
	}
}

// With a stand-in nothing leaves this Mac.
func TestStandInGetsEverything(t *testing.T) {
	stand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Host+r.URL.Path) }))
	defer stand.Close()
	client := Instance{Name: "x", Cloudflare: stand.URL}.HTTP(5 * time.Second)
	for _, want := range []string{"api.cloudflare.com/client/v4/user", "team.cloudflareaccess.com/cdn-cgi/access/certs"} {
		res, err := client.Get("https://" + want)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
