package config

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// DefaultName is in the name of everything that belongs to bear-bridge: its
// folder, its background jobs and what it makes at Cloudflare.
const DefaultName = "bear-bridge"

// Instance keeps a complete test setup apart from a real one on the same Mac
// and in the same Cloudflare account. CONTRIBUTING.md explains it.
type Instance struct {
	Name            string
	Listen, Metrics string
	// Cloudflare is the address of a stand-in, such as http://127.0.0.1:9000.
	// Empty means the real one.
	Cloudflare string
	// Cloudflared replaces the tunnel program. Only with a stand-in.
	Cloudflared string
	// Mac is a folder that stands in for this Mac: Bear's settings are read from
	// there, and programs in its folder "bin" replace those of macOS. Only with a
	// stand-in.
	Mac string
}

// The variables that make a test setup. They have no effect one by one: without
// the name, nothing else counts.
const (
	envName        = "BEAR_BRIDGE_TEST"             // letters, digits and hyphens
	envPort        = "BEAR_BRIDGE_TEST_PORT"        // the first of two ports
	envCloudflare  = "BEAR_BRIDGE_TEST_CLOUDFLARE"  // the stand-in
	envCloudflared = "BEAR_BRIDGE_TEST_CLOUDFLARED" // the stand-in of the tunnel program
	envMac         = "BEAR_BRIDGE_TEST_MAC"         // the folder that stands in for this Mac
)

// InstanceFrom reads the instance from the environment.
func InstanceFrom(getenv func(string) string) (Instance, error) {
	i := Instance{Name: DefaultName, Listen: DefaultListen, Metrics: DefaultMetrics}
	name := getenv(envName)
	if name == "" {
		if getenv(envCloudflare) != "" || getenv(envCloudflared) != "" || getenv(envMac) != "" || getenv(envPort) != "" {
			return i, errors.New(envName + " is missing: a test setup needs a name of its own")
		}
		return i, nil
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,15}$`).MatchString(name) {
		return i, errors.New(envName + " must be up to 16 small letters, digits and hyphens")
	}
	i.Name = DefaultName + "-test-" + name
	port := 18377
	if p := getenv(envPort); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1024 || n > 65534 {
			return i, errors.New(envPort + " must be a port from 1024 to 65534")
		}
		port = n
	}
	i.Listen = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	i.Metrics = net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1))
	if i.Cloudflare = getenv(envCloudflare); i.Cloudflare != "" {
		u, err := url.Parse(i.Cloudflare)
		if err != nil || u.Scheme != "http" || u.Path != "" || CheckLoopback(u.Host) != nil {
			return i, errors.New(envCloudflare + " must be like http://127.0.0.1:9000")
		}
		i.Cloudflared = getenv(envCloudflared)
		if i.Mac = getenv(envMac); i.Mac != "" && !filepath.IsAbs(i.Mac) {
			return i, errors.New(envMac + " must be a full path")
		}
	} else if getenv(envCloudflared) != "" || getenv(envMac) != "" {
		return i, errors.New(envCloudflared + " and " + envMac + " need " + envCloudflare)
	}
	return i, nil
}

// Test says whether this is a test setup.
func (i Instance) Test() bool { return i.Name != DefaultName }

// Dir is the default folder of the instance.
func (i Instance) Dir() (Dir, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return Dir(filepath.Join(home, "Library", "Application Support", i.Name)), nil
}

// Variables are what the background jobs of a test setup need to know.
func (i Instance) Variables() map[string]string {
	if !i.Test() {
		return nil
	}
	v := map[string]string{envName: i.Name[len(DefaultName+"-test-"):]}
	if i.Cloudflare != "" {
		v[envCloudflare] = i.Cloudflare
	}
	if i.Mac != "" {
		v[envMac] = i.Mac
	}
	return v
}

// HTTP returns a client that does not follow redirects. In a test setup with a
// stand-in, everything outside this Mac goes there.
func (i Instance) HTTP(timeout time.Duration) *http.Client {
	c := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if i.Cloudflare != "" {
		c.Transport = standIn(i.Cloudflare)
	}
	return c
}

type standIn string

func (s standIn) RoundTrip(r *http.Request) (*http.Response, error) {
	if CheckLoopback(r.URL.Host) == nil {
		return http.DefaultTransport.RoundTrip(r)
	}
	to, err := url.Parse(string(s))
	if err != nil {
		return nil, err
	}
	out := r.Clone(r.Context())
	out.Host = r.URL.Host
	out.URL.Scheme, out.URL.Host = to.Scheme, to.Host
	return http.DefaultTransport.RoundTrip(out)
}
