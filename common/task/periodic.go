package task

import (
	"sync"
	"time"
)

// Periodic is a task that runs periodically.
type Periodic struct {
	// Interval of the task being run
	Interval time.Duration
	// Execute is the task function
	Execute func() error
	// Jitter, if non-nil, maps the base Interval to the delay before the next run.
	// A nil Jitter keeps the exact Interval, so existing users see no behavior change.
	Jitter func(time.Duration) time.Duration

	access  sync.Mutex
	timer   *time.Timer
	running bool
}

func (t *Periodic) nextInterval() time.Duration {
	if t.Jitter != nil {
		return t.Jitter(t.Interval)
	}
	return t.Interval
}

func (t *Periodic) hasClosed() bool {
	t.access.Lock()
	defer t.access.Unlock()

	return !t.running
}

func (t *Periodic) checkedExecute() error {
	if t.hasClosed() {
		return nil
	}

	if err := t.Execute(); err != nil {
		t.access.Lock()
		t.running = false
		t.access.Unlock()
		return err
	}

	t.access.Lock()
	defer t.access.Unlock()

	if !t.running {
		return nil
	}

	t.timer = time.AfterFunc(t.nextInterval(), func() {
		t.checkedExecute()
	})

	return nil
}

// Start implements common.Runnable.
func (t *Periodic) Start() error {
	t.access.Lock()
	if t.running {
		t.access.Unlock()
		return nil
	}
	t.running = true
	t.timer = time.AfterFunc(t.nextInterval(), func() {
		t.checkedExecute()
	})
	t.access.Unlock()

	return nil
}

// Close implements common.Closable.
func (t *Periodic) Close() error {
	t.access.Lock()
	defer t.access.Unlock()

	t.running = false
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}

	return nil
}
