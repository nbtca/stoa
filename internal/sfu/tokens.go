package sfu

import "time"

// tokens is a token bucket that starts full. The zero value is ready to use.
type tokens struct {
	n    int
	last time.Time
}

// take removes one token at now if one is left, refilling one token per interval up to burst.
func (b *tokens) take(now time.Time, burst int, interval time.Duration) bool {
	if b.last.IsZero() {
		b.n, b.last = burst, now
	}
	if refill := int(now.Sub(b.last) / interval); refill > 0 {
		b.n = min(burst, b.n+refill)
		b.last = b.last.Add(time.Duration(refill) * interval)
	}
	if b.n == 0 {
		return false
	}
	b.n--
	return true
}
