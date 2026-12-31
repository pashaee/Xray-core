package websocket

import "sync/atomic"

// Package-level observability counters for the server-side WebSocket transport.
// They are intentionally atomic and internal: no proto, no gRPC, no API change.
var (
	activeConns      atomic.Int64
	closedPingFailed atomic.Int64
	closedIdle       atomic.Int64
	closedNormal     atomic.Int64
	pingsSent        atomic.Int64
	pongsReceived    atomic.Int64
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

// resetStatsForTest zeroes all counters; used only by tests.
func resetStatsForTest() {
	activeConns.Store(0)
	closedPingFailed.Store(0)
	closedIdle.Store(0)
	closedNormal.Store(0)
	pingsSent.Store(0)
	pongsReceived.Store(0)
}
