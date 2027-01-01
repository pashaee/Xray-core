package websocket

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/websocket"
	"github.com/xtls/xray-core/transport/internet"
	v2tls "github.com/xtls/xray-core/transport/internet/tls"
)

type requestHandler struct {
	host           string
	path           string
	ln             *Listener
	socketSettings *internet.SocketConfig
	trustCF        bool
}

var replacer = strings.NewReplacer("+", "-", "/", "_", "=", "")

func (h *requestHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if len(h.host) > 0 && !internet.IsValidHTTPHost(request.Host, h.host) {
		rejectedHost.Add(1)
		errors.LogDebug(h.ln.ctx, "failed to validate host, request:", request.Host, ", config:", h.host)
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	if request.URL.Path != h.path {
		rejectedPath.Add(1)
		errors.LogDebug(h.ln.ctx, "failed to validate path, request:", request.URL.Path, ", config:", h.path)
		writer.WriteHeader(http.StatusNotFound)
		return
	}

	var extraReader io.Reader
	protocol := ""
	if str := request.Header.Get("Sec-WebSocket-Protocol"); str != "" {
		if ed, err := base64.RawURLEncoding.DecodeString(replacer.Replace(str)); err == nil && len(ed) > 0 {
			extraReader = bytes.NewReader(ed)
			protocol = str
		}
	}

	conn, err := websocket.Upgrade(writer, request, protocol)
	if err != nil {
		rejectedUpgrade.Add(1)
		errors.LogDebugInner(h.ln.ctx, err, "failed to convert to WebSocket connection")
		return
	}

	remoteAddr := conn.RemoteAddr()
	var trustedXFF []string
	if h.socketSettings != nil {
		trustedXFF = h.socketSettings.TrustedXForwardedFor
	}
	remoteAddr = resolveClientAddr(request.Header, trustedXFF, remoteAddr, h.trustCF)

	// The upgraded connection outlives ServeHTTP and its request context.
	connCtx := internet.CaptureOriginalDestination(h.ln.ctx, conn.Conn, h.socketSettings)
	h.ln.addConn(connCtx, newServerConnection(conn, remoteAddr, extraReader, h.ln.heartbeatPeriod, h.ln.idleTimeout))
}

type Listener struct {
	sync.Mutex
	ctx             context.Context
	server          http.Server
	listener        net.Listener
	config          *Config
	addConn         internet.ConnHandler
	heartbeatPeriod time.Duration
	idleTimeout     time.Duration
	statsStop       chan struct{}
	statsCloseOnce  sync.Once
}

func ListenWS(ctx context.Context, address net.Address, port net.Port, streamSettings *internet.MemoryStreamConfig, addConn internet.ConnHandler) (internet.Listener, error) {
	l := &Listener{
		ctx:     ctx,
		addConn: addConn,
	}
	wsSettings := streamSettings.ProtocolSettings.(*Config)
	l.config = wsSettings
	l.heartbeatPeriod = resolveHeartbeatPeriod(wsSettings.HeartbeatPeriod, ctx)
	l.idleTimeout = resolveIdleTimeout(l.heartbeatPeriod, ctx)
	errors.LogInfo(ctx, "websocket: heartbeat period ", l.heartbeatPeriod, ", idle timeout ", l.idleTimeout)
	if statsInterval := resolveStatsLogInterval(ctx); statsInterval > 0 {
		l.statsStop = make(chan struct{})
		go l.logStatsLoop(statsInterval)
	}
	if l.config != nil {
		if streamSettings.SocketSettings == nil {
			streamSettings.SocketSettings = &internet.SocketConfig{}
		}
		streamSettings.SocketSettings.AcceptProxyProtocol = l.config.AcceptProxyProtocol || streamSettings.SocketSettings.AcceptProxyProtocol
	}
	var listener net.Listener
	var err error
	var addr net.Addr
	if port == net.Port(0) { // unix
		addr = &net.UnixAddr{Name: address.Domain(), Net: "unix"}
	} else { // tcp
		addr = &net.TCPAddr{IP: address.IP(), Port: int(port)}
	}
	listener, err = streamSettings.FinalMask.ListenTCP(ctx, addr)
	if err != nil {
		return nil, errors.New("failed to listen ", addr.Network(), "(for WS) on ", address, ":", port).Base(err)
	}
	errors.LogInfo(ctx, "listening ", addr.Network(), "(for WS) on ", address, ":", port)

	if streamSettings.SocketSettings != nil && streamSettings.SocketSettings.AcceptProxyProtocol {
		errors.LogWarning(ctx, "accepting PROXY protocol")
	}

	if config := v2tls.ConfigFromStreamSettings(streamSettings); config != nil {
		if tlsConfig := config.GetTLSConfig(); tlsConfig != nil {
			listener = tls.NewListener(listener, tlsConfig)
		}
	}

	l.listener = internet.NewOnceCloseListener(listener)

	l.server = http.Server{
		Handler: &requestHandler{
			host:           wsSettings.Host,
			path:           wsSettings.GetNormalizedPath(),
			ln:             l,
			socketSettings: streamSettings.SocketSettings,
			trustCF:        trustCFIPEnabled(),
		},
		ReadHeaderTimeout: resolveReadHeaderTimeout(ctx),
		MaxHeaderBytes:    8192,
	}

	go func() {
		if err := l.server.Serve(l.listener); err != nil {
			errors.LogWarningInner(ctx, err, "failed to serve http for WebSocket")
		}
	}()

	return l, err
}

// Addr implements net.Listener.Addr().
func (ln *Listener) Addr() net.Addr {
	return ln.listener.Addr()
}

func (ln *Listener) logStatsLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ln.statsStop:
			return
		case <-ticker.C:
			active, ping, idle, normal, pings, pongs := statsSnapshot()
			rejPath, rejHost, rejUpgrade := rejectedSnapshot()
			errors.LogInfo(ln.ctx, statsLogLine(active, ping, idle, normal, pings, pongs, rejPath, rejHost, rejUpgrade, runtime.NumGoroutine()))
		}
	}
}

// Close implements net.Listener.Close().
func (ln *Listener) Close() error {
	ln.statsCloseOnce.Do(func() {
		if ln.statsStop != nil {
			close(ln.statsStop)
		}
	})
	if err := ln.server.Close(); err != nil {
		return err
	}
	// Serve may not have registered the listener with the server yet.
	return ln.listener.Close()
}
