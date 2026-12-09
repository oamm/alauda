package health

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/address"
	"github.com/jackc/pgx/v5/pgproto3"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func probeTCP(ctx context.Context, x execution, result *v1.HealthResult) {
	conn, err := x.dial(ctx)
	if err != nil {
		networkFailure(result, err)
		return
	}
	_ = conn.Close()
	result.Success = true
}

func probeHTTP(ctx context.Context, x execution, result *v1.HealthResult) {
	settings := x.Check.GetMetadata()
	scheme := "http"
	if x.Check.GetType() == v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTPS {
		scheme = "https"
	}
	// Persisted HTTP checks on an HTTPS endpoint retain their scheme.
	if settings["scheme"] == "https" {
		scheme = "https"
	}
	path := setting(settings, "path", x.Path)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	url, err := address.FormatValue(scheme, x.Address, x.Port, path)
	if err != nil {
		fail(result, "invalid_target", "InvalidConfiguration", "The HTTP path or target is not permitted.", "Unknown")
		return
	}
	method := setting(settings, "httpMethod", http.MethodGet)
	if method != http.MethodGet && method != http.MethodHead {
		fail(result, "invalid_request", "InvalidConfiguration", "Only GET or HEAD is permitted.", "Unknown")
		return
	}
	req, err := http.NewRequestWithContext(x.traceTLS(ctx), method, url, nil)
	if err != nil {
		fail(result, "invalid_request", "InvalidConfiguration", "The HTTP request is invalid.", "Unknown")
		return
	}
	resp, err := x.client(false).Do(req)
	if err != nil {
		httpNetworkFailure(ctx, result, err)
		return
	}
	defer resp.Body.Close()
	result.StatusCode = int32(resp.StatusCode)
	x.diag.detected()
	// Access challenges prove HTTP framing but provide no application health signal.
	if x.diag.objective != "" {
		switch resp.StatusCode {
		case 401:
			fail(result, "unexpected_status", "AuthenticationRequired", "The service is reachable and responds using the expected protocol. Authentication is required to verify operational health.", "Unknown")
			return
		case 403, 407:
			fail(result, "unexpected_status", "AuthorizationDenied", "The HTTP endpoint denied access to the health operation.", "Unknown")
			return
		}
	}
	if !matchHTTPStatus(setting(settings, "expectedStatus", "200-299"), resp.StatusCode) {
		if resp.StatusCode == 401 || resp.StatusCode == 407 {
			fail(result, "unexpected_status", "AuthenticationRequired", "The HTTP endpoint requires authentication.", "Unknown")
		} else {
			if resp.StatusCode != 403 {
				x.diag.operational("Unhealthy")
			}
			fail(result, "unexpected_status", "UnexpectedHttpStatus", fmt.Sprintf("Received HTTP status %d.", resp.StatusCode), "Unhealthy")
		}
		return
	}
	if marker := settings["expectedBody"]; marker != "" {
		if !shortMarker.MatchString(marker) || method != http.MethodGet {
			fail(result, "invalid_request", "InvalidConfiguration", "The HTTP response marker is invalid.", "Unknown")
			return
		}
		const maxBody = 64 << 10
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			httpNetworkFailure(ctx, result, err)
			return
		}
		if len(body) > maxBody || !bytes.Contains(body, []byte(marker)) {
			x.diag.operational("Unhealthy")
			fail(result, "unexpected_body", "UnexpectedBody", "The expected marker was not confirmed within the response size limit.", "Unhealthy")
			return
		}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 || x.diag.objective != "" && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		x.diag.operational("Healthy")
	}
	result.Success = true
}

func httpNetworkFailure(ctx context.Context, result *v1.HealthResult, err error) {
	// The transport can close the socket at its deadline before the context
	// timer is dispatched. Keep deadline failures distinct from network faults.
	if ctxErr := ctx.Err(); ctxErr != nil {
		err = ctxErr
	} else if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		err = context.DeadlineExceeded
	}
	networkFailure(result, err)
}

func matchHTTPStatus(raw string, code int) bool {
	if !validStatuses(raw) {
		return false
	}
	for _, entry := range strings.Split(raw, ",") {
		first, last, ranged := strings.Cut(strings.TrimSpace(entry), "-")
		start, _ := strconv.Atoi(strings.TrimSpace(first))
		end := start
		if ranged {
			end, _ = strconv.Atoi(strings.TrimSpace(last))
		}
		if code >= start && code <= end {
			return true
		}
	}
	return false
}

func probeGRPC(ctx context.Context, x execution, result *v1.HealthResult) {
	scheme := "https"
	if x.tlsMode == TLSDisabled {
		scheme = "http"
	}
	host := net.JoinHostPort(x.Address, strconv.Itoa(int(x.Port)))
	service := x.Check.Metadata["serviceName"]
	if service != "" && !grpcName.MatchString(service) {
		fail(result, "invalid_target", "InvalidConfiguration", "The health service name is invalid.", "Unknown")
		return
	}
	// The wire fields of HealthCheckRequest.service and HealthCheckResponse.status
	// are respectively string #1 and enum #1. The wrapper types encode those same
	// fields, leaving Connect in charge of gRPC framing, trailers and deadlines.
	client := connect.NewClient[wrapperspb.StringValue, wrapperspb.Int32Value](
		x.client(scheme == "http"), scheme+"://"+host+"/grpc.health.v1.Health/Check",
		connect.WithGRPC(), connect.WithReadMaxBytes(4096), connect.WithSendMaxBytes(4096))
	response, err := client.CallUnary(x.traceTLS(ctx), connect.NewRequest(wrapperspb.String(service)))
	if err != nil {
		wire := connect.IsWireError(err)
		if wire {
			x.diag.detected()
		}
		switch connect.CodeOf(err) {
		case connect.CodeUnimplemented, connect.CodeNotFound:
			fail(result, "unsupported_type", "UnsupportedHealthProtocol", "The gRPC health service or requested health name is unavailable.", "Unknown")
		case connect.CodeUnauthenticated, connect.CodePermissionDenied:
			reason := "AuthenticationRequired"
			if x.diag.objective != "" && (!wire || connect.CodeOf(err) == connect.CodePermissionDenied) {
				reason = "AuthorizationDenied"
			}
			fail(result, "authorization", reason, "The gRPC health service requires authorization.", "Unknown")
		case connect.CodeDeadlineExceeded:
			networkFailure(result, context.DeadlineExceeded)
		case connect.CodeCanceled:
			networkFailure(result, context.Canceled)
		default:
			networkFailure(result, err)
		}
		return
	}
	x.diag.detected()
	if response.Msg.Value == 1 {
		x.diag.operational("Healthy")
		result.Success = true
		return
	}
	if response.Msg.Value == 2 {
		x.diag.operational("Unhealthy")
	}
	fail(result, "not_serving", "NotServing", "The gRPC health service did not report SERVING.", "Unhealthy")
}

func readProtocol(ctx context.Context, x execution, result *v1.HealthResult, useTLS bool, probe func(net.Conn) error) {
	conn, err := x.dial(ctx)
	if err != nil {
		networkFailure(result, err)
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var stream net.Conn = conn
	if useTLS {
		secure, err := x.secure(ctx, conn)
		if err != nil {
			networkFailure(result, err)
			return
		}
		stream = secure
	}
	if err := probe(stream); err != nil {
		if errors.Is(err, errProtocol) {
			fail(result, "protocol_error", "ProtocolError", "The response did not match the expected protocol.", "Unhealthy")
		} else if errors.Is(err, errAuthentication) {
			x.diag.detected()
			message := "The server responded and requires authentication."
			if x.diag.objective != "" {
				message = "The service is reachable and responds using the expected protocol. Authentication is required to verify operational health."
			}
			fail(result, "authentication_required", "AuthenticationRequired", message, "Unknown")
		} else if ctx.Err() != nil {
			networkFailure(result, ctx.Err())
		} else {
			networkFailure(result, err)
		}
		return
	}
	result.Success = true
}

var errProtocol = errors.New("unexpected protocol response")
var errAuthentication = errors.New("server authentication required")

func probeRedis(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, x.tlsMode != TLSDisabled, func(conn net.Conn) error {
		if _, err := io.WriteString(conn, "*1\r\n$4\r\nPING\r\n"); err != nil {
			return err
		}
		line, err := bufio.NewReaderSize(conn, 512).ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return errProtocol
		}
		if err != nil {
			return err
		}
		if payload, ok := bytes.CutSuffix(line, []byte("\r\n")); ok &&
			bytes.HasPrefix(payload, []byte("-NOAUTH ")) && len(bytes.TrimSpace(payload[len("-NOAUTH "):])) > 0 &&
			bytes.IndexFunc(payload, func(c rune) bool { return c < 32 || c == 127 }) < 0 {
			return errAuthentication
		}
		if string(line) != "+PONG\r\n" {
			return errProtocol
		}
		x.diag.operational("Healthy")
		return nil
	})
}

func probePostgres(ctx context.Context, x execution, result *v1.HealthResult) {
	if x.tlsMode != TLSDisabled {
		readProtocol(ctx, x, result, true, func(net.Conn) error {
			x.diag.detected()
			return nil
		})
		return
	}
	if x.Check.Metadata[TLSModeKey] == TLSDisabled {
		readProtocol(ctx, x, result, false, probePostgresStartup)
		return
	}
	// Preserve the legacy PostgreSQL SSL capability check when no mode exists.
	readProtocol(ctx, x, result, false, func(conn net.Conn) error {
		var request [8]byte
		binary.BigEndian.PutUint32(request[:4], 8)
		binary.BigEndian.PutUint32(request[4:], 80877103)
		if _, err := conn.Write(request[:]); err != nil {
			return err
		}
		var response [1]byte
		if _, err := io.ReadFull(conn, response[:]); err != nil {
			return err
		}
		if response[0] != 'S' && response[0] != 'N' {
			return errProtocol
		}
		x.diag.detected()
		return nil
	})
}

func probePostgresStartup(conn net.Conn) error {
	client := pgproto3.NewFrontend(conn, conn)
	client.SetMaxBodyLen(4096)
	// This fixed identifier is never a credential. Stop at the first startup
	// response and never send a password or execute a query.
	client.Send(&pgproto3.StartupMessage{ProtocolVersion: pgproto3.ProtocolVersionNumber,
		Parameters: map[string]string{"user": "alauda_health_probe", "database": "postgres"}})
	if err := client.Flush(); err != nil {
		return err
	}
	msg, err := client.Receive()
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}
		return errProtocol
	}
	switch msg := msg.(type) {
	case *pgproto3.AuthenticationOk:
		return nil
	case *pgproto3.AuthenticationCleartextPassword, *pgproto3.AuthenticationMD5Password, *pgproto3.AuthenticationSASL, *pgproto3.AuthenticationGSS:
		return errAuthentication
	case *pgproto3.ErrorResponse:
		if len(msg.Code) == 5 && msg.Message != "" && (msg.Severity == "FATAL" || msg.SeverityUnlocalized == "FATAL") {
			return nil
		}
	}
	return errProtocol
}

func probeMySQL(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, false, func(conn net.Conn) error {
		var header [5]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return err
		}
		length := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
		if length < 3 || length > 4096 || header[3] != 0 {
			return errProtocol
		}
		if header[4] == 0xff {
			var packet [4096]byte
			if length < 10 {
				return errProtocol
			}
			if _, err := io.ReadFull(conn, packet[:length-1]); err != nil {
				return err
			}
			if binary.LittleEndian.Uint16(packet[:2]) != 1045 || packet[2] != '#' {
				return errProtocol
			}
			for _, v := range packet[3:8] {
				if (v < '0' || v > '9') && (v < 'A' || v > 'Z') {
					return errProtocol
				}
			}
			return errAuthentication
		}
		if header[4] != 10 || length < 20 {
			return errProtocol
		}
		var greeting [4096]byte
		if _, err := io.ReadFull(conn, greeting[:length-1]); err != nil {
			return err
		}
		if versionEnd := bytes.IndexByte(greeting[:length-1], 0); versionEnd < 1 || versionEnd+15 > length-1 || greeting[versionEnd+13] != 0 {
			return errProtocol
		}
		x.diag.detected()
		return nil
	})
}

func probeDNS(ctx context.Context, x execution, result *v1.HealthResult) {
	name := setting(x.Check.Metadata, "recordName", x.Address)
	typ := setting(x.Check.Metadata, "recordType", "A")
	expected := strings.TrimSuffix(x.Check.Metadata["expectedValue"], ".")
	if address.ValidateHost(name) != nil || net.ParseIP(name) != nil {
		fail(result, "invalid_target", "InvalidConfiguration", "A valid DNS record name is required.", "Unknown")
		return
	}
	var values []string
	var err error
	switch typ {
	case "A", "AAAA":
		family := "ip4"
		if typ == "AAAA" {
			family = "ip6"
		}
		resolver := x.resolver
		if resolver == nil {
			resolver = net.DefaultResolver
		}
		ips, lookupErr := resolver.LookupNetIP(ctx, family, strings.TrimSuffix(name, ".")+".")
		err = lookupErr
		for _, ip := range ips {
			if typ == "A" {
				// Some resolvers return A records as IPv4-mapped IPv6 addresses.
				ip = ip.Unmap()
			}
			values = append(values, ip.String())
		}
	case "CNAME":
		var canonical string
		canonical, err = net.DefaultResolver.LookupCNAME(ctx, strings.TrimSuffix(name, ".")+".")
		if !strings.EqualFold(strings.TrimSuffix(canonical, "."), strings.TrimSuffix(name, ".")) {
			values = append(values, canonical)
		}
	default:
		fail(result, "unsupported_type", "UnsupportedHealthProtocol", "This DNS record type is unsupported.", "Unknown")
		return
	}
	if err != nil {
		dnsFailure(result, err)
		return
	}
	for _, value := range values {
		if expected == "" || strings.EqualFold(strings.TrimSuffix(value, "."), expected) {
			result.Success = true
			return
		}
	}
	fail(result, "dns_error", "DnsResolutionFailed", "The expected DNS record was not found.", "Unhealthy")
}

func probeCertificate(ctx context.Context, x execution, result *v1.HealthResult) {
	conn, err := x.dial(ctx)
	if err != nil {
		networkFailure(result, err)
		return
	}
	defer conn.Close()
	secure, err := x.secure(ctx, conn)
	if err != nil {
		networkFailure(result, err)
		return
	}
	certificates := secure.ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		fail(result, "tls_error", "TlsValidationFailed", "The peer did not present a certificate.", "Unhealthy")
		return
	}
	remaining := time.Until(certificates[0].NotAfter)
	if remaining <= time.Duration(settingInt(x.Check.Metadata, "criticalDays", 7))*24*time.Hour {
		fail(result, "tls_expiry", "CertificateExpiring", "The TLS certificate has reached its critical expiration threshold.", "Unhealthy")
		return
	}
	if remaining <= time.Duration(settingInt(x.Check.Metadata, "warningDays", 30))*24*time.Hour {
		fail(result, "tls_expiry", "CertificateExpiring", "The TLS certificate is approaching expiry.", "Degraded")
		return
	}
	result.Success = true
}

func probeSecureConnectivity(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, true, func(net.Conn) error { return nil })
}
