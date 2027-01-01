# Upstream issue draft — data race in `transport/internet/tls` OCSP/hot-reload ticker

> Draft only. Not submitted upstream yet. File: `transport/internet/tls/config.go`.

## Title

`transport/internet/tls`: data race between `setupOcspTicker` callback and TLS handshake certificate lookup

## Summary

`Config.BuildCertificates` starts a background goroutine per certificate via `setupOcspTicker` (`transport/internet/tls/config.go:99-134`). The goroutine invokes its callback immediately (before the first ticker wait) and on every tick. The callback mutates the shared `certs` slice and the `*tls.Certificate` it holds:

- `transport/internet/tls/config.go:90` — `cert.OCSPStaple = newOCSPData`
- `transport/internet/tls/config.go:93` — `certs[index] = cert`
- `transport/internet/tls/config.go:125-126` — `entry.Certificate = newCert`, `entry.Key = newKey`

At the same time, the same `certs` slice is handed to `crypto/tls` via `getNewGetCertificateFunc` (`transport/internet/tls/config.go:249-277`), which reads `certs[0]` / iterates `certs` on every TLS handshake (`transport/internet/tls/config.go:256`, `262-275`). There is no synchronization between the ticker goroutine and the handshake path.

## Reproduction

Any server-side TLS config built from a `Certificate` with `OneTimeLoading == false` (the default for configs that set `certificatePath`/`keyPath`, see `infra/conf/transport_security.go:289-293`) and at least one TLS handshake while the ticker goroutine runs.

Minimal repro (Go test, run with `-race`):

```go
package websocket_test

import (
	"context"
	"testing"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol/tls/cert"
	"github.com/xtls/xray-core/testing/servers/tcp"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/stat"
	"github.com/xtls/xray-core/transport/internet/tls"
	. "github.com/xtls/xray-core/transport/internet/websocket"
)

func TestOcspRaceRepro(t *testing.T) {
	listenPort := tcp.PickPort()
	ct, ctHash := cert.MustGenerate(nil, cert.CommonName("localhost"))
	parsedCert := tls.ParseCertificate(ct) // OneTimeLoading left false -> OCSP ticker goroutine runs

	streamSettings := &internet.MemoryStreamConfig{
		ProtocolName:     "websocket",
		ProtocolSettings: &Config{Path: "wss"},
		SecurityType:     "tls",
		SecuritySettings: &tls.Config{
			Certificate:          []*tls.Certificate{parsedCert},
			PinnedPeerCertSha256: [][]byte{ctHash[:]},
		},
	}
	listen, err := ListenWS(context.Background(), net.LocalHostIP, listenPort, streamSettings, func(_ context.Context, conn stat.Connection) {
		go func() { _ = conn.Close() }()
	})
	common.Must(err)
	defer listen.Close()

	conn, err := Dial(context.Background(), net.TCPDestination(net.DomainAddress("localhost"), listenPort), streamSettings)
	common.Must(err)
	_ = conn.Close()
	time.Sleep(200 * time.Millisecond)
}
```

Command:

```
go test -race -count=1 -run TestOcspRaceRepro ./transport/internet/websocket
```

## Observed race report

```
WARNING: DATA RACE
Read at 0x00c000006280 by goroutine 20:
  github.com/xtls/xray-core/transport/internet/tls.getNewGetCertificateFunc.func1()
      transport/internet/tls/config.go:256 +0x12a
  crypto/tls.(*Config).getCertificate()
  crypto/tls.(*serverHandshakeStateTLS13).pickCertificate()
  ...
  net/http.(*conn).serve()

Previous write at 0x00c000006280 by goroutine 12:
  github.com/xtls/xray-core/transport/internet/tls.(*Config).BuildCertificates.func2()
      transport/internet/tls/config.go:93 +0x29e
  github.com/xtls/xray-core/transport/internet/tls.setupOcspTicker.func1()
      transport/internet/tls/config.go:130 +0xf0

Goroutine 12 (running) created at:
  github.com/xtls/xray-core/transport/internet/tls.setupOcspTicker()
      transport/internet/tls/config.go:100 +0xc7
  github.com/xtls/xray-core/transport/internet/tls.(*Config).BuildCertificates()
      transport/internet/tls/config.go:77 +0x852
  github.com/xtls/xray-core/transport/internet/tls.(*Config).GetTLSConfig()
      transport/internet/tls/config.go:417 +0xc89
```

## Root cause

`setupOcspTicker` runs the callback in a goroutine that shares `certs` (slice header + elements) and the `*tls.Certificate` struct with the handshake path, with no mutex/atomic. The callback also runs before the first ticker wait, so the race is hit immediately on startup, not only after the reload interval.

## Suggested fix

- Guard `certs` and the per-certificate `OCSPStaple`/reload fields with a mutex (or `atomic.Pointer` for the slice), and have `getNewGetCertificateFunc` read under the same lock.
- Alternatively, build a new slice and swap it atomically instead of mutating `certs[index]` in place.
- Move the callback invocation after the first `<-t.C` if immediate reload is not intended.

## Workaround used downstream

Set `OneTimeLoading = true` on the certificate (skips the ticker goroutine entirely, `transport/internet/tls/config.go:101-103`). This is what `transport/internet/websocket/ws_test.go` does to keep `-race` green.
