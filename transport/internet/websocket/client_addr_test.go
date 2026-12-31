package websocket

import (
	"net"
	"net/http"
	"testing"
)

func TestResolveClientAddr(t *testing.T) {
	loopback := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5000}
	loopback6 := &net.TCPAddr{IP: net.ParseIP("::1"), Port: 5000}
	nonLoopback := &net.TCPAddr{IP: net.ParseIP("203.0.113.5"), Port: 5000}

	t.Run("trust enabled, loopback, CF-Connecting-IP wins", func(t *testing.T) {
		h := http.Header{"Cf-Connecting-Ip": {"198.51.100.7"}, "X-Forwarded-For": {"1.1.1.1, 198.51.100.7"}}
		got := resolveClientAddr(h, nil, loopback, true)
		if got.String() != "198.51.100.7:0" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("trust enabled, IPv6 loopback", func(t *testing.T) {
		h := http.Header{"Cf-Connecting-Ip": {"198.51.100.8"}}
		got := resolveClientAddr(h, nil, loopback6, true)
		if got.String() != "198.51.100.8:0" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("trust enabled, no CF header uses last XFF", func(t *testing.T) {
		h := http.Header{"X-Forwarded-For": {"6.6.6.6, 198.51.100.9"}}
		got := resolveClientAddr(h, nil, loopback, true)
		if got.String() != "198.51.100.9:0" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("trust enabled, invalid CF falls back to XFF", func(t *testing.T) {
		h := http.Header{"Cf-Connecting-Ip": {"not-an-ip"}, "X-Forwarded-For": {"198.51.100.10"}}
		got := resolveClientAddr(h, nil, loopback, true)
		if got.String() != "198.51.100.10:0" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("trust enabled, non-loopback keeps legacy path", func(t *testing.T) {
		h := http.Header{"Cf-Connecting-Ip": {"198.51.100.11"}}
		got := resolveClientAddr(h, nil, nonLoopback, true)
		if got.String() != nonLoopback.String() {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("trust disabled keeps legacy path (XFF only when header trusted)", func(t *testing.T) {
		h := http.Header{"Cf-Connecting-Ip": {"198.51.100.12"}, "X-Forwarded-For": {"198.51.100.13"}}
		got := resolveClientAddr(h, nil, loopback, false)
		if got.String() != loopback.String() {
			t.Fatalf("got %v", got)
		}
		got = resolveClientAddr(h, []string{"X-Forwarded-For"}, loopback, false)
		if got.String() != "198.51.100.13:0" {
			t.Fatalf("trusted XFF: got %v", got)
		}
	})
}

func TestTrustCFIPEnabled(t *testing.T) {
	for _, tc := range []struct {
		env  string
		set  bool
		want bool
	}{
		{want: false},
		{env: "0", set: true, want: false},
		{env: "1", set: true, want: true},
		{env: "true", set: true, want: true},
		{env: "yes", set: true, want: true},
		{env: "junk", set: true, want: false},
	} {
		if tc.set {
			t.Setenv("XRAY_WS_TRUST_CF_IP", tc.env)
		} else {
			unsetEnv(t, "XRAY_WS_TRUST_CF_IP")
		}
		if got := trustCFIPEnabled(); got != tc.want {
			t.Fatalf("env=%q set=%v got %v want %v", tc.env, tc.set, got, tc.want)
		}
	}
}
