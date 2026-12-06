package address

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestRejectedSocketIsClosedBeforeProtocolUse(t *testing.T) {
	c, opposite := net.Pipe()
	defer opposite.Close()
	conn, err := DialPinned(context.Background(), func(context.Context, string, string) (net.Conn, error) { return c, nil }, "10.0.0.7:443")
	if err == nil || conn != nil {
		t.Fatal("unexpected peer accepted")
	}
	opposite.SetReadDeadline(time.Now().Add(time.Second))
	var data [1]byte
	if _, err := opposite.Read(data[:]); err == nil {
		t.Fatal("data received on rejected socket")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("rejected stream left open")
	}
}
