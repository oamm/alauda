package auth

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
)

var authenticationRejected, authorizationRejected atomic.Uint64

func recordAccessRejection(status int, reason string) {
	if status == http.StatusUnauthorized {
		authenticationRejected.Add(1)
	} else {
		authorizationRejected.Add(1)
	}
	// Callers pass a fixed reason. Do not include input headers, bodies or credential values.
	slog.Warn("Access rejected", slog.Int("status", status), slog.String("reason", reason))
}
func WriteRejectionMetrics(w io.Writer) {
	fmt.Fprintf(w, "# TYPE registry_authentication_rejected_total counter\nregistry_authentication_rejected_total %d\n", authenticationRejected.Load())
	fmt.Fprintf(w, "# TYPE registry_authorization_rejected_total counter\nregistry_authorization_rejected_total %d\n", authorizationRejected.Load())
}
