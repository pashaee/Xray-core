package websocket

import (
	"context"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/task"
	"github.com/xtls/xray-core/common/websocket"
)

// jitterDuration spreads base by +/- percent percent so reconnecting clients do not
// keep their heartbeats in phase. percent <= 0 returns base unchanged.
func jitterDuration(base time.Duration, percent int) time.Duration {
	if percent <= 0 || base <= 0 {
		return base
	}
	delta := float64(base) * float64(percent) / 100
	return time.Duration(float64(base) + (rand.Float64()*2-1)*delta)
}

// connection is a WebSocket connection with a "virtual" remote address, which may come from X-Forwarded-For,
// and early data in front of what it reads.
type connection struct {
	*websocket.Conn
	reader     io.Reader
	remoteAddr net.Addr
	keepalive  *task.Periodic
	watchdog   *task.Periodic

	closeOnce sync.Once
	lastPongs atomic.Int64
}

func NewConnection(conn *websocket.Conn, remoteAddr net.Addr, extraReader io.Reader, heartbeatPeriod uint32) *connection {
	return newConnection(conn, remoteAddr, extraReader, time.Duration(heartbeatPeriod)*time.Second, 0)
}

// newServerConnection is the server-side constructor. It enables the inbound-inactivity watchdog
// when idleTimeout > 0 and heartbeats are active.
func newServerConnection(conn *websocket.Conn, remoteAddr net.Addr, extraReader io.Reader, heartbeatPeriod, idleTimeout time.Duration) *connection {
	activeConns.Add(1)
	return newConnection(conn, remoteAddr, extraReader, heartbeatPeriod, idleTimeout)
}

func newConnection(conn *websocket.Conn, remoteAddr net.Addr, extraReader io.Reader, heartbeatPeriod, idleTimeout time.Duration) *connection {
	c := &connection{Conn: conn, reader: conn, remoteAddr: remoteAddr}
	if extraReader != nil {
		c.reader = io.MultiReader(extraReader, conn)
	}
	if heartbeatPeriod > 0 {
		jitterPercent := resolveHeartbeatJitterPercent(context.Background())
		c.keepalive = &task.Periodic{
			Interval: heartbeatPeriod,
			Execute: func() error {
				if err := conn.Ping(); err != nil {
					errors.LogDebug(context.Background(), "websocket: ping failed for ", remoteAddr, ": ", err)
					c.closeWithReason(closeReasonPingFailed)
					return err
				}
				pingsSent.Add(1)
				c.syncPongs()
				return nil
			},
		}
		if jitterPercent > 0 {
			c.keepalive.Jitter = func(base time.Duration) time.Duration {
				return jitterDuration(base, jitterPercent)
			}
		}
		c.keepalive.Start()
	}
	if heartbeatPeriod > 0 && idleTimeout > 0 {
		// The idle watchdog runs as its own task so a blocked ping write cannot starve it.
		checkInterval := idleTimeout / 2
		if idleTimeout >= 30*time.Second && checkInterval < 15*time.Second {
			checkInterval = 15 * time.Second
		}
		c.watchdog = &task.Periodic{
			Interval: checkInterval,
			Execute: func() error {
				c.syncPongs()
				if last := conn.LastActivity(); !last.IsZero() && time.Since(last) > idleTimeout {
					errors.LogDebug(context.Background(), "websocket: closing idle connection (no inbound activity) for ", remoteAddr)
					c.closeWithReason(closeReasonIdle)
					return errors.New("idle timeout")
				}
				return nil
			},
		}
		c.watchdog.Start()
	}
	return c
}

func (c *connection) Read(b []byte) (int, error) {
	n, err := c.reader.Read(b)
	c.syncPongs()
	return n, err
}

// syncPongs folds the connection's pong counter into the package-level counter.
// It is called from Read and from the periodic tasks because a pong-only read
// stays blocked inside nextFrame and never returns to Read.
func (c *connection) syncPongs() {
	p := c.Conn.PongCount()
	if p > c.lastPongs.Load() {
		prev := c.lastPongs.Swap(p)
		if p > prev {
			pongsReceived.Add(p - prev)
		}
	}
}

func (c *connection) Close() error {
	return c.closeWithReason(closeReasonNormal)
}

func (c *connection) closeWithReason(reason int32) error {
	c.closeOnce.Do(func() {
		activeConns.Add(-1)
		switch reason {
		case closeReasonPingFailed:
			closedPingFailed.Add(1)
		case closeReasonIdle:
			closedIdle.Add(1)
		default:
			closedNormal.Add(1)
		}
	})
	common.CloseIfExists(c.keepalive)
	common.CloseIfExists(c.watchdog)
	done := make(chan error, 1)
	go func() { done <- c.Conn.Close() }()
	select {
	case err := <-done:
		return err
	case <-time.After(100 * time.Millisecond):
		// A blocked write (e.g. a ping stuck on a dead peer) holds the write mutex;
		// force the underlying transport closed so the close frame cannot deadlock.
		_ = c.Conn.Conn.Close()
		return <-done
	}
}

func (c *connection) RemoteAddr() net.Addr {
	return c.remoteAddr
}
