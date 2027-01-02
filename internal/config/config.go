// Package config holds everything that is personal to one installation. It
// lives in one folder outside the repository.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultListen is where the bridge answers the tunnel.
	DefaultListen = "127.0.0.1:8377"
	// DefaultMetrics is where cloudflared reports whether it is connected.
	DefaultMetrics = "127.0.0.1:8378"
	// DefaultBearCLI is the command line tool inside the Bear app.
	DefaultBearCLI = "/Applications/Bear.app/Contents/MacOS/bearcli"
	// PrivateTag hides a note from agents.
	PrivateTag = "private"
)

// Config is the content of config.json.
type Config struct {
	Listen        string         `json:"listen"`
	TunnelMetrics string         `json:"tunnel_metrics"`
	Host          string         `json:"host"`
	TeamDomain    string         `json:"team_domain"`
	Audience      string         `json:"audience"`
	AllowedEmails []string       `json:"allowed_emails"`
	ServiceTokens []ServiceToken `json:"service_tokens"`
	GuideNoteID   string         `json:"guide_note_id"`
	// SessionDays is how long a sign-in lasts. Setup applies it to Cloudflare.
	SessionDays int `json:"session_days"`
	// ExcludeTags hides notes from agents. Left out of the file it means
	// "private"; an empty list hides nothing.
	ExcludeTags *[]string `json:"exclude_tags,omitempty"`
	// OnlyTags, when not empty, limits agents to notes with these tags.
	OnlyTags   []string   `json:"only_tags,omitempty"`
	BearCLI    string     `json:"bearcli,omitempty"`
	Cloudflare Cloudflare `json:"cloudflare"`
}

// ServiceToken is an unattended caller, such as a bot. Its secret is not here.
type ServiceToken struct {
	Name     string    `json:"name"`
	ID       string    `json:"id"`
	ClientID string    `json:"client_id"`
	Expires  time.Time `json:"expires"`
}

// Cloudflare remembers what setup created, so that it can find it again.
type Cloudflare struct {
	AccountID string `json:"account_id"`
	ZoneID    string `json:"zone_id"`
	AppID     string `json:"app_id"`
	TunnelID  string `json:"tunnel_id"`
	// Worker is the front door. It is empty in a setup from before 1.0, where
	// the address leads straight into the tunnel.
	Worker    string `json:"worker,omitempty"`
	ServiceID string `json:"service_id,omitempty"`
	// Version names the settings that setup applied, so that a newer
	// bear-bridge can tell that they are old.
	Version string `json:"version,omitempty"`
}

// Dir is the folder with all files of one installation.
type Dir string

// DefaultDir is ~/Library/Application Support/bear-bridge.
func DefaultDir() (Dir, error) { return Instance{Name: DefaultName}.Dir() }

func (d Dir) Config() string       { return filepath.Join(string(d), "config.json") }
func (d Dir) TunnelToken() string  { return filepath.Join(string(d), "tunnel-token") }
func (d Dir) TunnelConfig() string { return filepath.Join(string(d), "cloudflared.yml") }
func (d Dir) History() string      { return filepath.Join(string(d), "history") }
func (d Dir) Logs() string         { return filepath.Join(string(d), "logs") }

// Programs has the copies that the background jobs of the app run.
func (d Dir) Programs() string { return filepath.Join(string(d), "programs") }

// Excluded returns the tags that hide a note.
func (c Config) Excluded() []string {
	if c.ExcludeTags == nil {
		return []string{PrivateTag}
	}
	return *c.ExcludeTags
}

// CLI returns the path of bearcli.
func (c Config) CLI() string {
	if c.BearCLI == "" {
		return DefaultBearCLI
	}
	return c.BearCLI
}

// Load reads and checks the config. The server calls it on every request, so
// that a new caller needs no restart. Errors never quote values of the file.
func (d Dir) Load() (Config, error) {
	c, err := d.Read()
	if err != nil {
		return c, err
	}
	return c, c.check()
}

// Read reads the config without checking that it is complete.
func (d Dir) Read() (Config, error) {
	var c Config
	data, err := os.ReadFile(d.Config())
	if errors.Is(err, os.ErrNotExist) {
		return c, fmt.Errorf("no config file, run \"bear-bridge setup\" first: %w", os.ErrNotExist)
	}
	if err != nil {
		return c, errors.New("config file is not readable")
	}
	// A mistyped key must not silently switch a protection off.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, errors.New("config file is not valid: wrong JSON or an unknown key")
	}
	return c, nil
}

func (c Config) check() error {
	// An empty issuer or audience would switch that check off.
	if !strings.HasPrefix(c.TeamDomain, "https://") {
		return errors.New("config: team_domain must start with https://")
	}
	if c.Audience == "" {
		return errors.New("config: audience is empty")
	}
	for _, t := range append(c.Excluded(), c.OnlyTags...) {
		if strings.Trim(t, "# ") == "" || strings.Contains(t, ",") {
			return errors.New("config: a tag in exclude_tags or only_tags is empty or contains a comma")
		}
	}
	for _, t := range c.ServiceTokens {
		if !TokenName.MatchString(t.Name) {
			return errors.New("config: a service token has an invalid name")
		}
	}
	return CheckLoopback(c.Listen)
}

// TokenName is what a service token may be called. The name is in the log.
var TokenName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// CheckLoopback refuses every listen address that is not a literal loopback
// IP with a port. Host names are refused too: what they resolve to can change.
func CheckLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("config: listen must be ip:port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("config: listen must be a loopback IP such as 127.0.0.1")
	}
	return nil
}

// Save writes the config, readable by its owner only.
func (d Dir) Save(c Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return d.WriteSecret(d.Config(), append(data, '\n'))
}

// WriteSecret replaces a file in one step, with mode 600 from the start.
func (d Dir) WriteSecret(path string, data []byte) error {
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(string(d), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(string(d), ".new-*") // created with mode 600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
