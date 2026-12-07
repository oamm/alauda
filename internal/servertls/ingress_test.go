package servertls

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExternalIngressTrust(t *testing.T) {
	policy, err := NewIngress(External, "https://alauda.example.test:443/", []string{"192.0.2.4", "2001:db8:5::/64"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, peer, proto, host, client, origin string
		status                                  int
	}{
		{"trusted proxy", "192.0.2.4:1234", "https", "ALAUDA.example.test:443", "203.0.113.20", "https://alauda.example.test", 204},
		{"trusted IPv6 proxy", "[2001:db8:5::1]:1234", "https", "alauda.example.test", "203.0.113.20", "", 204},
		{"spoofed proxy headers", "192.0.2.5:1234", "https", "alauda.example.test", "203.0.113.20", "", 403},
		{"cleartext at proxy", "192.0.2.4:1234", "http", "alauda.example.test", "", "", 403},
		{"unapproved host", "192.0.2.4:1234", "https", "other.example.test", "", "", 403},
		{"ambiguous scheme", "192.0.2.4:1234", "https,http", "alauda.example.test", "", "", 403},
		{"host with authority trick", "192.0.2.4:1234", "https", "other.example@alauda.example.test", "", "", 403},
		{"client address chain", "192.0.2.4:1234", "https", "alauda.example.test", "203.0.113.20, 192.0.2.10", "", 400},
		{"cross-origin POST", "192.0.2.4:1234", "https", "alauda.example.test", "", "http://alauda.example.test", 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "http://core.internal/api/v1/auth/login", nil)
			r.RemoteAddr = test.peer
			r.Header.Set("X-Forwarded-Proto", test.proto)
			r.Header.Set("X-Forwarded-Host", test.host)
			if test.client != "" {
				r.Header.Set("X-Forwarded-For", test.client)
			}
			if test.origin != "" {
				r.Header.Set("Origin", test.origin)
			}
			rec := httptest.NewRecorder()
			policy.Wrap(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if !ExternalIngressVerified(req.Context()) || req.TLS != nil || req.Host != "alauda.example.test" ||
					req.RemoteAddr != "203.0.113.20:0" {
					t.Error("proxy trust must set public metadata while preserving the native transport")
				}
				w.WriteHeader(204)
			})).ServeHTTP(rec, r)
			if rec.Code != test.status {
				t.Fatalf("got HTTP %d, want %d", rec.Code, test.status)
			}
		})
	}
}
