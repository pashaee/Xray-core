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
				// t.Setenv cannot unset; use a value that is not set via os.Unsetenv in a helper.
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
		{name: "unset default 90", want: 90 * time.Second},
		{name: "positive", env: "12", envSet: true, want: 12 * time.Second},
		{name: "zero disables", env: "0", envSet: true, want: 0},
		{name: "legacy 4", env: "4", envSet: true, want: 4 * time.Second},
		{name: "invalid falls back 90", env: "xyz", envSet: true, want: 90 * time.Second},
		{name: "negative falls back 90", env: "-1", envSet: true, want: 90 * time.Second},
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

func TestResolveHeartbeatJitterPercent(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		env    string
		envSet bool
		want   int
	}{
		{name: "unset default 20", want: 20},
		{name: "zero disables", env: "0", envSet: true, want: 0},
		{name: "valid 35", env: "35", envSet: true, want: 35},
		{name: "max 50", env: "50", envSet: true, want: 50},
		{name: "above max falls back 20", env: "51", envSet: true, want: 20},
		{name: "negative falls back 20", env: "-1", envSet: true, want: 20},
		{name: "invalid falls back 20", env: "abc", envSet: true, want: 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envSet {
				t.Setenv("XRAY_WS_HEARTBEAT_JITTER_PERCENT", tc.env)
			} else {
				unsetEnv(t, "XRAY_WS_HEARTBEAT_JITTER_PERCENT")
			}
			if got := resolveHeartbeatJitterPercent(ctx); got != tc.want {
				t.Fatalf("resolveHeartbeatJitterPercent = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestResolveIdleTimeout(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		heartbeat time.Duration
		env       string
		envSet    bool
		want      time.Duration
	}{
		{name: "default 120", heartbeat: 30 * time.Second, want: 120 * time.Second},
		{name: "env zero disables", heartbeat: 30 * time.Second, env: "0", envSet: true, want: 0},
		{name: "env positive", heartbeat: 30 * time.Second, env: "200", envSet: true, want: 200 * time.Second},
		{name: "clamp below 2x heartbeat", heartbeat: 30 * time.Second, env: "10", envSet: true, want: 60 * time.Second},
		{name: "heartbeat disabled disables watchdog", heartbeat: 0, env: "120", envSet: true, want: 0},
		{name: "invalid falls back 120", heartbeat: 30 * time.Second, env: "abc", envSet: true, want: 120 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envSet {
				t.Setenv("XRAY_WS_IDLE_TIMEOUT_SECONDS", tc.env)
			} else {
				unsetEnv(t, "XRAY_WS_IDLE_TIMEOUT_SECONDS")
			}
			if got := resolveIdleTimeout(tc.heartbeat, ctx); got != tc.want {
				t.Fatalf("resolveIdleTimeout(%v) = %v, want %v", tc.heartbeat, got, tc.want)
			}
		})
	}
}

func TestResolveStatsLogInterval(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		env    string
		envSet bool
		want   time.Duration
	}{
		{name: "unset default 300", want: 300 * time.Second},
		{name: "zero disables", env: "0", envSet: true, want: 0},
		{name: "positive", env: "60", envSet: true, want: 60 * time.Second},
		{name: "invalid falls back 300", env: "abc", envSet: true, want: 300 * time.Second},
		{name: "negative falls back 300", env: "-1", envSet: true, want: 300 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envSet {
				t.Setenv("XRAY_WS_STATS_LOG_SECONDS", tc.env)
			} else {
				unsetEnv(t, "XRAY_WS_STATS_LOG_SECONDS")
			}
			if got := resolveStatsLogInterval(ctx); got != tc.want {
				t.Fatalf("resolveStatsLogInterval = %v, want %v", got, tc.want)
			}
		})
	}
}
