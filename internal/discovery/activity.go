package discovery

import (
	"math"
	"time"
)

const maxCount = math.MaxInt64

const (
	Recent   = "RECENT"
	Idle     = "IDLE"
	Inactive = "INACTIVE"
	Never    = "NEVER_DISCOVERED"
)

type Key struct {
	ServiceID     string
	EnvironmentID string
}

type Activity struct {
	Count int64
	First time.Time
	Last  time.Time
}

type Insights struct {
	TrackingEnabled bool
	Activity        Activity
	Status          string
}

func Describe(activity Activity, now time.Time, enabled bool, recent, inactive time.Duration) Insights {
	result := Insights{TrackingEnabled: enabled, Activity: activity}
	switch {
	case activity.Last.IsZero():
		if enabled {
			result.Status = Never
		}
	case now.Sub(activity.Last) < recent:
		result.Status = Recent
	case now.Sub(activity.Last) < inactive:
		result.Status = Idle
	default:
		result.Status = Inactive
	}
	return result
}
