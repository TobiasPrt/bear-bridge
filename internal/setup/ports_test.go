package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// usesPorts checks the config, both running jobs and the tunnel's target.
func (f *fixture) usesPorts(listen, metrics string) {
	f.t.Helper()
	c := f.config()
	if c.Listen != listen || c.TunnelMetrics != metrics {
		f.t.Errorf("config has %s and %s, want %s and %s", c.Listen, c.TunnelMetrics, listen, metrics)
	}
	if f.holder(listen) != serverLabel || f.holder(metrics) != tunnelLabel {
		f.t.Errorf("the jobs listen on %v, want %s and %s", f.ports, listen, metrics)
	}
	f.api.Edit(func() {
		_, port, _ := net.SplitHostPort(listen)
		if got := mustJSON(f.api.Services); len(f.api.Services) != 1 || !strings.Contains(got, `"http_port":`+port+`,`) {
			f.t.Errorf("private line: %s", got)
		}
	})
}

func TestSetupPicksFreePorts(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		foreign         []string
		listen, metrics string
	}{
		"both taken":    {[]string{"127.0.0.1:8377", "127.0.0.1:8378"}, "127.0.0.1:8379", "127.0.0.1:8380"},
		"bridge taken":  {[]string{"127.0.0.1:8377"}, "127.0.0.1:8379", "127.0.0.1:8378"},
		"metrics taken": {[]string{"127.0.0.1:8378", "127.0.0.1:8379"}, "127.0.0.1:8377", "127.0.0.1:8380"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			for _, addr := range tt.foreign {
				f.foreign[addr] = true
			}
			f.setup(onOwnDomain...)
			f.record("setup-" + strings.ReplaceAll(name, " ", "-") + ".txt")
			f.shows("is used by another program, so the", "Done.")
			f.usesPorts(tt.listen, tt.metrics)

			// The jobs hold the new ports now: the next run keeps them.
			f.api.Writes()
			f.setup(keepAll...)
			f.usesPorts(tt.listen, tt.metrics)
			if w := f.wrote(); len(w) != 0 || strings.Contains(f.out.String(), "another program") {
				t.Errorf("the second run changed %v\n%s", w, f.out)
			}
		})
	}
}

// A saved config names ports that another program holds, and the jobs crash.
func TestSetupMovesSavedPorts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setup(onOwnDomain...)
	f.usesPorts(config.DefaultListen, config.DefaultMetrics)
	f.foreign[config.DefaultListen], f.foreign[config.DefaultMetrics] = true, true

	f.answer()
	if err := f.env.Doctor(t.Context(), false); !errors.Is(err, ErrProblems) {
		t.Errorf("doctor: %v", err)
	}
	f.record("doctor-ports-taken.txt")
	f.shows("strangers: another program uses port 8377", "connected: another program uses port 8378", "→ run: bear-bridge setup (it picks a free port)")
	if strings.Contains(f.out.String(), "restart") {
		t.Errorf("doctor advises a restart:\n%s", f.out)
	}

	f.setup(keepAll...)
	f.record("setup-saved-ports-taken.txt")
	f.shows("Port 8377 is used by another program, so the bridge gets port 8379", "Port 8378 is used by another program, so the tunnel gets port 8380", "Done.")
	f.usesPorts("127.0.0.1:8379", "127.0.0.1:8380")
	f.answer()
	if err := f.env.Doctor(t.Context(), false); err != nil {
		t.Errorf("doctor after setup: %v\n%s", err, f.out)
	}
}

func TestSetupPortTakenMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.env.OpenURL = func(u string) error { f.foreign[config.DefaultMetrics] = true; return f.browse(u) }
	f.setup(onOwnDomain...)
	f.shows("another program took a port", "it picks a free port: bear-bridge setup")
	if strings.Contains(f.out.String(), "Wait two minutes") || strings.Contains(f.out.String(), "Done.") {
		t.Errorf("wrong advice:\n%s", f.out)
	}
}

func TestSamePortTwice(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.env.Dir.Save(config.Config{BearCLI: f.bear.Path, Listen: "127.0.0.1:9000", TunnelMetrics: "127.0.0.1:9000"}); err != nil {
		t.Fatal(err)
	}
	f.setup(onOwnDomain...)
	f.usesPorts("127.0.0.1:9001", "127.0.0.1:9000")
}

// TestTaken uses real listeners and the real lsof. Only launchd is fake.
// So it does not run next to others: one could get the port that it frees.
func TestTaken(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addr, pid := l.Addr().String(), os.Getpid()
	e := &Env{InUse: inUse, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "/bin/launchctl" {
			return fmt.Appendf(nil, "{\n\tstate = running\n\tpid = %d\n}\n", pid), nil
		}
		return exec.CommandContext(ctx, name, args...).CombinedOutput()
	}}
	if err := e.taken(t.Context(), serverJob, addr); err != nil {
		t.Errorf("held by the job itself: %v", err)
	}
	pid = os.Getppid()
	if err := e.taken(t.Context(), serverJob, addr); err == nil {
		t.Error("held by another program, but not noticed")
	}
	if next, err := e.nextFree(addr, ""); err != nil || next == addr || inUse(next) {
		t.Errorf("next free: %q %v", next, err)
	}
	l.Close()
	if err := e.taken(t.Context(), serverJob, addr); err != nil {
		t.Errorf("free: %v", err)
	}
}
