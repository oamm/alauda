package servertls

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type Manager struct {
	mounted          *tls.Certificate
	policy           atomic.Pointer[listenerPolicy]
	options          Options
	lock             *os.File
	root             *os.Root
	ca               *authority
	current          atomic.Pointer[tls.Certificate]
	mu               sync.Mutex
	closed           bool
	lastError        string
	activation       activationRecord
	activationError  string
	confirmed        *tls.Certificate
	candidate        *tls.Certificate
	activationTimer  *time.Timer
	connections      sync.Map
	probeAddress     string
	approvedRoots    *x509.CertPool
	recordActivation func(ActivationEvent)
}

func Open(options Options, now time.Time) (*Manager, string, error) {
	if options.Mode == Auto {
		hosts, err := NormalizeHosts(options.Hosts)
		if err != nil {
			return nil, "", err
		}
		options.Hosts = hosts
	}
	m := &Manager{options: options}
	switch options.Mode {
	case Disabled, External:
	case Manual:
		cert, err := tls.LoadX509KeyPair(options.CertFile, options.KeyFile)
		if err != nil {
			return nil, "", errors.New("manual TLS certificate and key could not be loaded; verify the mounted PEM pair")
		}
		if now.Before(cert.Leaf.NotBefore) || !now.Before(cert.Leaf.NotAfter) {
			return nil, "", errors.New("manual TLS certificate is expired or not yet valid; provision a valid PEM pair")
		}
		m.current.Store(&cert)
		m.confirmed = &cert
		m.mounted = &cert
		if options.ApplicationManaged && len(options.Hosts) == 0 {
			names, e := NormalizeHosts(certificateHosts(cert.Leaf))
			if e != nil {
				m.options.ApplicationManaged = false
				m.options.DelegationIssue = "Core could not derive authorized listener identities from the mounted certificate. Configure exact DNS or IP identities in server.tlsHosts."
			} else {
				m.options.Hosts = names
				m.options.RequiredHosts = names[:1]
			}
		}
	case Auto:
	default:
		return nil, "", errors.New("invalid TLS mode")
	}
	if options.ApplicationManaged {
		m.approvedRoots, _ = x509.SystemCertPool()
	}
	if options.ActivationCAFile != "" {
		m.approvedRoots = x509.NewCertPool()
		if err := AddActivationRoots(m.approvedRoots, options.ActivationCAFile); err != nil {
			m.Close()
			return nil, "", err
		}
	}
	if options.Mode != Auto {
		if !m.options.ApplicationManaged {
			return m, "", nil
		}
		// Bootstrap deployments do not need writable certificate storage until their first change.
		if _, err := os.Lstat(options.Directory + ".lock"); errors.Is(err, os.ErrNotExist) {
			if _, err = os.Lstat(options.Directory); errors.Is(err, os.ErrNotExist) {
				return m, "", nil
			}
		}
	}
	if err := m.openManaged(); err != nil {
		m.Close()
		return nil, "", err
	}
	event, err := m.startManaged(now)
	if err != nil {
		m.Close()
		return nil, "", err
	}
	return m, event, nil
}

func (m *Manager) openManaged() error {
	_, err := NormalizeHosts(m.options.Hosts)
	if err != nil {
		return err
	}

	if m.options.Directory == "" {
		return errors.New("managed TLS requires a dedicated certificate directory")
	}
	path, err := filepath.Abs(m.options.Directory)
	if err != nil || filepath.Dir(path) == path {
		return errors.New("invalid managed TLS directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("cannot create managed TLS parent directory")
	}
	m.lock, err = takeLock(path + ".lock")
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	m.root, err = openManagedDirectory(path)
	if err != nil {
		return err
	}
	return nil
}

func (m *Manager) startManaged(now time.Time) (string, error) {
	path, _ := filepath.Abs(m.options.Directory)
	empty := m.root == nil
	if !empty {
		entries, err := os.ReadDir(path)
		if err != nil {
			return "", errors.New("cannot inspect managed TLS directory")
		}
		empty = len(entries) == 0
	}
	if empty {
		mark, err := m.lock.Stat()
		if err != nil || mark.Size() != 0 {
			return "", errors.New("managed TLS state is missing; restore the original CA and server bundle before restarting")
		}
		if m.root != nil {
			m.root.Close()
			m.root = nil
		}
		ca, err := createAuthority(now)
		if err != nil {
			return "", errors.New("could not generate the dedicated server TLS authority")
		}
		key, err := encodeKey(ca.key)
		if err != nil {
			return "", errors.New("could not encode the dedicated server TLS key")
		}
		defer clear(key)
		bundle, cert, err := ca.issue(m.options.Hosts, now)
		if err != nil {
			return "", err
		}
		defer clear(bundle)
		if err := initializeDirectory(path, ca.public, key, bundle); err != nil {
			return "", err
		}
		m.root, err = openManagedDirectory(path)
		if err != nil {
			return "", err
		}
		ca.key = nil
		m.ca = ca
		if m.mounted != nil {
			cert = m.mounted
		}
		m.confirmed = cert
		m.current.Store(cert)
		return "initialized", m.markInitialized()
	}
	ca, err := m.loadAuthority(now)
	if err != nil {
		return "", err
	}
	ca.key = nil
	m.ca = ca
	bundle, err := readMaterial(m.root, serverBundle, true)
	if err != nil {
		return "", err
	}
	defer clear(bundle)
	cert, err := ca.parseServer(bundle, now)
	if err != nil {
		return "", err
	}
	if m.mounted != nil {
		cert = m.mounted
	}
	m.confirmed = cert
	m.current.Store(cert)
	if err := m.markInitialized(); err != nil {
		return "", err
	}
	if err := m.loadActivation(now); err != nil {
		return "", err
	}
	if !nativeMode(m.confirmedTransport().Mode) {
		return "", nil
	}
	if m.activationError != "" || m.activation.ConfirmedExternal || m.confirmed == m.mounted {
		if !now.Before(m.current.Load().Leaf.NotAfter) {
			return "", errors.New("no valid confirmed TLS certificate; follow the local recovery procedure")
		}
		return "", nil
	}
	cert = m.current.Load()
	settings := m.confirmedTransport()
	switch {
	case settings.Mode == Auto && !slices.Equal(certificateHosts(cert.Leaf), settings.Hosts):
		return "hosts_changed", m.renewLocked(now)
	case settings.AutoRenew && !now.Before(cert.Leaf.NotAfter.Add(-RenewalWindow)):
		return "renewed", m.renewLocked(now)
	case !now.Before(cert.Leaf.NotAfter):
		return "", errors.New("managed TLS server certificate has expired; enable automatic renewal or restore valid material")
	default:
		return "", nil
	}
}

func (m *Manager) markInitialized() error {
	if _, err := m.lock.WriteAt([]byte("Alauda managed server TLS v1\n"), 0); err != nil || m.lock.Sync() != nil {
		return errors.New("cannot persist managed TLS initialization marker")
	}
	return nil
}

func (m *Manager) loadAuthority(now time.Time) (*authority, error) {
	cert, err := readMaterial(m.root, "ca.crt", false)
	if err != nil {
		return nil, err
	}
	key, err := readMaterial(m.root, "ca.key", true)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return parseAuthority(cert, key, now)
}

func (m *Manager) Renew(now time.Time) error {
	if m.options.Mode != Auto {
		return errors.New("server certificate renewal requires managed TLS")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.renewLocked(now)
}

func (m *Manager) renewLocked(now time.Time) (err error) {
	if m.closed {
		return errors.New("managed TLS is shutting down")
	}
	if m.activation.pending() || m.activationError != "" || m.activation.ConfirmedExternal {
		return ErrActivationConflict
	}
	defer func() {
		m.lastError = ""
		if err != nil {
			m.lastError = "Server certificate renewal failed. Check Core logs and certificate storage."
		}
	}()
	ca, err := m.loadAuthority(now)
	if err != nil {
		return err
	}
	if !bytes.Equal(ca.certificate.Raw, m.ca.certificate.Raw) {
		return errors.New("managed TLS authority changed on disk; restore the active CA or perform a planned trust migration")
	}
	bundle, cert, err := ca.issue(m.confirmedTransport().Hosts, now)
	if err != nil {
		return err
	}
	defer clear(bundle)
	committed := false
	if len(m.activation.ConfirmedPEM) != 0 {
		next := m.activation
		next.ConfirmedPEM = bundle
		committed, err = m.saveActivation(next)
	} else {
		committed, err = replaceBundle(m.root, bundle)
	}
	if committed {
		m.confirmed = cert
		m.current.Store(cert)
	}
	return err
}

func (m *Manager) Run(ctx context.Context, record func(error)) {
	if !m.options.ApplicationManaged && (m.options.Mode != Auto || !m.options.AutoRenew) {
		return
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.mu.Lock()
			due := !m.closed && m.activationError == "" && m.confirmedTransport().Mode == Auto && m.confirmedTransport().AutoRenew && !m.activation.pending() &&
				!m.activation.ConfirmedExternal && !now.Before(m.current.Load().Leaf.NotAfter.Add(-RenewalWindow))
			var err error
			if due {
				err = m.renewLocked(now)
			}
			m.mu.Unlock()
			if due {
				record(err)
			}
		}
	}
}

func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert := m.current.Load()
	now := time.Now()
	if cert == nil || now.Before(cert.Leaf.NotBefore) || !now.Before(cert.Leaf.NotAfter) {
		return nil, errors.New("no currently valid server TLS certificate")
	}
	if hello != nil {
		if conn, ok := hello.Conn.(*certificateConn); ok {
			conn.selected.Store(cert)
		}
	}
	return cert, nil
}

func (m *Manager) PublicCA() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ca == nil {
		return nil
	}
	return bytes.Clone(m.ca.public)
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	if m.activationTimer != nil {
		m.activationTimer.Stop()
	}
	if m.root != nil {
		m.root.Close()
	}
	if m.lock != nil {
		m.lock.Close()
	}
}

func (m *Manager) ApplicationManaged() bool { return m.options.ApplicationManaged }
