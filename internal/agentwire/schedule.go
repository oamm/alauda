package agentwire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/company/service-registry/internal/health"
)

const (
	MaxScheduledChecks = 32
	MaxOfflineGrant    = 5 * time.Minute
	ResultRetention    = 48 * time.Hour
	ScheduleSchema     = 1
	DefaultRequestPoll = 15
)

type RuntimeSettings struct {
	RequestPollSeconds int `json:"requestPollSeconds"`
}

func (s RuntimeSettings) Valid() bool {
	return s.RequestPollSeconds >= 15 && s.RequestPollSeconds <= 300
}

// ScheduledCheck contains only an installed credentialless operation and its schedule.
// The check revision identifies the monitor configuration independently of its local definition.
type ScheduledCheck struct {
	CentralPolicy    bool                   `json:"centralPolicy,omitempty"`
	Managed          bool                   `json:"managed,omitempty"`
	ID               string                 `json:"id"`
	Instance         string                 `json:"instanceId,omitempty"`
	Endpoint         string                 `json:"endpointId,omitempty"`
	MeasurementStart string                 `json:"measurementStartedAt"`
	FirstDue         int64                  `json:"firstDueAtMs,omitempty"`
	Revision         string                 `json:"revision"`
	Definition       health.LocalDefinition `json:"definition"`
	Policy           string                 `json:"authorizationRevision"`
	Interval         int                    `json:"intervalSeconds"`
	Timeout          int                    `json:"timeoutSeconds"`
}

type ScheduleRequest struct {
	Schema       int    `json:"schemaVersion,omitempty"`
	Applied      string `json:"appliedRevision,omitempty"`
	Pending      int    `json:"pendingResults"`
	Oldest       int64  `json:"oldestPending,omitempty"`
	LastDelivery int64  `json:"lastDelivery,omitempty"`
	StorageBytes int64  `json:"storageBytes,omitempty"`
	DataGaps     int64  `json:"dataGaps"`
	StorageError bool   `json:"storageError,omitempty"`
}

type ScheduleStatus struct {
	ScheduleRequest
	Desired                string `json:"desiredRevision"`
	At                     int64  `json:"reportedAtMs"`
	Until                  int64  `json:"authorizedUntilMs"`
	Checks                 int    `json:"synchronizedChecks"`
	State                  string `json:"state"`
	AcknowledgedAt         int64  `json:"acknowledgedAtMs,omitempty"`
	Error                  string `json:"error,omitempty"`
	DesiredNetworkRevision string `json:"desiredNetworkRevision,omitempty"`
	AppliedNetworkRevision string `json:"appliedNetworkRevision,omitempty"`
}

type ScheduleAcknowledgement struct {
	Grant    string `json:"grantId"`
	Revision string `json:"revision"`
	Error    string `json:"error,omitempty"`
}

type Schedule struct {
	Network     *health.AgentNetworkSnapshot `json:"networkPolicy,omitempty"`
	Schema      int                          `json:"schemaVersion,omitempty"`
	Runtime     *RuntimeSettings             `json:"runtime,omitempty"`
	Agent       string                       `json:"agentId"`
	Grant       string                       `json:"grantId"`
	Revision    string                       `json:"revision"`
	LocalPolicy string                       `json:"localPolicyRevision"`
	Issued      int64                        `json:"issuedAtMs"`
	Until       int64                        `json:"authorizedUntilMs"`
	Unchanged   bool                         `json:"unchanged,omitempty"`
	Checks      []ScheduledCheck             `json:"checks"`
}

func (s Schedule) Digest() string {
	raw, _ := json.Marshal(struct {
		LocalPolicy string
		Checks      []ScheduledCheck
		Schema      int                          `json:",omitempty"`
		Runtime     *RuntimeSettings             `json:",omitempty"`
		Network     *health.AgentNetworkSnapshot `json:",omitempty"`
	}{s.LocalPolicy, s.Checks, s.Schema, s.Runtime, s.Network})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s Schedule) Valid(agent string, now time.Time) bool {
	if s.Schema != 0 && (s.Schema != ScheduleSchema || s.Runtime == nil || !s.Runtime.Valid()) || s.Schema == 0 && s.Runtime != nil {
		return false
	}
	if s.Agent != agent || !ID(s.Agent) || !ID(s.Grant) || !Digest.MatchString(s.LocalPolicy) ||
		s.Unchanged || s.Checks == nil || len(s.Checks) > MaxScheduledChecks ||
		s.Issued <= 0 || s.Issued > now.Add(2*time.Second).UnixMilli() || s.Until <= now.UnixMilli() ||
		s.Until <= s.Issued || s.Until-s.Issued > MaxOfflineGrant.Milliseconds() || s.Digest() != s.Revision {
		return false
	}
	if s.Network != nil && (s.Schema != ScheduleSchema || !s.Network.Valid(agent)) {
		return false
	}
	previous := ""
	for _, check := range s.Checks {
		if !ID(check.ID) || check.ID <= previous || check.Revision == "" || len(check.Revision) > 64 ||
			check.Policy == "" || len(check.Policy) > 64 || check.Timeout < 1 || check.Timeout > 30 ||
			check.Interval < 1 || check.Interval > 86400 || check.FirstDue < 0 ||
			!health.ValidAgentDefinitions([]health.LocalDefinition{check.Definition}) {
			return false
		}
		if check.CentralPolicy && (!check.Managed || s.Network == nil || s.Network.Revision != check.Policy) {
			return false
		}
		previous = check.ID
	}
	return true
}

type ScheduledResult struct {
	Grant    string `json:"grantId"`
	Check    string `json:"checkId"`
	Revision string `json:"revision"`
	Started  int64  `json:"startedAtMs"`
	Finished int64  `json:"finishedAtMs"`
	Report   Report `json:"evidence"`
}

func (r ScheduledResult) Valid(s Schedule, check ScheduledCheck) bool {
	return ID(r.Report.ID) && r.Grant == s.Grant && r.Check == check.ID && r.Revision == check.Revision &&
		r.Started >= s.Issued && r.Started < s.Until && r.Finished >= r.Started && r.Finished <= s.Until+1000 &&
		r.Finished-r.Started <= int64(check.Timeout+1)*1000 &&
		r.Report.ValidFor(check.Definition)
}

func (r Report) ValidFor(def health.LocalDefinition) bool {
	hostname := health.AgentHostname(def.Host)
	return r.Valid(def.Objective) &&
		(def.Protocol != "https" || r.Outcome != "Passed" || r.TLS == "Passed") &&
		(hostname || def.Protocol == "dns" || r.DNS == "" && r.Addresses == "") &&
		(!hostname || def.Protocol == "dns" || r.Outcome != "Passed" || r.DNS == "Passed" && r.Addresses == "Passed")
}

type ResultAcknowledgement struct {
	ID          string `json:"executionId"`
	Disposition string `json:"disposition"`
}
