package websocket

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestLastActivityInitializedByConstructors guards the phase-3 requirement that a freshly
// handshaken connection never reports a zero (1970) LastActivity, even before any frame.
func TestLastActivityInitializedByConstructors(t *testing.T) {
	serverCh := make(chan *Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r, "")
		if err != nil {
			return
		}
		serverCh <- c
	}))
	defer srv.Close()

	raw, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	before := time.Now().Add(-time.Second)
	client, err := Client(context.Background(), raw, "/", http.Header{"Host": {"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-serverCh
	defer server.Close()

	for name, c := range map[string]*Conn{"Client": client, "Upgrade": server} {
		last := c.LastActivity()
		if last.IsZero() {
			t.Fatalf("%s: LastActivity is zero right after the handshake", name)
		}
		if last.Before(before) || last.After(time.Now().Add(time.Second)) {
			t.Fatalf("%s: LastActivity %v is not the handshake time", name, last)
		}
	}
}

func TestLastActivityUpdatesOnFrames(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	c := &Conn{Conn: client, reader: bufio.NewReader(client), client: true}
	if !c.LastActivity().IsZero() {
		t.Fatal("expected zero LastActivity before any frame")
	}

	go func() {
		// binary frame "hi"
		server.Write([]byte{finBit | opBinary, 2, 'h', 'i'})
	}()

	buf := make([]byte, 2)
	if _, err := c.Read(buf); err != nil {
		t.Fatal(err)
	}
	first := c.LastActivity()
	if first.IsZero() {
		t.Fatal("expected LastActivity to be set after data frame")
	}

	time.Sleep(10 * time.Millisecond)
	go func() {
		// pong frame with payload
		server.Write([]byte{finBit | opPong, 1, 'x'})
		// ping frame triggers pong answer and then a data frame
		server.Write([]byte{finBit | opPing, 0})
		server.Write([]byte{finBit | opBinary, 1, 'y'})
	}()

	if _, err := c.Read(buf[:1]); err != nil {
		t.Fatal(err)
	}
	second := c.LastActivity()
	if !second.After(first) {
		t.Fatalf("expected LastActivity to advance: first=%v second=%v", first, second)
	}
}
