package setup

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// inUse dials first: that also finds a program that listens on all addresses,
// which macOS would let bear-bridge push aside on this one.
func inUse(addr string) bool {
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		return true
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return true
	}
	l.Close()
	return false
}

var jobPID = regexp.MustCompile(`(?m)^\s*pid = (\d+)$`)

// taken returns an error when another program than the job listens on addr.
func (e *Env) taken(ctx context.Context, job, addr string) error {
	if !e.InUse(addr) {
		return nil
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	out, _ := e.Run(ctx, "/bin/launchctl", "print", fmt.Sprintf("gui/%d/%s", e.UID, e.label(job)))
	if m := jobPID.FindSubmatch(out); m != nil {
		if _, err := e.Run(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", string(m[1]), "-iTCP:"+port, "-sTCP:LISTEN"); err == nil {
			return nil
		}
	}
	return fmt.Errorf("another program uses port %s", port)
}

// pickPorts keeps the two ports, unless another program has one. Then it takes
// the next free one.
func (e *Env) pickPorts(ctx context.Context, c *config.Config) error {
	for _, p := range []struct {
		what, job   string
		addr, other *string
	}{
		{"bridge", serverJob, &c.Listen, &c.TunnelMetrics},
		{"tunnel", tunnelJob, &c.TunnelMetrics, &c.Listen},
	} {
		if *p.addr != *p.other && e.taken(ctx, p.job, *p.addr) == nil {
			continue
		}
		free, err := e.nextFree(*p.addr, *p.other)
		if err != nil {
			return err
		}
		_, before, _ := net.SplitHostPort(*p.addr)
		_, after, _ := net.SplitHostPort(free)
		e.done("ports", "Port %s is used by another program, so the %s gets port %s", before, p.what, after)
		*p.addr = free
	}
	return nil
}

// nextFree returns the first free address after addr that is not other.
func (e *Env) nextFree(addr, other string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("config: %q is not ip:port", addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("config: %q is not ip:port", addr)
	}
	for n++; n <= 65535; n++ {
		if next := net.JoinHostPort(host, strconv.Itoa(n)); next != other && !e.InUse(next) {
			return next, nil
		}
	}
	return "", fmt.Errorf("no free port found after %s", port)
}
