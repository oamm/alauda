package secrets

import (
	"strings"
	"testing"
)

func TestMaskPreviewNeverReturnsValues(t *testing.T) {
	for _, secret := range []string{"", "a", "shortvalue", "12345678901", "longValue123456789", "https://secret.invalid/value", "-----BEGIN PRIVATE KEY-----", "with space and suffix1234", "unicode-秘密abcd"} {
		for _, suffix := range []bool{false, true} {
			got := MaskPreview([]byte(secret), suffix)
			if !strings.HasPrefix(got, "••••••••") || len([]rune(got)) > 12 || secret != "" && strings.Contains(got, secret) {
				t.Fatal("unsafe mask")
			}
			if !suffix && got != "••••••••" {
				t.Fatal("default disclosed suffix")
			}
		}
	}
	if got := MaskPreview([]byte("safe-token-value-9aF2"), true); got != "••••••••9aF2" {
		t.Fatal("safe suffix unavailable")
	}
}
