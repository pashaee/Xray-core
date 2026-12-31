package websocket

import (
	"context"
	"io"
	"net"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/task"
	"github.com/xtls/xray-core/common/websocket"
)

// connection is a WebSocket connection with a "virtual" remote address, which may come from X-Forwarded-For,
// and early data in front of what it reads.
type connection struct {
	*websocket.Conn
	reader     io.Reader
	remoteAddr net.Addr
	keepalive  *task.Periodic
}

func NewConnection(conn *websocket.Conn, remoteAddr net.Addr, extraReader io.Reader, heartbeatPeriod uint32) *connection {
	return newConnection(conn, remoteAddr, extraReader, time.Duration(heartbeatPeriod)*time.Second, 0)
}

// newServerConnection is the server-side constructor. It enables the inbound-inactivity watchdog
// when idleTimeout > 0 and heartbeats are active.
func newServerConnection(conn *websocket.Conn, remoteAddr net.Addr, extraReader io.Reader, heartbeatPeriod, idleTimeout time.Duration) *connection {
	return newConnection(conn, remoteAddr, extraReader, heartbeatPeriod, idleTimeout)
}

func newConnection(conn *websocket.Conn, remoteAddr net.Addr, extraReader io.Reader, heartbeatPeriod, idleTimeout time.Duration) *connection {
	c := &connection{Conn: conn, reader: conn, remoteAddr: remoteAddr}
	if extraReader != nil {
		c.reader = io.MultiReader(extraReader, conn)
	}
	if heartbeatPeriod > 0 {
		c.keepalive = &task.Periodic{
			Interval: heartbeatPeriod,
			Execute: func() error {
				if err := conn.Ping(); err != nil {
					errors.LogInfo(context.Background(), "websocket: ping failed for ", remoteAddr, ": ", err)
					c.Close()
					return err
				}
				if idleTimeout > 0 {
					if last := conn.LastActivity(); !last.IsZero() && time.Since(last) > idleTimeout {
						errors.LogInfo(context.Background(), "websocket: closing idle connection (no inbound activity) for ", remoteAddr)
						c.Close()
						return errors.New("idle timeout")
					}
				}
				return nil
			},
		}
		c.keepalive.Start()
	}
	return c
}

func (c *connection) Read(b []byte) (int, error) {
	return c.reader.Read(b)
}

func (c *connection) Close() error {
	common.CloseIfExists(c.keepalive)
	return c.Conn.Close()
}

func (c *connection) RemoteAddr() net.Addr {
	return c.remoteAddr
}
