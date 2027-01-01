package task

import (
	"testing"
	"time"
)

// TestPeriodicNilJitterKeepsExactInterval proves that a nil Jitter (the default for
// every pre-existing task.Periodic user) returns the exact configured Interval,
// i.e. identical scheduling to the pre-jitter implementation.
func TestPeriodicNilJitterKeepsExactInterval(t *testing.T) {
	base := 1234 * time.Millisecond
	p := &Periodic{Interval: base}
	if got := p.nextInterval(); got != base {
		t.Fatalf("nil Jitter: nextInterval() = %v, want exact %v", got, base)
	}

	// A Jitter that returns the base unchanged (e.g. jitter percent = 0) must also be exact.
	p.Jitter = func(d time.Duration) time.Duration { return d }
	if got := p.nextInterval(); got != base {
		t.Fatalf("identity Jitter: nextInterval() = %v, want exact %v", got, base)
	}
}
