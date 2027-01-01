package websocket

import (
	"net"
	"sync"
	"testing"
)

// TestActiveGaugeNeverNegative verifies the active gauge is decremented exactly once
// even when Close is called many times concurrently (double-close safety).
func TestActiveGaugeNeverNegative(t *testing.T) {
	resetStatsForTest()
	t.Cleanup(resetStatsForTest)

	_, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 0, 0)
	if active, _, _, _, _, _ := statsSnapshot(); active != 1 {
		t.Fatalf("active after newServerConnection = %d, want 1", active)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Close()
			if active, _, _, _, _, _ := statsSnapshot(); active < 0 {
				t.Errorf("active gauge went negative: %d", active)
			}
		}()
	}
	wg.Wait()

	if active, _, _, _, _, _ := statsSnapshot(); active != 0 {
		t.Fatalf("active after concurrent double-close = %d, want 0", active)
	}
}
