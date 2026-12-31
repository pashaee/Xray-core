package websocket

import (
	"bufio"
	"net"
	"testing"
	"time"
)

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
