//go:build perf_audit && sqlite_trace

package agentstate

import "database/sql"

func (s *Store) PerformanceAuditPool() sql.DBStats { return s.db.Stats() }
