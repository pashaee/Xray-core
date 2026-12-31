package websocket

import (
	"bufio"
	"net"
	"testing"
)

// newBenchPair returns a client and server Conn connected by net.Pipe.
func newBenchPair() (client, server *Conn, closeFn func()) {
	clientRaw, serverRaw := net.Pipe()
	client = &Conn{Conn: clientRaw, reader: bufio.NewReader(clientRaw), client: true}
	server = &Conn{Conn: serverRaw, reader: bufio.NewReader(serverRaw)}
	closeFn = func() {
		clientRaw.Close()
		serverRaw.Close()
	}
	return client, server, closeFn
}

// BenchmarkConnWrite measures continuous writes of 4 KiB binary messages.
func BenchmarkConnWrite(b *testing.B) {
	client, server, closeFn := newBenchPair()
	defer closeFn()

	payload := make([]byte, 4096)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			if _, err := server.Read(buf); err != nil {
				return
			}
		}
	}()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.Write(payload); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	closeFn()
	<-done
}

// BenchmarkConnRead measures continuous reads of 4 KiB binary messages.
func BenchmarkConnRead(b *testing.B) {
	client, server, closeFn := newBenchPair()
	defer closeFn()

	payload := make([]byte, 4096)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := client.Write(payload); err != nil {
				return
			}
		}
	}()

	buf := make([]byte, 4096)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := server.Read(buf); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	closeFn()
	<-done
}
