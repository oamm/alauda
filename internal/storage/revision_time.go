package storage

import "time"

// Versioned rows must advance even when the system clock repeats a timestamp.
func nextRevisionTime(previous string) string {
	now := time.Now().UTC()
	if prior, err := time.Parse(time.RFC3339Nano, previous); err == nil && !now.After(prior) {
		now = prior.UTC().Add(time.Nanosecond)
	}
	return now.Format(time.RFC3339Nano)
}
