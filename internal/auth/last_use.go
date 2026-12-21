package auth

import (
	"context"
	"database/sql"
	"time"

	"github.com/company/service-registry/internal/telemetry/perf"
)

const lastUseFreshness = time.Minute

const (
	touchToken          = `UPDATE api_tokens SET last_used_at=? WHERE id=? AND last_used_at IS NOT DISTINCT FROM ?`
	touchApplicationKey = `UPDATE application_keys SET last_used_at=? WHERE id=? AND last_used_at IS NOT DISTINCT FROM ?`
	touchSession        = `UPDATE sessions SET last_activity_at=? WHERE id=? AND last_activity_at IS NOT DISTINCT FROM ?`
)

// These timestamps describe informational activity. Authorization, expiry and
// revocation are evaluated separately from whether an activity write is due.
func (r *Repository) touchLastUse(ctx context.Context, statement, id string, observed sql.NullString, now time.Time) {
	if observed.Valid && now.Sub(parseTime(observed.String)) < lastUseFreshness {
		return
	}
	// Compare the stored representation, including NULL and older timestamp
	// formats. Only the first request that observed this value can replace it.
	perf.Activity["credential_touch"].Add(1)
	_, _ = r.db.Exec(ctx, statement, now.Format(time.RFC3339Nano), id, observed)
}
