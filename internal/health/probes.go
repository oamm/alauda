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
	"net/netip"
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
	path := EffectiveHTTPPath(settings, x.Path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	url, err := address.FormatValue(scheme, x.Address, x.Port, path)
	if err != nil {
		fail(result, "invalid_target", "InvalidConfiguration", "The HTTP path or target is not permitted.", "Unknown")
		return
	}
	method := httpMethod(settings)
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
	switch resp.StatusCode {
	case 401:
		fail(result, "unexpected_status", "AuthenticationRequired", "The service is reachable and responds using the expected protocol. Authentication is required to verify operational health.", "Unknown")
		return
	case 403, 407:
		fail(result, "unexpected_status", "AuthorizationDenied", "The HTTP endpoint denied access to the health operation.", "Unknown")
		return
	}
	if !matchHTTPStatus(httpExpectedStatus(settings), resp.StatusCode) {
		x.diag.stage(stageResult, "Failed", "UnexpectedHttpStatus", time.Time{})
		x.diag.operational("Unhealthy")
		fail(result, "unexpected_status", "UnexpectedHttpStatus", fmt.Sprintf("Received HTTP status %d.", resp.StatusCode), "Unhealthy")
		return
	}
	if err := evaluateHTTPOperationBody(settings, resp.Body); err != nil {
		if errors.Is(err, errHTTPAssertion) {
			x.diag.stage(stageResult, "Failed", "AssertionFailed", time.Time{})
			x.diag.operational("Unhealthy")
			fail(result, "unexpected_body", "AssertionFailed", "The expected result was not confirmed within the response size limit.", "Unhealthy")
		} else {
			httpNetworkFailure(ctx, result, err)
		}
		return
	}
	x.diag.operational("Healthy")
	x.diag.stage(stageResult, "Passed", "", time.Time{})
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
			if !wire || connect.CodeOf(err) == connect.CodePermissionDenied {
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
		if errors.Is(err, errTLSUnavailable) {
			x.diag.stage(stageTLS, "Failed", "TlsNotSupported", time.Now())
			fail(result, "tls_error", "TlsNotSupported", "The service did not negotiate the selected TLS transport.", "Unhealthy")
		} else if errors.Is(err, errNativeAssertion) {
			x.diag.stage(stageResult, "Failed", "AssertionFailed", time.Time{})
			x.diag.operational("Unhealthy")
			fail(result, "unexpected_response", "AssertionFailed", "The service did not return the expected verification response.", "Unhealthy")
		} else if errors.Is(err, errProtocol) {
			fail(result, "protocol_error", "ProtocolError", "The response did not match the expected protocol.", "Unhealthy")
		} else if errors.Is(err, errAuthentication) {
			x.diag.detected()
			fail(result, "authentication_required", "AuthenticationRequired", "The service is reachable and requires authentication for readiness.", "Unknown")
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
var errNativeAssertion = errors.New("native operation response did not satisfy verification")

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
	readProtocol(ctx, x, result, false, func(c net.Conn) error {
		err := probePostgresStartup(c, setting(x.Check.Metadata, "database", "postgres"))
		if err == nil || errors.Is(err, errAuthentication) {
			x.diag.detected()
			if err != nil {
				result.Metadata["reasonCode"] = "AuthenticationRequired"
			}
			return nil
		}
		return err
	})
}

func probePostgresStartup(conn net.Conn, database string) error {
	client := pgproto3.NewFrontend(conn, conn)
	client.SetMaxBodyLen(4096)
	// This fixed identifier is never a credential. Stop at the first startup
	// response and never send a password or execute a query.
	client.Send(&pgproto3.StartupMessage{ProtocolVersion: pgproto3.ProtocolVersionNumber,
		Parameters: map[string]string{"user": "alauda_health_probe", "database": database}})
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
	expected := strings.Split(x.Check.Metadata["expectedValue"], ",")
	for i, candidate := range expected {
		candidate = strings.TrimSuffix(strings.TrimSpace(candidate), ".")
		if ip, err := netip.ParseAddr(candidate); err == nil {
			candidate = ip.Unmap().String()
		}
		expected[i] = candidate
	}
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
		if len(ips) > 256 {
			fail(result, "dns_error", "DnsAnswerLimit", "The DNS answer exceeded the observation limit.", "Unknown")
			return
		}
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
		for _, candidate := range expected {
			if candidate == "" || strings.EqualFold(strings.TrimSuffix(value, "."), candidate) {
				x.diag.stage(stageResult, "Passed", "", time.Time{})
				result.Success = true
				return
			}
		}
	}
	if len(values) > 0 {
		x.diag.stage(stageResult, "Failed", "AssertionFailed", time.Time{})
		fail(result, "unexpected_dns_answer", "AssertionFailed", "No answer matched the expected DNS records.", "Unhealthy")
		return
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
		x.diag.operationalState = "Unhealthy"
		fail(result, "tls_expiry", "CertificateExpiring", "The TLS certificate has reached its critical expiration threshold.", "Unhealthy")
		return
	}
	if remaining <= time.Duration(settingInt(x.Check.Metadata, "warningDays", 30))*24*time.Hour {
		x.diag.operationalState = "Degraded"
		fail(result, "tls_expiry", "CertificateExpiring", "The TLS certificate is approaching expiry.", "Degraded")
		return
	}
	result.Success = true
}

func probeSecureConnectivity(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, true, func(net.Conn) error { return nil })
}
