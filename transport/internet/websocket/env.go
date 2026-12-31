package websocket

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/platform"
)

const (
	defaultHeartbeatSeconds        = 30
	defaultIdleTimeoutSeconds      = 120
	defaultReadHeaderTimeoutSecond = 90
	defaultHeartbeatJitterPercent  = 20
	maxHeartbeatJitterPercent      = 50
	defaultStatsLogSeconds         = 300
)

var (
	heartbeatEnv         = platform.NewEnvFlag("xray.ws.heartbeat.seconds")
	idleTimeoutEnv       = platform.NewEnvFlag("xray.ws.idle.timeout.seconds")
	readHeaderTimeoutEnv = platform.NewEnvFlag("xray.ws.read.header.timeout.seconds")
	trustCFIPEnv         = platform.NewEnvFlag("xray.ws.trust.cf.ip")
	heartbeatJitterEnv   = platform.NewEnvFlag("xray.ws.heartbeat.jitter.percent")
	statsLogSecondsEnv   = platform.NewEnvFlag("xray.ws.stats.log.seconds")
)

const envNotSet = "\x00NOT_SET"

// envSeconds reads a non-negative integer number of seconds from an environment flag.
// Unset returns defaultSeconds. Invalid or negative values log a warning and return defaultSeconds.
func envSeconds(flag platform.EnvFlag, defaultSeconds int, ctx context.Context, name string) time.Duration {
	raw := flag.GetValue(func() string { return envNotSet })
	if raw == envNotSet {
		return time.Duration(defaultSeconds) * time.Second
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < 0 {
		errors.LogWarning(ctx, "websocket: invalid ", name, "=", raw, ", using default ", defaultSeconds, "s")
		return time.Duration(defaultSeconds) * time.Second
	}
	return time.Duration(v) * time.Second
}

// resolveHeartbeatPeriod returns the effective server-side heartbeat period.
// An explicit non-zero config value always wins. Otherwise the environment flag is used,
// defaulting to 30 seconds; 0 disables heartbeats (kill-switch).
func resolveHeartbeatPeriod(configPeriod uint32, ctx context.Context) time.Duration {
	if configPeriod > 0 {
		return time.Duration(configPeriod) * time.Second
	}
	return envSeconds(heartbeatEnv, defaultHeartbeatSeconds, ctx, "XRAY_WS_HEARTBEAT_SECONDS")
}

// resolveIdleTimeout returns the effective inbound-inactivity watchdog threshold.
// It is disabled when heartbeats are disabled or when the env value is 0.
// Values below 2x heartbeat are clamped to 2x heartbeat.
func resolveIdleTimeout(heartbeat time.Duration, ctx context.Context) time.Duration {
	if heartbeat <= 0 {
		return 0
	}
	idle := envSeconds(idleTimeoutEnv, defaultIdleTimeoutSeconds, ctx, "XRAY_WS_IDLE_TIMEOUT_SECONDS")
	if idle <= 0 {
		return 0
	}
	if minIdle := 2 * heartbeat; idle < minIdle {
		errors.LogWarning(ctx, "websocket: XRAY_WS_IDLE_TIMEOUT_SECONDS (", idle, ") is less than 2x heartbeat (", minIdle, "); clamping to ", minIdle)
		idle = minIdle
	}
	return idle
}

// resolveReadHeaderTimeout returns the effective HTTP ReadHeaderTimeout of the WS server.
// Unset or invalid -> 90s; >0 -> that value; 0 -> no timeout (with warning); 4 -> legacy behavior.
// 90s is comfortably above cloudflared's default 30s keepAliveTimeout so cloudflared always
// closes idle origin connections first, removing the boundary race.
func resolveReadHeaderTimeout(ctx context.Context) time.Duration {
	timeout := envSeconds(readHeaderTimeoutEnv, defaultReadHeaderTimeoutSecond, ctx, "XRAY_WS_READ_HEADER_TIMEOUT_SECONDS")
	if timeout == 0 {
		errors.LogWarning(ctx, "websocket: XRAY_WS_READ_HEADER_TIMEOUT_SECONDS=0 disables ReadHeaderTimeout (slowloris risk on non-loopback)")
	}
	return timeout
}

// resolveStatsLogInterval returns how often the aggregated stats line is logged.
// Unset -> 300s; 0 disables the periodic stats log.
func resolveStatsLogInterval(ctx context.Context) time.Duration {
	return envSeconds(statsLogSecondsEnv, defaultStatsLogSeconds, ctx, "XRAY_WS_STATS_LOG_SECONDS")
}

// resolveHeartbeatJitterPercent returns the heartbeat jitter percentage.
// Unset -> 20; 0 disables jitter (fixed interval, phase-2 behavior); valid range 0..50;
// invalid or out-of-range values log a warning and fall back to 20.
func resolveHeartbeatJitterPercent(ctx context.Context) int {
	raw := heartbeatJitterEnv.GetValue(func() string { return envNotSet })
	if raw == envNotSet {
		return defaultHeartbeatJitterPercent
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < 0 || v > maxHeartbeatJitterPercent {
		errors.LogWarning(ctx, "websocket: invalid XRAY_WS_HEARTBEAT_JITTER_PERCENT=", raw, ", using default ", defaultHeartbeatJitterPercent)
		return defaultHeartbeatJitterPercent
	}
	return v
}

// trustCFIPEnabled reports whether CF-Connecting-IP / X-Forwarded-For extraction is enabled.
func trustCFIPEnabled() bool {
	raw := trustCFIPEnv.GetValue(func() string { return "" })
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
