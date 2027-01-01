package access

import "time"

// SetKeyClock moves the clock of the key cache.
func (v *Verifier) SetKeyClock(now func() time.Time) { v.keys.now = now }
