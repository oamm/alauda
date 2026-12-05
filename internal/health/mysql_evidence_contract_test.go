package health

import (
	"net"
	"testing"
)

func TestMySQLGreetingEvidenceRequiresValidFraming(t *testing.T) {
	auth := []byte{0xff, 0x15, 0x04, '#', '2', '8', '0', '0', '0', 'X'}
	validGreeting := make([]byte, 24)
	copy(validGreeting, []byte{10, '8', '.', '0', 0})
	for _, tc := range []struct {
		name           string
		packet         []byte
		sequence       byte
		protocol       string
		authentication bool
	}{
		{"server greeting", validGreeting, 0, "Detected", false},
		{"authentication challenge", auth, 0, "Detected", true},
		{"incorrect sequence", auth, 1, "NotDetected", false},
		{"truncated challenge", auth[:5], 0, "NotDetected", false},
		{"wrong SQL state", []byte{0xff, 0x15, 0x04, '#', '2', '8', '?', '0', '0', 'X'}, 0, "NotDetected", false},
		{"unknown error", []byte{0xff, 0x01, 0x00, '#', '2', '8', '0', '0', '0', 'X'}, 0, "NotDetected", false},
		{"invalid greeting", make([]byte, 24), 0, "NotDetected", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := evidenceListener(t, nil, func(conn net.Conn) {
				buffer := append([]byte{byte(len(tc.packet)), 0, 0, tc.sequence}, tc.packet...)
				_, _ = conn.Write(buffer)
			})
			d := executeEvidence(t, NewExecutor(nil), addr, "mysql", ProtocolObjective, nil)
			if d.Evidence.Protocol != tc.protocol || d.Evidence.Operational != "Unknown" || d.Evidence.AuthenticationRequired != tc.authentication {
				t.Fatalf("incorrect protocol evidence: %+v", d.Evidence)
			}
		})
	}
}
