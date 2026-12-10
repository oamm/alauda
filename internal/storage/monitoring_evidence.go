package storage

import (
	"fmt"
	"time"
)

// Stored execution times are UTC RFC3339Nano. Fixed-width keys preserve exact
// boundary comparisons, including fractions rounded by SQLite's julianday.
func evidenceTimeSQL(column string) string {
	return fmt.Sprintf(`(substr(%[1]s,1,19)||'.'||substr(CASE WHEN substr(%[1]s,20,1)='.' THEN replace(substr(%[1]s,21),'Z','') ELSE '' END||'000000000',1,9))`, column)
}

func evidenceTimeKey(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000") }

const outcomeMetadataSQL = `json_extract(hr.metadata,'$.checkOutcome')`
const outcomeReasonSQL = `json_extract(hr.metadata,'$.reasonCode')`

const monitoringOutcomeSQL = `CASE
 WHEN hr.error_type='policy_denied' THEN 'Blocked'
 WHEN ` + outcomeMetadataSQL + ` IN ('Passed','Failed','Unknown','Blocked','NotExecuted') THEN ` + outcomeMetadataSQL + `
 ELSE 'Unknown' END`

const completedEvidenceSQL = `COALESCE(` + outcomeMetadataSQL + `,'') NOT IN ('Pending','Running','Cancelled','Canceled')
 AND COALESCE(hr.error_type,'') NOT IN ('pending','running','cancelled','canceled','execution_cancelled','execution_canceled')
 AND COALESCE(` + outcomeReasonSQL + `,'') <> 'ExecutionCancelled'`

const availabilityEvidenceSQL = `CASE
 WHEN hr.error_type='policy_denied' OR ` + outcomeMetadataSQL + ` IN ('Blocked','Unknown','NotExecuted') THEN 'Unknown'
 WHEN ` + outcomeReasonSQL + ` IN ('PolicyDenied','AgentUnavailable','ExecutionCapacity','InvalidConfiguration',
 'CredentialRejected','AuthenticationFailed','AuthenticationRequired','AuthorizationDenied',
 'SecretResolutionFailed','SecretProviderUnavailable','SecretProviderTimeout','ProviderCredentialsUnavailable') THEN 'Unknown'
 WHEN json_extract(hr.metadata,'$.operationalHealth')='Healthy' THEN 'Operational'
 WHEN json_extract(hr.metadata,'$.operationalHealth')='Degraded' THEN 'Degraded'
 WHEN json_extract(hr.metadata,'$.operationalHealth')='Unhealthy' THEN 'Unavailable'
 ELSE 'Unknown' END`

const cadenceEvidenceSQL = `CAST(COALESCE(json_extract(hr.metadata,'$.monitorIntervalSeconds'),'0') AS INTEGER)`
const maxEvidenceCadence = 24 * time.Hour

const evidencePublishedAtSQL = `CASE WHEN hc.status_visibility='public' AND hc.status_published_revision=hc.updated_at THEN hc.status_published_at END`

func statusMeasurementSQL(bound string) string {
	return evidenceMeasurementSQL("hr", bound)
}

func evidenceMeasurementSQL(row, bound string) string {
	revision := "json_extract(" + row + ".metadata,'$.registryMeasurementStart')"
	return "(" + bound + " IS NULL OR " + evidenceTimeSQL(row+".timestamp") + " >= " + evidenceTimeSQL(bound) + ") AND (" +
		revision + " IS NULL OR " + revision + "=COALESCE(" + bound + ",''))"
}

func statusPublicationSQL(bound string) string {
	return "(" + bound + " IS NULL OR " + evidenceTimeSQL("hr.timestamp") + " > " + evidenceTimeSQL(bound) + ")"
}

type OutcomeCounts struct {
	Passed      int `json:"passed"`
	Failed      int `json:"failed"`
	Unknown     int `json:"unknown"`
	Blocked     int `json:"blocked"`
	NotExecuted int `json:"notExecuted"`
}

func (c OutcomeCounts) Total() int {
	return c.Passed + c.Failed + c.Unknown + c.Blocked + c.NotExecuted
}
