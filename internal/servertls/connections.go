package servertls

import (
	"context"
	"crypto/tls"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type certificateConn struct {
	net.Conn
	selected atomic.Pointer[tls.Certificate]
	registry *sync.Map
}

func (c *certificateConn) Close() error {
	c.registry.Delete(c)
	return c.Conn.Close()
}

type certificateListener struct {
	net.Listener
	registry *sync.Map
}

func (l certificateListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tracked := &certificateConn{Conn: conn, registry: l.registry}
	l.registry.Store(tracked, struct{}{})
	return tracked, nil
}

type certificateConnKey struct{}

// TLSConnectionContext records the underlying connection, which sees certificate selection in GetCertificate.
func TLSConnectionContext(ctx context.Context, conn net.Conn) context.Context {
	if secured, ok := conn.(*tls.Conn); ok {
		if tracked, ok := secured.NetConn().(*certificateConn); ok {
			return context.WithValue(ctx, certificateConnKey{}, tracked)
		}
	}
	return ctx
}

func selectedCertificate(ctx context.Context) *tls.Certificate {
	if conn, ok := ctx.Value(certificateConnKey{}).(*certificateConn); ok {
		return conn.selected.Load()
	}
	return nil
}

// ActivationListener pins the verification socket to the address actually bound by Core.
// Only wildcard listeners are probed via the matching loopback address.
func (m *Manager) ActivationListener(listener net.Listener, record func(ActivationEvent)) net.Listener {
	bound, ok := listener.Addr().(*net.TCPAddr)
	if m.options.Mode != Auto || !ok {
		return listener
	}
	host := bound.IP.String()
	if bound.IP.IsUnspecified() {
		host = "::1"
		if bound.IP.To4() != nil {
			host = "127.0.0.1"
		}
	} else if bound.Zone != "" {
		host += "%" + bound.Zone
	}
	m.mu.Lock()
	m.probeAddress = net.JoinHostPort(host, strconv.Itoa(bound.Port))
	m.recordActivation = record
	if m.activation.State == rolledBack && !m.activation.RestoredVerified && m.confirmed != nil {
		go m.verifyActivation(m.activation.ID, m.confirmed, m.activation.ConfirmedExternal, true)
	}
	m.mu.Unlock()
	return certificateListener{Listener: listener, registry: &m.connections}
}

func (m *Manager) drainPreviousConnections() {
	// Give the activation/rollback response and in-flight work a short grace period.
	// Closing the old socket stops both HTTP/1.1 pooling and new streams on HTTP/2.
	time.AfterFunc(2*time.Second, func() {
		current := m.current.Load()
		m.connections.Range(func(key, _ any) bool {
			conn := key.(*certificateConn)
			if selected := conn.selected.Load(); selected != nil && selected != current {
				_ = conn.Close()
			}
			return true
		})
	})
}
