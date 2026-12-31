package websocket

import (
	"net"
	"net/http"
	"strings"

	http_proto "github.com/xtls/xray-core/common/protocol/http"
)

// resolveClientAddr returns the client address used for logging/statistics.
// When trustCF is true and the direct peer is loopback (i.e. cloudflared on the same host),
// CF-Connecting-IP is preferred (Cloudflare always overwrites it), then the last entry of
// X-Forwarded-For (Cloudflare appends the real client IP at the end).
// In every other case the legacy ApplyTrustedXForwardedFor path is used unchanged.
func resolveClientAddr(header http.Header, trusted []string, remoteAddr net.Addr, trustCF bool) net.Addr {
	if !trustCF || !isLoopbackAddr(remoteAddr) {
		return http_proto.ApplyTrustedXForwardedFor(header, trusted, remoteAddr)
	}
	if ip := net.ParseIP(strings.TrimSpace(header.Get("CF-Connecting-IP"))); ip != nil {
		return &net.TCPAddr{IP: ip, Port: 0}
	}
	if ip := lastForwardedIP(header.Values("X-Forwarded-For")); ip != nil {
		return &net.TCPAddr{IP: ip, Port: 0}
	}
	return remoteAddr
}

func isLoopbackAddr(addr net.Addr) bool {
	tcpAddr, ok := addr.(*net.TCPAddr)
	return ok && tcpAddr.IP != nil && tcpAddr.IP.IsLoopback()
}

func lastForwardedIP(values []string) net.IP {
	joined := strings.Join(values, ",")
	parts := strings.Split(joined, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if ip := net.ParseIP(strings.TrimSpace(parts[i])); ip != nil {
			return ip
		}
	}
	return nil
}
