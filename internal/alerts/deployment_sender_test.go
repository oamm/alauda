package alerts

import (
	"context"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/address"
	"net/http"
	"testing"
)

func TestDeploymentTransportBindsExactURLAndRejectsRedirects(t *testing.T) {
	const target = "https://hooks.example.test/alert"
	s := NewDeploymentSender(map[string]string{target: "10.20.30.40"})
	client := s.clients[target]
	if client == nil || client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("missing deployment transport or redirect restriction")
	}
	tr := client.Transport.(*http.Transport)
	if tr.Proxy != nil || tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("unsafe channel transport")
	}
	if _, err := tr.DialContext(context.Background(), "tcp", "other.invalid:443"); err == nil {
		t.Fatal("unexpected authority accepted")
	}
	for _, raw := range []string{target + "/other", target + "?other", "http://hooks.example.test/alert"} {
		result := s.Send(context.Background(), &v1.NotificationChannel{Type: "webhook", Configuration: map[string]string{"url": raw}}, Notification{})
		if result.ErrorMessage == "" {
			t.Fatal("unapproved destination", raw)
		}
	}
	for _, addr := range []string{"127.0.0.1", "::1", "169.254.169.254", "::ffff:127.0.0.1", "fe80::1", "224.0.0.1", "168.63.129.16"} {
		if _, _, err := address.WebhookTarget(target, addr); err == nil {
			t.Fatal("sensitive pin accepted", addr)
		}
	}
	host, pinned, err := address.WebhookTarget(target, "10.20.30.40")
	if err != nil || pinned != "10.20.30.40:443" || host != "hooks.example.test:443" {
		t.Fatal("incorrect pin")
	}
}
