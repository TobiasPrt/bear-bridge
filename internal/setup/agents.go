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

// The background jobs. Their labels start with the name of the instance.
const (
	bearJob   = "bear"
	serverJob = "server"
	tunnelJob = "tunnel"
)

// agents are the LaunchAgents, in the order in which they start.
var agents = []struct{ job, what string }{
	{bearJob, "keeps Bear running"},
	{serverJob, "the bridge"},
	{tunnelJob, "the tunnel"},
}

func (e *Env) label(job string) string {
	name := e.Instance.Name
	if name == "" {
		name = config.DefaultName
	}
	return name + "." + job
}

func (e *Env) agentFile(job string) string { return filepath.Join(e.AgentsDir, e.label(job)+".plist") }

// renderAgent writes the file of one job. quic is for a tunnel behind the front
// door, which works only with it.
func (e *Env) renderAgent(job string, c config.Config, cloudflared string, quic bool) ([]byte, error) {
	tmpl, err := template.ParseFS(files.Deploy, "deploy/"+job+".plist")
	if err != nil {
		return nil, err
	}
	escaped := func(v string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(v)) // a Buffer takes everything
		return b.String()
	}
	variables := map[string]string{}
	for k, v := range e.Instance.Variables() {
		variables[k] = escaped(v)
	}
	cloudflared = e.jobPath(cloudflared)
	values := map[string]any{"QUIC": quic, "Variables": variables, "App": ""}
	if e.Bundle != "" {
		values["App"] = AppID
	}
	for k, v := range map[string]string{
		"Label":  e.label(job),
		"Bridge": e.Bridge, "Cloudflared": cloudflared, "Dir": string(e.Dir), "Logs": e.Dir.Logs(),
		"TunnelConfig": e.Dir.TunnelConfig(), "TunnelToken": e.Dir.TunnelToken(), "Metrics": c.TunnelMetrics,
		"Path": filepath.Dir(cloudflared) + ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin",
	} {
		values[k] = escaped(v)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// installAgents writes the LaunchAgents and (re)starts them, so that a new
// version and a changed config take effect.
func (e *Env) installAgents(ctx context.Context, c config.Config, cloudflared string, quic bool) error {
	p, err := e.installPrograms()
	defer p.keep()
	if err != nil {
		return fmt.Errorf("the programs could not be copied to %s: %w", short(e.Dir.Programs()), err)
	}
	return e.writeAndStart(ctx, c, cloudflared, quic)
}

func (e *Env) writeAndStart(ctx context.Context, c config.Config, cloudflared string, quic bool) error {
	for _, dir := range []string{e.AgentsDir, e.Dir.Logs()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	for _, a := range agents {
		if err := e.writeAgent(a.job, c, cloudflared, quic); err != nil {
			return err
		}
	}
	var failed []error
	for _, a := range agents {
		if err := e.startAgent(ctx, a.job); err != nil {
			failed = append(failed, fmt.Errorf("%s (%s): %w", e.label(a.job), a.what, err))
		}
	}
	return errors.Join(failed...)
}

func (e *Env) writeAgent(job string, c config.Config, cloudflared string, quic bool) error {
	data, err := e.renderAgent(job, c, cloudflared, quic)
	if err != nil {
		return err
	}
	return os.WriteFile(e.agentFile(job), data, 0o600)
}

// startTries is how often launchd is asked to start a job, once a second. It
// refuses while the old one is still stopping. That can take as long as the
// ExitTimeOut in the job's file, so this is more than twice as long.
const startTries = 45

// stopAgent stops a job. One that is not loaded is fine.
func (e *Env) stopAgent(ctx context.Context, job string) {
	_, _ = e.Run(ctx, "/bin/launchctl", "bootout", fmt.Sprintf("gui/%d/%s", e.UID, e.label(job)))
}

// isLoaded says whether launchd has the job.
func (e *Env) isLoaded(ctx context.Context, job string) bool {
	_, err := e.Run(ctx, "/bin/launchctl", "print", fmt.Sprintf("gui/%d/%s", e.UID, e.label(job)))
	return err == nil
}

func (e *Env) startAgent(ctx context.Context, job string) error {
	e.stopAgent(ctx, job)
	var out []byte
	var err error
	for range startTries {
		if out, err = e.Run(ctx, "/bin/launchctl", "bootstrap", fmt.Sprintf("gui/%d", e.UID), e.agentFile(job)); err == nil {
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
	e.start("restart", "", nil)
	for _, a := range agents {
		if _, err := os.Stat(e.agentFile(a.job)); err != nil {
			return fmt.Errorf("%s is not installed, run \"bear-bridge setup\" first", e.label(a.job))
		}
	}
	e.UI.Gap()
	var failed []string
	for _, a := range agents {
		label := e.label(a.job)
		if err := e.waiting("job_"+a.job, "Restart "+label, func() error { return e.startAgent(ctx, a.job) }); err != nil {
			e.warn("job_"+a.job, "%s (%s): %s", label, a.what, err)
			failed = append(failed, label)
			continue
		}
		e.done("job_"+a.job, "%s restarted (%s)", label, a.what)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%s did not start, run \"bear-bridge restart\" again", strings.Join(failed, ", "))
	}
	e.finish(nil)
	return nil
}
