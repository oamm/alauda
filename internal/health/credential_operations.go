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
	"net/url"
	"strings"

	"github.com/company/service-registry/internal/secrets"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

var errPostgresTLSUnsupported = errors.New("PostgreSQL server declined TLS")

func postgresTLSRequest(c net.Conn) error {
	var b [8]byte
	binary.BigEndian.PutUint32(b[:4], 8)
	binary.BigEndian.PutUint32(b[4:], 80877103)
	if _, err := c.Write(b[:]); err != nil {
		return err
	}
	if _, err := io.ReadFull(c, b[:1]); err != nil {
		return err
	}
	if b[0] == 'N' {
		return errPostgresTLSUnsupported
	}
	if b[0] != 'S' {
		return errProtocol
	}
	return nil
}
func redisCommand(c io.Writer, parts ...[]byte) error {
	var data bytes.Buffer
	fmt.Fprintf(&data, "*%d\r\n", len(parts))
	for _, p := range parts {
		fmt.Fprintf(&data, "$%d\r\n", len(p))
		data.Write(p)
		data.WriteString("\r\n")
	}
	defer clear(data.Bytes())
	_, err := c.Write(data.Bytes())
	return err
}

func validRedisLine(line []byte) bool {
	body, ok := bytes.CutSuffix(line, []byte("\r\n"))
	return ok && len(body) > 1 && bytes.IndexFunc(body, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

type limitedConn struct {
	net.Conn
	reader io.Reader
}

func (c limitedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
func runCredentialOperation(ctx context.Context, x execution, c net.Conn, d secrets.Destination, user, key []byte, authenticated func()) error {
	switch d.Protocol {
	case "redis":
		reader := bufio.NewReaderSize(c, 2048)
		parts := [][]byte{[]byte("AUTH")}
		if len(user) != 0 {
			parts = append(parts, user)
		}
		parts = append(parts, key)
		if err := redisCommand(c, parts...); err != nil {
			return err
		}
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return err
		}
		if !validRedisLine(line) {
			return secrets.Code("InvalidProtocolResponse")
		}
		if string(line) != "+OK\r\n" {
			if bytes.HasPrefix(line, []byte("-WRONGPASS ")) || bytes.Equal(line, []byte("-ERR invalid password\r\n")) {
				x.diag.detected()
				return secrets.Code("CredentialRejected")
			}
			return secrets.Code("InvalidProtocolResponse")
		}
		authenticated()
		if err = redisCommand(c, []byte("PING")); err != nil {
			return err
		}
		line, err = reader.ReadSlice('\n')
		if err != nil {
			return err
		}
		if !validRedisLine(line) {
			return secrets.Code("InvalidProtocolResponse")
		}
		if string(line) != "+PONG\r\n" {
			if bytes.HasPrefix(line, []byte("-NOPERM ")) {
				return secrets.Code("SecretAccessDenied")
			}
			if bytes.HasPrefix(line, []byte("-LOADING ")) || bytes.HasPrefix(line, []byte("-MASTERDOWN ")) {
				x.diag.operational("Unhealthy")
				return secrets.Code("OperationalCheckFailed")
			}
			return secrets.Code("InvalidProtocolResponse")
		}
		return nil
	case "postgres":
		// The driver receives the already authorized stream. No alternate address,
		// connection pool, transport fallback or ambient startup parameters are used.
		cfg, err := pgconn.ParseConfig("host=127.0.0.1 port=5432 user=monitor database=postgres sslmode=disable sslrootcert='' sslcert='' sslkey='' sslnegotiation='' target_session_attrs=any password=unused")
		if err != nil {
			return secrets.Code("SecretProviderConfigurationInvalid")
		}
		cfg.Host = x.ip.String()
		cfg.Port = uint16(x.Port)
		cfg.Database = d.Database
		cfg.User = string(user)
		cfg.Password = string(key)
		cfg.TLSConfig = nil
		cfg.Fallbacks = nil
		cfg.RuntimeParams = map[string]string{}
		cfg.ValidateConnect = nil
		cfg.LookupFunc = func(context.Context, string) ([]string, error) { return []string{x.ip.String()}, nil }
		used := false
		cfg.DialFunc = func(context.Context, string, string) (net.Conn, error) {
			if used {
				return nil, secrets.Code("SecretBindingDenied")
			}
			used = true
			return limitedConn{c, io.LimitReader(c, 128<<10)}, nil
		}
		cfg.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
			f := pgproto3.NewFrontend(r, w)
			f.SetMaxBodyLen(64 << 10)
			return f
		}
		pg, err := pgconn.ConnectConfig(ctx, cfg)
		if err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "28P01" {
				x.diag.detected()
				return secrets.Code("CredentialRejected")
			}
			if pe != nil && strings.HasPrefix(pe.Code, "28") {
				return secrets.Code("SecretAccessDenied")
			}
			return secrets.Code("OperationalCheckUnavailable")
		}
		defer pg.Close(ctx)
		authenticated()
		rows, err := pg.Exec(ctx, "SELECT 1").ReadAll()
		if err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) {
				if pe.Code == "42501" {
					return secrets.Code("SecretAccessDenied")
				}
				x.diag.operational("Unhealthy")
				return secrets.Code("OperationalCheckFailed")
			}
			return secrets.Code("OperationalCheckUnavailable")
		}
		if len(rows) != 1 || len(rows[0].Rows) != 1 || len(rows[0].Rows[0]) != 1 || string(rows[0].Rows[0][0]) != "1" {
			return secrets.Code("InvalidProtocolResponse")
		}
		return nil
	case "http", "https":
		u := url.URL{Scheme: d.Protocol, Host: net.JoinHostPort(d.Host, fmt.Sprint(d.Port)), Path: d.Path}
		req, err := http.NewRequestWithContext(ctx, httpMethod(x.Check.Metadata), u.String(), nil)
		if err != nil {
			return secrets.Code("SecretBindingDenied")
		}
		if strings.IndexFunc(string(key), func(r rune) bool { return r < 32 || r == 127 }) >= 0 || bytes.ContainsAny(user, "\r\n\x00") {
			return secrets.Code("SecretResolutionFailed")
		}
		switch d.Operation {
		case "HttpsBasic":
			if bytes.ContainsRune(user, ':') {
				return secrets.Code("SecretResolutionFailed")
			}
			req.SetBasicAuth(string(user), string(key))
		case "HttpsBearer":
			req.Header.Set("Authorization", "Bearer "+string(key))
		case "HttpsApiKey":
			req.Header.Set("X-API-Key", string(key))
		default:
			return secrets.Code("SecretBindingDenied")
		}
		// A single HTTP/1 request on the existing stream. No redirect or implicit dial.
		req.Close = true
		if err = req.Write(c); err != nil {
			return secrets.Code("OperationalCheckUnavailable")
		}
		wire := &io.LimitedReader{R: c, N: 32 << 10}
		res, err := http.ReadResponse(bufio.NewReader(wire), req)
		if err != nil {
			return secrets.Code("InvalidProtocolResponse")
		}
		defer res.Body.Close()
		wire.N = maxHTTPAssertionBody + 1
		x.diag.detected()
		switch {
		case res.StatusCode == 401:
			return secrets.Code("CredentialRejected")
		case res.StatusCode == 403:
			return secrets.Code("SecretAccessDenied")
		case res.StatusCode >= 300 && res.StatusCode < 400:
			return secrets.Code("SecretBindingDenied")
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 && matchHTTPStatus(httpExpectedStatus(x.Check.Metadata), res.StatusCode) {
			authenticated()
			return evaluateHTTPOperationBody(x.Check.Metadata, res.Body)
		}
		x.diag.operational("Unhealthy")
		return secrets.Code("OperationalCheckFailed")
	}
	return secrets.Code("SecretBindingDenied")
}
