package websocket

import (
	"context"
	stderrors "errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ws "github.com/xtls/xray-core/common/websocket"
)

type failWriteConn struct {
	net.Conn
	fail atomic.Bool
}

func (c *failWriteConn) Write(b []byte) (int, error) {
	if c.fail.Load() {
		return 0, stderrors.New("injected write failure")
	}
	return c.Conn.Write(b)
}

type wrapListener struct {
	net.Listener
	conns chan *failWriteConn
}

func (l *wrapListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wc := &failWriteConn{Conn: c}
	l.conns <- wc
	return wc, nil
}

func newTestWSPair(t *testing.T) (client, server *ws.Conn, wrapped *failWriteConn, cleanup func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wl := &wrapListener{Listener: ln, conns: make(chan *failWriteConn, 1)}
	serverCh := make(chan *ws.Conn, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r, "")
		if err != nil {
			return
		}
		serverCh <- c
	}))
	srv.Listener = wl
	srv.Start()

	tcpConn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	client, err = ws.Client(context.Background(), tcpConn, "/", http.Header{"Host": {"example.com"}})
	if err != nil {
		tcpConn.Close()
		srv.Close()
		t.Fatal(err)
	}
	server = <-serverCh
	wrapped = <-wl.conns
	cleanup = func() {
		client.Close()
		server.Close()
		srv.Close()
	}
	return client, server, wrapped, cleanup
}

func TestPingFailureClosesConnection(t *testing.T) {
	_, server, wrapped, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 0)
	defer c.Close()
	wrapped.fail.Store(true)

	done := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected read error after ping failure closed the connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("connection was not closed after ping failure")
	}
}

func TestIdleWatchdogClosesSilentClient(t *testing.T) {
	_, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 150*time.Millisecond)
	defer c.Close()

	done := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected read error after idle watchdog closed the connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle connection was not closed")
	}
}

func TestIdleWatchdogKeepsPongingClientAlive(t *testing.T) {
	client, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 150*time.Millisecond)
	defer c.Close()

	// Client reads so it answers server pings with pongs.
	go io.Copy(io.Discard, client)

	closed := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		closed <- err
	}()

	select {
	case err := <-closed:
		t.Fatalf("connection closed despite pong activity: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestIdleWatchdogKeepsActiveClientAlive(t *testing.T) {
	client, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 150*time.Millisecond)
	defer c.Close()

	closed := make(chan error, 1)
	go func() {
		buf := make([]byte, 16)
		for {
			if _, err := c.Read(buf); err != nil {
				closed <- err
				return
			}
		}
	}()

	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if _, err := client.Write([]byte("x")); err != nil {
					return
				}
			}
		}
	}()
	defer close(stop)

	select {
	case err := <-closed:
		t.Fatalf("connection closed despite inbound data: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestIdleWatchdogDisabledByZero(t *testing.T) {
	_, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 0)
	defer c.Close()

	closed := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		closed <- err
	}()

	select {
	case err := <-closed:
		t.Fatalf("connection closed with idle watchdog disabled: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestIdleWatchdogDisabledWhenHeartbeatOff(t *testing.T) {
	_, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 0, 150*time.Millisecond)
	defer c.Close()

	closed := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		closed <- err
	}()

	select {
	case err := <-closed:
		t.Fatalf("connection closed with heartbeat disabled: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestJitterDuration(t *testing.T) {
	base := 30 * time.Second

	if got := jitterDuration(base, 0); got != base {
		t.Fatalf("jitter=0 must keep fixed interval: got %v want %v", got, base)
	}

	lo := time.Duration(float64(base) * 0.8)
	hi := time.Duration(float64(base) * 1.2)
	seen := make(map[time.Duration]struct{})
	for i := 0; i < 200; i++ {
		got := jitterDuration(base, 20)
		if got < lo || got > hi {
			t.Fatalf("jitter=20 out of range [%v,%v]: %v", lo, hi, got)
		}
		seen[got] = struct{}{}
	}
	if len(seen) < 2 {
		t.Fatal("jitter=20 produced identical intervals; distribution is not varying")
	}
}

// pipeListener hands out pre-made net.Conn values (net.Pipe ends) to an http.Server.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
}

// signalWriteConn signals the first Write after armed is set, then delegates to the pipe.
type signalWriteConn struct {
	net.Conn
	armed   atomic.Bool
	started chan struct{}
	once    sync.Once
}

func (c *signalWriteConn) Write(b []byte) (int, error) {
	if c.armed.Load() {
		c.once.Do(func() { close(c.started) })
	}
	return c.Conn.Write(b)
}

// TestWatchdogClosesWhilePingWriteBlocked is the phase-3 M1 regression test.
// With net.Pipe the server's ping write blocks forever because the client never reads.
// The idle watchdog must be an independent task so it still closes the connection at the
// idle threshold, which in turn unblocks the stuck write.
func TestWatchdogClosesWhilePingWriteBlocked(t *testing.T) {
	clientRaw, serverRaw := net.Pipe()
	sw := &signalWriteConn{Conn: serverRaw, started: make(chan struct{})}
	pl := newPipeListener()
	serverCh := make(chan *ws.Conn, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r, "")
		if err != nil {
			return
		}
		serverCh <- c
	}))
	srv.Listener = pl
	srv.Start()
	defer srv.Close()

	go func() { pl.conns <- sw }()

	client, err := ws.Client(context.Background(), clientRaw, "/", http.Header{"Host": {"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-serverCh

	// From now on the client never reads, so the server's ping write blocks on the pipe.
	sw.armed.Store(true)

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 150*time.Millisecond)
	defer c.Close()

	select {
	case <-sw.started:
	case <-time.After(2 * time.Second):
		t.Fatal("server ping write never started")
	}

	done := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected read error after watchdog closed the connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watchdog did not close connection while ping write was blocked")
	}
}

// TestAbruptTCPCloseReleasesGoroutines verifies that an abrupt TCP cut (no WS close frame)
// tears down the connection and its periodic tasks, returning the goroutine count to baseline.
func TestAbruptTCPCloseReleasesGoroutines(t *testing.T) {
	runtime.GC()
	baseline := runtime.NumGoroutine()

	client, server, _, cleanup := newTestWSPair(t)
	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 0)

	done := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()

	// Abrupt TCP cut: close the raw socket without sending a WebSocket close frame.
	client.Conn.Close()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected read error after abrupt TCP close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read did not return after abrupt TCP close")
	}
	c.Close()
	cleanup()

	deadline := time.Now().Add(3 * time.Second)
	for {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutine leak: baseline=%d now=%d", baseline, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestConcurrentCloseNoPanic calls Close concurrently from many goroutines while the
// heartbeat and idle watchdog tasks are running; it must not panic or deadlock.
func TestConcurrentCloseNoPanic(t *testing.T) {
	_, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 150*time.Millisecond)
	defer c.Close()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Close()
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Close deadlocked")
	}
}

// TestStatsCountersByCloseReason verifies the M4 observability counters:
// active gauge increments on newServerConnection, decrements exactly once on Close,
// and the closed-by-reason counters classify normal, ping-failure and idle closes.
func TestStatsCountersByCloseReason(t *testing.T) {
	resetStatsForTest()
	t.Cleanup(resetStatsForTest)

	// Normal close.
	_, server, _, cleanup := newTestWSPair(t)
	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 0, 0)
	if active, _, _, _, _, _ := statsSnapshot(); active != 1 {
		t.Fatalf("active after newServerConnection = %d, want 1", active)
	}
	c.Close()
	cleanup()
	if active, ping, idle, normal, _, _ := statsSnapshot(); active != 0 || normal != 1 || ping != 0 || idle != 0 {
		t.Fatalf("after normal close: active=%d ping=%d idle=%d normal=%d", active, ping, idle, normal)
	}

	// Ping failure close.
	_, server, wrapped, cleanup := newTestWSPair(t)
	c = newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 0)
	wrapped.fail.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected read error after ping failure")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("connection was not closed after ping failure")
	}
	c.Close()
	cleanup()
	if active, ping, idle, normal, _, _ := statsSnapshot(); active != 0 || ping != 1 || idle != 0 || normal != 1 {
		t.Fatalf("after ping failure: active=%d ping=%d idle=%d normal=%d", active, ping, idle, normal)
	}

	// Idle watchdog close.
	_, server, _, cleanup = newTestWSPair(t)
	c = newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 150*time.Millisecond)
	done = make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected read error after idle watchdog")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle connection was not closed")
	}
	c.Close()
	cleanup()
	if active, ping, idle, normal, _, _ := statsSnapshot(); active != 0 || ping != 1 || idle != 1 || normal != 1 {
		t.Fatalf("after idle close: active=%d ping=%d idle=%d normal=%d", active, ping, idle, normal)
	}
}

// TestStatsPingsAndPongs verifies that successful pings increment pingsSent and that
// pong frames read by the server increment pongsReceived, with the active gauge back to zero.
func TestStatsPingsAndPongs(t *testing.T) {
	resetStatsForTest()
	t.Cleanup(resetStatsForTest)

	client, server, _, cleanup := newTestWSPair(t)
	defer cleanup()

	c := newServerConnection(server, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, nil, 50*time.Millisecond, 0)
	defer c.Close()

	// Client reads so it answers server pings with pongs.
	go io.Copy(io.Discard, client)

	readDone := make(chan struct{})
	go func() {
		buf := make([]byte, 64)
		for {
			if _, err := c.Read(buf); err != nil {
				close(readDone)
				return
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, _, _, _, pings, pongs := statsSnapshot()
		if pings >= 2 && pongs >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pings/pongs did not increment: pings=%d pongs=%d", pings, pongs)
		}
		time.Sleep(20 * time.Millisecond)
	}

	c.Close()
	<-readDone
	if active, _, _, _, _, _ := statsSnapshot(); active != 0 {
		t.Fatalf("active gauge after close = %d, want 0", active)
	}
}

func newTestRequestHandler(host, path string) *requestHandler {
	return &requestHandler{host: host, path: path, ln: &Listener{ctx: context.Background()}}
}

// TestRejectedHandshakeCounters verifies the N1 rejected counters increment for the
// three rejection paths in ServeHTTP while the HTTP responses stay unchanged.
func TestRejectedHandshakeCounters(t *testing.T) {
	resetStatsForTest()
	t.Cleanup(resetStatsForTest)

	h := newTestRequestHandler("good.example.com", "/ws")

	// 1) host mismatch -> 404
	req := httptest.NewRequest(http.MethodGet, "http://bad.example.com/ws", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("host mismatch status = %d, want 404", rec.Code)
	}
	if _, host, _ := rejectedSnapshot(); host != 1 {
		t.Fatalf("rejectedHost = %d, want 1", host)
	}

	// 2) path mismatch -> 404
	req = httptest.NewRequest(http.MethodGet, "http://good.example.com/other", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("path mismatch status = %d, want 404", rec.Code)
	}
	if path, _, _ := rejectedSnapshot(); path != 1 {
		t.Fatalf("rejectedPath = %d, want 1", path)
	}

	// 3) failed upgrade (valid host/path, not a WebSocket handshake) -> 400
	req = httptest.NewRequest(http.MethodGet, "http://good.example.com/ws", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("failed upgrade status = %d, want 400", rec.Code)
	}
	if _, _, upgrade := rejectedSnapshot(); upgrade != 1 {
		t.Fatalf("rejectedUpgrade = %d, want 1", upgrade)
	}

	path, host, upgrade := rejectedSnapshot()
	if path != 1 || host != 1 || upgrade != 1 {
		t.Fatalf("rejected counters = path:%d host:%d upgrade:%d, want 1/1/1", path, host, upgrade)
	}
}

// TestStatsLogLineIncludesNewFields verifies the aggregated stats line carries the
// N1 fields: process-wide goroutines and rejected handshake counters.
func TestStatsLogLineIncludesNewFields(t *testing.T) {
	line := statsLogLine(3, 1, 2, 4, 10, 9, 5, 6, 7, 42)
	for _, want := range []string{
		"active=3",
		"closed{ping=1,idle=2,normal=4}",
		"pings=10",
		"pongs=9",
		"goroutines=42",
		"rejected{path=5,host=6,upgrade=7}",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("stats log line %q missing %q", line, want)
		}
	}
}
