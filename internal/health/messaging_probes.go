package health

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

var errTLSUnavailable = errors.New("required protocol TLS unavailable")

func probeKafka(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, x.tlsMode != TLSDisabled, func(conn net.Conn) error {
		const apiVersions = 18
		// ApiVersions v0, correlation ID 1, null client ID, empty request body.
		request := []byte{0, 0, 0, 10, 0, apiVersions, 0, 0, 0, 0, 0, 1, 0xff, 0xff}
		if _, err := conn.Write(request); err != nil {
			return err
		}
		var size [4]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(size[:])
		if n < 16 || n > 16<<10 {
			return errProtocol
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(conn, body); err != nil {
			return err
		}
		if binary.BigEndian.Uint32(body) != 1 || binary.BigEndian.Uint16(body[4:]) != 0 ||
			binary.BigEndian.Uint32(body[6:]) != (n-10)/6 || (n-10)%6 != 0 {
			return errProtocol
		}
		found := false
		for versions := body[10:]; len(versions) != 0; versions = versions[6:] {
			key := binary.BigEndian.Uint16(versions)
			minVersion := binary.BigEndian.Uint16(versions[2:])
			maxVersion := binary.BigEndian.Uint16(versions[4:])
			if key > 32767 || minVersion > maxVersion || maxVersion > 32767 {
				return errProtocol
			}
			found = found || key == apiVersions && minVersion == 0
		}
		if !found {
			return errProtocol
		}
		x.diag.detected()
		return nil
	})
}

func probeAMQP(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, x.tlsMode != TLSDisabled, func(conn net.Conn) error {
		if _, err := io.WriteString(conn, "AMQP\x00\x00\x09\x01"); err != nil {
			return err
		}
		var header [7]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return err
		}
		size := binary.BigEndian.Uint32(header[3:])
		if header[0] != 1 || header[1] != 0 || header[2] != 0 || size < 20 || size > 16<<10 {
			return errProtocol
		}
		body := make([]byte, size+1)
		if _, err := io.ReadFull(conn, body); err != nil {
			return err
		}
		if !bytes.Equal(body[:6], []byte{0, 10, 0, 10, 0, 9}) || body[size] != 0xce {
			return errProtocol
		}
		fields := body[6:size]
		// Server properties, authentication mechanisms and locales. We only
		// validate their lengths. No mechanism is selected and no vhost is opened.
		for i := range 3 {
			if len(fields) < 4 {
				return errProtocol
			}
			length := binary.BigEndian.Uint32(fields)
			if length > uint32(len(fields)-4) || i > 0 && length == 0 {
				return errProtocol
			}
			fields = fields[4+length:]
		}
		if len(fields) != 0 {
			return errProtocol
		}
		x.diag.detected()
		return nil
	})
}

func protocolLine(reader *bufio.Reader, max int) ([]byte, error) {
	line, err := reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) || err == nil && (len(line) > max || !bytes.HasSuffix(line, []byte("\r\n"))) {
		return nil, errProtocol
	}
	if err != nil {
		return nil, err
	}
	return line[:len(line)-2], nil
}

func probeNATS(ctx context.Context, x execution, result *v1.HealthResult) {
	readProtocol(ctx, x, result, false, func(conn net.Conn) error {
		reader := bufio.NewReaderSize(conn, 4096)
		line, err := protocolLine(reader, 4096)
		if err != nil {
			return err
		}
		var info struct {
			ServerID     string `json:"server_id"`
			AuthRequired bool   `json:"auth_required"`
			TLSRequired  bool   `json:"tls_required"`
			TLSAvailable bool   `json:"tls_available"`
		}
		payload, ok := bytes.CutPrefix(line, []byte("INFO "))
		if !ok || json.Unmarshal(payload, &info) != nil || info.ServerID == "" {
			return errProtocol
		}
		x.diag.detected()
		if x.tlsMode != TLSDisabled {
			if (!info.TLSRequired && !info.TLSAvailable) || reader.Buffered() != 0 {
				return errTLSUnavailable
			}
			conn, err = x.secure(ctx, conn)
			if err != nil {
				return err
			}
			reader.Reset(conn)
		} else if info.TLSRequired {
			return errTLSUnavailable
		}
		if info.AuthRequired {
			return errAuthentication
		}
		// Ignore advertised URLs. This check owns exactly one authorized stream.
		if _, err = io.WriteString(conn, "CONNECT {\"verbose\":false,\"pedantic\":false}\r\nPING\r\n"); err != nil {
			return err
		}
		line, err = protocolLine(reader, 4096)
		if err != nil {
			return err
		}
		if !bytes.Equal(line, []byte("PONG")) {
			return errNativeAssertion
		}
		x.diag.operational("Healthy")
		return nil
	})
}

func probeSMTP(ctx context.Context, x execution, result *v1.HealthResult) {
	implicit := x.tlsMode != TLSDisabled && x.Check.Metadata["smtpTransport"] == "implicit"
	readProtocol(ctx, x, result, implicit, func(conn net.Conn) error {
		reader := bufio.NewReaderSize(conn, 512)
		if _, err := smtpReply(reader, "220"); err != nil {
			return err
		}
		x.diag.detected()
		host, _, err := net.SplitHostPort(conn.LocalAddr().String())
		if err != nil {
			return errProtocol
		}
		if strings.Contains(host, ":") {
			host = "IPv6:" + strings.SplitN(host, "%", 2)[0]
		}
		ehlo := "EHLO [" + host + "]\r\n"
		if _, err = io.WriteString(conn, ehlo); err != nil {
			return err
		}
		startTLS, err := smtpReply(reader, "250")
		if err != nil {
			return err
		}
		if x.tlsMode != TLSDisabled && !implicit {
			if !startTLS || reader.Buffered() != 0 {
				return errTLSUnavailable
			}
			if _, err = io.WriteString(conn, "STARTTLS\r\n"); err != nil {
				return err
			}
			if _, err = smtpReply(reader, "220"); err != nil {
				if errors.Is(err, errProtocol) {
					return errTLSUnavailable
				}
				return err
			}
			if reader.Buffered() != 0 {
				return errTLSUnavailable
			}
			conn, err = x.secure(ctx, conn)
			if err != nil {
				return err
			}
			reader.Reset(conn)
			if _, err = io.WriteString(conn, ehlo); err != nil {
				return err
			}
			if _, err = smtpReply(reader, "250"); err != nil {
				return err
			}
		}
		if _, err = io.WriteString(conn, "NOOP\r\n"); err != nil {
			return err
		}
		_, err = smtpReply(reader, "250")
		if errors.Is(err, errProtocol) {
			return errNativeAssertion
		}
		if err == nil {
			x.diag.operational("Healthy")
		}
		return err
	})
}

func smtpReply(reader *bufio.Reader, code string) (startTLS bool, err error) {
	for range 32 {
		line, err := protocolLine(reader, 512)
		if err != nil {
			return false, err
		}
		if !bytes.HasPrefix(line, []byte(code)) || len(line) > 3 && line[3] != ' ' && line[3] != '-' {
			return false, errProtocol
		}
		if len(line) == 3 {
			return startTLS, nil
		}
		startTLS = startTLS || bytes.EqualFold(line[4:], []byte("STARTTLS"))
		if line[3] == ' ' {
			return startTLS, nil
		}
	}
	return false, errProtocol
}
