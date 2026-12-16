package server

import (
	"log/slog"
	"net"
	"net/http"

	"github.com/mamonth/oasmock/internal/extensions"
)

// executeHTTPDrop closes the HTTP transport without writing any response bytes.
// reset triggers a TCP RST where possible; close performs a clean FIN.
func executeHTTPDrop(w http.ResponseWriter, mode extensions.DropMode) {
	if mode == extensions.DropNone {
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		// HTTP/2 and wrapped writers that cannot hijack: there is no portable
		// way to drop the stream without a response; best-effort debug only.
		slog.Debug("HTTP drop requested but response writer cannot hijack", "drop", mode)
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		slog.Debug("HTTP drop hijack failed", "drop", mode, "err", err)
		return
	}
	closeConnWithMode(conn, mode == extensions.DropReset)
}

// closeConnWithMode closes conn, optionally forcing a TCP RST via SO_LINGER=0.
func closeConnWithMode(conn net.Conn, reset bool) {
	if conn == nil {
		return
	}
	if reset {
		if tcp := unwrapTCPConn(conn); tcp != nil {
			_ = tcp.SetLinger(0)
		}
	}
	_ = conn.Close()
}

// unwrapTCPConn resolves the underlying *net.TCPConn through TLS/wrapper
// connections when exposed by a NetConn() method.
func unwrapTCPConn(conn net.Conn) *net.TCPConn {
	for depth := 0; conn != nil && depth < 8; depth++ {
		if tcp, ok := conn.(*net.TCPConn); ok {
			return tcp
		}
		unwrapper, ok := conn.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		next := unwrapper.NetConn()
		if next == conn {
			return nil
		}
		conn = next
	}
	return nil
}
