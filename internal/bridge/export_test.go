package bridge

import (
	"context"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/access"
	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// ServeWith is Serve with another source for the keys of Cloudflare.
func (b *Bridge) ServeWith(ctx context.Context, dir config.Dir, v *access.Verifier, version string) error {
	return b.serve(ctx, dir, v, version)
}

// LongestStop is the most that Serve takes to end.
const LongestStop = stopWait + changeWait + stopWait

// ForgetGuide makes the next request read the guide note again.
func (b *Bridge) ForgetGuide() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.guideRead = time.Time{}
}
