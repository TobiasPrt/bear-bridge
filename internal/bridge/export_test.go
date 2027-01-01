package bridge

import "time"

// ForgetGuide makes the next request read the guide note again.
func (b *Bridge) ForgetGuide() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.guideRead = time.Time{}
}
