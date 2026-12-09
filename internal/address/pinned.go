package address

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

var ErrPeerMismatch = errors.New("connected peer differs from authorized endpoint")

// DialPinned accepts only a literal endpoint. Verify the socket peer before returning a stream.
func DialPinned(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error), pinned string) (net.Conn, error) {
	expected, err := netip.ParseAddrPort(pinned)
	if err != nil || expected.Port() == 0 {
		return nil, errors.New("invalid authorized TCP endpoint")
	}
	conn, err := dial(ctx, "tcp", expected.String())
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, errors.New("missing authorized TCP connection")
	}
	peer, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || peer == nil || peer.AddrPort().Addr().Unmap() != expected.Addr().Unmap() || peer.Port != int(expected.Port()) {
		conn.Close()
		return nil, ErrPeerMismatch
	}
	return conn, nil
}
