package perf

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPerformanceLabelsStayBounded(t *testing.T) {
	for _, path := range []string{"/api/v1/discovery/private-service/resolve", "/private-operation/resource-a", "/private-operation/resource-b"} {
		ObserveHTTP(path, time.Millisecond)
	}
	ObserveError("private-error-payload")
	var output bytes.Buffer
	WritePerformance(&output)
	text := output.String()
	for _, private := range []string{"private-service", "resource-a", "resource-b", "private-error-payload"} {
		if strings.Contains(text, private) {
			t.Fatalf("exposed a variable label: %s", private)
		}
	}
	for _, want := range []string{`registry_http_duration_seconds_count{route="discovery"} 1`,
		`registry_http_duration_seconds_count{route="other"} 2`, `registry_errors_total{code="other"} 1`} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing normalized metric %q", want)
		}
	}
}
