package alerts

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/address"
)

// NewDeploymentSender builds transports only for exact destinations approved at startup.
func NewDeploymentSender(targets map[string]string) *Sender {
	s := &Sender{clients: make(map[string]*http.Client, len(targets))}
	for raw, ip := range targets {
		authority, pinned, err := address.WebhookTarget(raw, ip)
		if err != nil {
			continue
		}
		transport := &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, MaxResponseHeaderBytes: 16 << 10,
			MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if network != "tcp" || addr != authority {
					return nil, errors.New("unapproved notification destination")
				}
				var d net.Dialer
				return address.DialPinned(ctx, d.DialContext, pinned)
			},
		}
		s.clients[raw] = &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return s
}
