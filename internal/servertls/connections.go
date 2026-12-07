package servertls

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type certificateConn struct {
	net.Conn
	selected atomic.Pointer[tls.Certificate]
	registry *sync.Map
	policy   atomic.Pointer[listenerPolicy]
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
	if tracked, ok := conn.(*certificateConn); ok {
		return context.WithValue(ctx, certificateConnKey{}, tracked)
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
	if (m.options.Mode != Auto && !m.options.ApplicationManaged) || !ok {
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
	if !m.options.ApplicationManaged && m.activation.State == rolledBack && !m.activation.RestoredVerified && m.confirmed != nil {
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
			if selected := conn.selected.Load(); (selected != nil && selected != current) || (conn.policy.Load() != m.policy.Load()) {
				_ = conn.Close()
			}
			return true
		})
	})
}

type listenerPolicy struct {
	runtime bool
	mode    string
	ingress Ingress
}

func (m *Manager) installPolicy(settings TransportSettings, runtime bool) {
	ingress, _ := NewIngress(settings.Mode, settings.PublicBaseURL, settings.TrustedProxies)
	m.policy.Store(&listenerPolicy{mode: settings.Mode, ingress: ingress, runtime: runtime})
}

type transportListener struct {
	net.Listener
	manager *Manager
	config  *tls.Config
}

func (l transportListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tracked := c.(*certificateConn)
	p := l.manager.policy.Load()
	tracked.policy.Store(p)
	if nativeMode(p.mode) {
		return tls.Server(tracked, l.config), nil
	}
	return tracked, nil
}

// Keep one bound socket. Each accepted connection uses a single policy for its lifetime.
func (m *Manager) TransportListener(tracked net.Listener, cfg *tls.Config) net.Listener {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.installPolicy(m.confirmedTransport(), m.activation.ConfirmedTransport != nil)
	if m.activation.State == rolledBack && !m.activation.RestoredVerified && m.confirmed != nil {
		go m.verifyActivation(m.activation.ID, m.confirmed, m.activation.ConfirmedExternal, true)
	}
	return transportListener{tracked, m, cfg}
}

func (m *Manager) TransportHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _ := r.Context().Value(certificateConnKey{}).(*certificateConn)
		p := m.policy.Load()
		if conn == nil || conn.policy.Load() != p {
			w.Header().Set("Connection", "close")
			http.Error(w, "Reconnect to the active listener.", http.StatusMisdirectedRequest)
			return
		}
		if p.mode == Disabled && p.runtime && !strings.EqualFold(r.Host, p.ingress.HTTPHost()) && r.URL.Path != "/readyz" && r.URL.Path != "/healthz" {
			http.Error(w, "Use the configured HTTP origin.", http.StatusMisdirectedRequest)
			return
		}
		if p.mode == External {
			p.ingress.Wrap(next).ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RuntimeHTTP binds plain HTTP administration and its separate cookie to the explicit public authority.
func RuntimeHTTP(r *http.Request) bool {
	conn, _ := r.Context().Value(certificateConnKey{}).(*certificateConn)
	return r.TLS == nil && conn != nil && conn.policy.Load() != nil && conn.policy.Load().runtime && conn.policy.Load().mode == Disabled && strings.EqualFold(r.Host, conn.policy.Load().ingress.HTTPHost())
}

func (m *Manager) candidateConnection(ctx context.Context) bool {
	if m.candidate == nil {
		return false
	}
	if p := m.policy.Load(); p != nil && !nativeMode(p.mode) {
		conn, _ := ctx.Value(certificateConnKey{}).(*certificateConn)
		return conn != nil && conn.policy.Load() == p && (p.mode != External || ExternalIngressVerified(ctx))
	}
	return selectedCertificate(ctx) == m.candidate
}

func ManagedPlainConnection(r *http.Request) bool {
	conn, _ := r.Context().Value(certificateConnKey{}).(*certificateConn)
	if r.TLS != nil || conn == nil || conn.policy.Load() == nil {
		return false
	}
	p := conn.policy.Load()
	return p.mode == Disabled && (!p.runtime || strings.EqualFold(r.Host, p.ingress.HTTPHost()))
}
