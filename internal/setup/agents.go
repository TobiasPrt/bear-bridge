package setup

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	files "github.com/TobiasPrt/bear-bridge"
	"github.com/TobiasPrt/bear-bridge/internal/config"
)

const (
	serverLabel = "bear-bridge.server"
	tunnelLabel = "bear-bridge.tunnel"
)

// agents are the LaunchAgents, in the order in which they start.
var agents = []struct{ file, label, what string }{
	{"bear.plist", "bear-bridge.bear", "keeps Bear running"},
	{"server.plist", serverLabel, "the bridge"},
	{"tunnel.plist", tunnelLabel, "the tunnel"},
}

func (e *Env) agentFile(label string) string { return filepath.Join(e.AgentsDir, label+".plist") }

func (e *Env) renderAgent(file string, c config.Config, cloudflared string) ([]byte, error) {
	tmpl, err := template.ParseFS(files.Deploy, "deploy/"+file)
	if err != nil {
		return nil, err
	}
	values := map[string]string{
		"Bridge": e.Bridge, "Cloudflared": cloudflared, "Dir": string(e.Dir), "Logs": e.Dir.Logs(),
		"TunnelConfig": e.Dir.TunnelConfig(), "TunnelToken": e.Dir.TunnelToken(), "Metrics": c.TunnelMetrics,
		"Path": filepath.Dir(cloudflared) + ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin",
	}
	for k, v := range values {
		var b bytes.Buffer
		if err := xml.EscapeText(&b, []byte(v)); err != nil {
			return nil, err
		}
		values[k] = b.String()
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// installAgents writes the LaunchAgents and (re)starts them, so that a new
// version and a changed config take effect.
func (e *Env) installAgents(ctx context.Context, c config.Config, cloudflared string) error {
	for _, dir := range []string{e.AgentsDir, e.Dir.Logs()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	for _, a := range agents {
		data, err := e.renderAgent(a.file, c, cloudflared)
		if err != nil {
			return err
		}
		if err := os.WriteFile(e.agentFile(a.label), data, 0o600); err != nil {
			return err
		}
	}
	var failed []error
	for _, a := range agents {
		if err := e.startAgent(ctx, a.label); err != nil {
			failed = append(failed, fmt.Errorf("%s (%s): %w", a.label, a.what, err))
		}
	}
	return errors.Join(failed...)
}

// startTries is how often launchd is asked to start a job, once a second. It
// refuses while the old one is still stopping. That can take as long as the
// ExitTimeOut in the job's file, so this is more than twice as long.
const startTries = 45

func (e *Env) startAgent(ctx context.Context, label string) error {
	domain := fmt.Sprintf("gui/%d", e.UID)
	_, _ = e.Run(ctx, "/bin/launchctl", "bootout", domain+"/"+label) // not loaded is fine
	var out []byte
	var err error
	for range startTries {
		if out, err = e.Run(ctx, "/bin/launchctl", "bootstrap", domain, e.agentFile(label)); err == nil {
			return nil
		}
		e.Sleep(time.Second)
	}
	reason, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n") // below it is advice that does not fit
	return fmt.Errorf("launchd did not start it: %s", reason)
}

// Restart restarts everything, for example after an update. When one job does
// not start, the others are restarted all the same.
func (e *Env) Restart(ctx context.Context) error {
	for _, a := range agents {
		if _, err := os.Stat(e.agentFile(a.label)); err != nil {
			return fmt.Errorf("%s is not installed, run \"bear-bridge setup\" first", a.label)
		}
	}
	e.UI.Gap()
	var failed []string
	for _, a := range agents {
		if err := e.waiting("Restart "+a.label, func() error { return e.startAgent(ctx, a.label) }); err != nil {
			e.UI.Warn("%s (%s): %s", a.label, a.what, err)
			failed = append(failed, a.label)
			continue
		}
		e.UI.Done("%s restarted (%s)", a.label, a.what)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%s did not start, run \"bear-bridge restart\" again", strings.Join(failed, ", "))
	}
	e.UI.End()
	return nil
}
