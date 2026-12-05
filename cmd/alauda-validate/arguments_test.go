package main

import (
	"bytes"
	"io"
	"net"
	"strings"
	"testing"
)

func TestValidationArgumentsFailClosed(t *testing.T) {
	const canary = "test-private-marker"
	cases := [][]string{
		nil, {"unknown"},
		{"ingress", "-origin", "https://" + canary + "@example.invalid"},
		{"ingress", "-origin", "https://example.invalid/administrative"},
		{"ingress", "-origin", "https://example.invalid", "-http-origin", "http://different.invalid"},
		{"ingress", "-origin", "https://example.invalid", "-min-days", "0"},
		{"egress", "-peer", "example.invalid:443", "-expect", "connect"},
		{"egress", "-peer", "127.0.0.1:22", "-expect", "other"},
		{"egress", "-peer", "127.0.0.1:22", "-expect", "connect", "-timeout", "0s"},
		{"restore-sqlite", "-backup", "missing"},
		{"restore-postgres", "-service", "known", "-environment", "known", "-pg-bin", "relative"},
	}
	for _, args := range cases {
		var out bytes.Buffer
		err := run(t.Context(), args, &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), canary) {
			t.Fatalf("invalid command accepted or sensitive argument disclosed: %v", err)
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	peer := listener.Addr().String()
	err = run(t.Context(), []string{"egress", "-peer", peer, "-expect", "connect"}, io.Discard)
	listener.Close()
	if err != nil {
		t.Fatal(err)
	}
	if run(t.Context(), []string{"egress", "-peer", peer, "-expect", "timeout"}, io.Discard) == nil {
		t.Fatal("closed listener mistaken for firewall drop")
	}
}
