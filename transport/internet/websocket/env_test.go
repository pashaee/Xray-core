package websocket

import (
	"context"
	"os"
	"testing"
	"time"
)

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

func TestResolveHeartbeatPeriod(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		config     uint32
		env        string
		envSet     bool
		want       time.Duration
	}{
		{name: "config explicit wins", config: 15, env: "0", envSet: true, want: 15 * time.Second},
		{name: "config zero env unset default 30", config: 0, want: 30 * time.Second},
		{name: "config zero env zero disables", config: 0, env: "0", envSet: true, want: 0},
		{name: "config zero env positive", config: 0, env: "45", envSet: true, want: 45 * time.Second},
		{name: "config zero env invalid falls back 30", config: 0, env: "abc", envSet: true, want: 30 * time.Second},
		{name: "config zero env negative falls back 30", config: 0, env: "-5", envSet: true, want: 30 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envSet {
				t.Setenv("XRAY_WS_HEARTBEAT_SECONDS", tc.env)
			} else {
				t.Setenv("XRAY_WS_HEARTBEAT_SECONDS", "")
				unsetEnv(t, "XRAY_WS_HEARTBEAT_SECONDS")
			}
			if got := resolveHeartbeatPeriod(tc.config, ctx); got != tc.want {
				t.Fatalf("resolveHeartbeatPeriod(%d) = %v, want %v", tc.config, got, tc.want)
			}
		})
	}
}

func TestResolveReadHeaderTimeout(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		env    string
		envSet bool
		want   time.Duration
	}{
		{name: "unset default 30", want: 30 * time.Second},
		{name: "positive", env: "12", envSet: true, want: 12 * time.Second},
		{name: "zero disables", env: "0", envSet: true, want: 0},
		{name: "legacy 4", env: "4", envSet: true, want: 4 * time.Second},
		{name: "invalid falls back 30", env: "xyz", envSet: true, want: 30 * time.Second},
		{name: "negative falls back 30", env: "-1", envSet: true, want: 30 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envSet {
				t.Setenv("XRAY_WS_READ_HEADER_TIMEOUT_SECONDS", tc.env)
			} else {
				unsetEnv(t, "XRAY_WS_READ_HEADER_TIMEOUT_SECONDS")
			}
			if got := resolveReadHeaderTimeout(ctx); got != tc.want {
				t.Fatalf("resolveReadHeaderTimeout = %v, want %v", got, tc.want)
			}
		})
	}
}
