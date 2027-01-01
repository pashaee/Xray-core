package websocket

import (
	"fmt"
	"sync/atomic"
)

// Package-level observability counters for the server-side WebSocket transport.
// They are intentionally atomic and internal: no proto, no gRPC, no API change.
var (
	activeConns      atomic.Int64
	closedPingFailed atomic.Int64
	closedIdle       atomic.Int64
	closedNormal     atomic.Int64
	pingsSent        atomic.Int64
	pongsReceived    atomic.Int64
	rejectedPath     atomic.Int64
	rejectedHost     atomic.Int64
	rejectedUpgrade  atomic.Int64
)

const (
	closeReasonNormal int32 = iota
	closeReasonPingFailed
	closeReasonIdle
)

func statsSnapshot() (active, ping, idle, normal, pings, pongs int64) {
	return activeConns.Load(),
		closedPingFailed.Load(),
		closedIdle.Load(),
		closedNormal.Load(),
		pingsSent.Load(),
		pongsReceived.Load()
}

// rejectedSnapshot returns the counters of handshakes rejected in ServeHTTP:
// path mismatch, host mismatch and failed WebSocket upgrade.
func rejectedSnapshot() (path, host, upgrade int64) {
	return rejectedPath.Load(), rejectedHost.Load(), rejectedUpgrade.Load()
}

// statsLogLine formats the aggregated periodic stats line.
// goroutines is process-wide (runtime.NumGoroutine), not per-listener.
func statsLogLine(active, ping, idle, normal, pings, pongs, rejPath, rejHost, rejUpgrade int64, goroutines int) string {
	return fmt.Sprintf(
		"websocket: stats active=%d closed{ping=%d,idle=%d,normal=%d} pings=%d pongs=%d goroutines=%d rejected{path=%d,host=%d,upgrade=%d}",
		active, ping, idle, normal, pings, pongs, goroutines, rejPath, rejHost, rejUpgrade,
	)
}

// resetStatsForTest zeroes all counters; used only by tests.
func resetStatsForTest() {
	activeConns.Store(0)
	closedPingFailed.Store(0)
	closedIdle.Store(0)
	closedNormal.Store(0)
	pingsSent.Store(0)
	pongsReceived.Store(0)
	rejectedPath.Store(0)
	rejectedHost.Store(0)
	rejectedUpgrade.Store(0)
}
