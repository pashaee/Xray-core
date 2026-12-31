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
	defaultHeartbeatSeconds = 30
)

var (
	heartbeatEnv = platform.NewEnvFlag("xray.ws.heartbeat.seconds")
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
