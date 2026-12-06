// Command alauda-validate runs one operator-selected deployment check.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/company/service-registry/internal/address"
)

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("choose ingress, egress, restore-sqlite or restore-postgres")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	timeout := flags.Duration("timeout", 10*time.Second, "total validation budget")
	var check func(context.Context) error
	switch args[0] {
	case "ingress":
		origin := flags.String("origin", "", "authorized HTTPS origin")
		httpOrigin := flags.String("http-origin", "", "optional authorized HTTP origin for redirect check")
		days := flags.Int("min-days", 14, "minimum remaining certificate validity")
		check = func(ctx context.Context) error {
			return ingress(ctx, *origin, *httpOrigin, *days, &tls.Config{MinVersion: tls.VersionTLS12}, out)
		}
	case "egress":
		peer := flags.String("peer", "", "authorized test listener IP:port")
		expect := flags.String("expect", "", "connect or timeout")
		check = func(ctx context.Context) error { return egress(ctx, *peer, *expect, out) }
	case "restore-sqlite", "restore-postgres":
		var bin *string
		if args[0] == "restore-postgres" {
			bin = flags.String("pg-bin", "", "trusted local PostgreSQL bin directory")
		}
		backup := flags.String("backup", "", "offline authorized backup")
		digest := flags.String("sha256", "", "expected SHA-256 from backup inventory")
		service := flags.String("service", "", "representative registered service")
		env := flags.String("environment", "", "representative deployment environment")
		check = func(ctx context.Context) error {
			if bin != nil {
				return restorePostgres(ctx, *bin, *backup, *digest, *service, *env, out)
			}
			return restoreSQLite(ctx, *backup, *digest, *service, *env, out)
		}
	default:
		return errors.New("unknown validation")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *timeout < time.Second || *timeout > 30*time.Minute {
		return errors.New("invalid validation arguments")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	return check(ctx)
}

func origin(value, scheme string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != scheme || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("supply an explicit origin without credentials, path or query")
	}
	return u, nil
}

func ingress(ctx context.Context, value, plain string, days int, config *tls.Config, out io.Writer) error {
	u, err := origin(value, "https")
	if err != nil {
		return err
	}
	if days < 1 || days > 365 {
		return errors.New("invalid minimum certificate lifetime")
	}
	var httpURL *url.URL
	if plain != "" {
		httpURL, err = origin(plain, "http")
		if err != nil || httpURL.Hostname() != u.Hostname() {
			return errors.New("HTTP check requires the same authorized hostname")
		}
	}
	tr := &http.Transport{TLSClientConfig: config, DisableKeepAlives: true, MaxResponseHeaderBytes: 16384}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(base *url.URL, path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", base.JoinPath(path).String(), nil)
		if err != nil {
			return nil, errors.New("invalid origin")
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, errors.New("connection, TLS trust or hostname validation failed")
		}
		resp.Body.Close()
		return resp, nil
	}
	for _, path := range []string{"healthz", "api/v1/settings"} {
		resp, err := get(u, path)
		if err != nil {
			return err
		}
		if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || time.Until(resp.TLS.PeerCertificates[0].NotAfter) < time.Duration(days)*24*time.Hour {
			return errors.New("insufficient verified certificate lifetime")
		}
		if path == "healthz" && resp.StatusCode != 200 || path != "healthz" && resp.StatusCode != 401 && resp.StatusCode != 403 {
			return errors.New("unexpected liveness or anonymous administrative response")
		}
		fmt.Fprintf(out, "%s status=%d tls=%s expires=%s\n", path, resp.StatusCode, tls.VersionName(resp.TLS.Version), resp.TLS.PeerCertificates[0].NotAfter.UTC().Format(time.RFC3339))
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	for _, v := range []uint16{tls.VersionTLS10, tls.VersionTLS11} {
		legacy := config.Clone()
		legacy.MinVersion, legacy.MaxVersion = v, v
		dialer := tls.Dialer{Config: legacy}
		// Handshake only. Never send an HTTP request or credentials over a legacy session.
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
		if err == nil {
			conn.Close()
			return errors.New("ingress accepted legacy TLS")
		}
		var alert *net.OpError
		if !errors.As(err, &alert) || alert.Op != "remote error" || alert.Err.Error() != tls.AlertError(70).Error() {
			return errors.New("legacy TLS rejection inconclusive; verify ingress protocol configuration")
		}
	}
	fmt.Fprintln(out, "TLS 1.0 and 1.1 rejected with protocol_version alerts")
	if httpURL != nil {
		resp, err := get(httpURL, "healthz")
		if err != nil {
			return err
		}
		next, err := resp.Location()
		if err != nil || next.String() != u.JoinPath("healthz").String() || !(resp.StatusCode == 301 || resp.StatusCode == 302 || resp.StatusCode == 307 || resp.StatusCode == 308) {
			return errors.New("HTTP did not redirect to the authorized HTTPS health URL")
		}
		fmt.Fprintln(out, "HTTP redirect verified")
	}
	return nil
}

func egress(ctx context.Context, raw, expect string, out io.Writer) error {
	peer, err := netip.ParseAddrPort(raw)
	if err != nil || peer.Port() == 0 || address.ProtectedAddressReason(peer.Addr().Unmap()) != "" || expect != "connect" && expect != "timeout" {
		return errors.New("use one controlled unicast IP and port and an explicit expectation")
	}
	dial := net.Dialer{}
	conn, err := dial.DialContext(ctx, "tcp", peer.String())
	if err == nil {
		conn.Close()
		if expect != "connect" {
			return errors.New("controlled negative listener was reachable")
		}
		fmt.Fprintln(out, "controlled listener reachable")
		return nil
	}
	if expect == "timeout" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		fmt.Fprintln(out, "connection timed out; confirm listener health and correlate firewall logs")
		return nil
	}
	return errors.New("unexpected or inconclusive connection result")
}
func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
