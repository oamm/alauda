package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type StorageMetric struct {
	Dataset   string     `json:"datasetKey"`
	Name      string     `json:"name"`
	Records   *int64     `json:"records"`
	Estimated bool       `json:"estimated"`
	AtLeast   bool       `json:"atLeast"`
	Bytes     *int64     `json:"bytes"`
	Oldest    *time.Time `json:"oldestUtc"`
	Newest    *time.Time `json:"newestUtc"`
}
type StorageSnapshot struct {
	MeasuredAt    time.Time       `json:"measuredAtUtc"`
	Provider      string          `json:"provider"`
	DatabaseBytes *int64          `json:"databaseBytes"`
	Datasets      []StorageMetric `json:"datasets"`
}

func (d *Database) StorageSnapshot(ctx context.Context) StorageSnapshot {
	result := StorageSnapshot{MeasuredAt: time.Now().UTC(), Provider: d.Provider()}
	var bytes int64
	sizeQuery := "SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()"
	if d.Provider() == "postgres" {
		sizeQuery = "SELECT pg_database_size(current_database())"
	}
	if d.QueryRow(ctx, sizeQuery).Scan(&bytes) == nil {
		result.DatabaseBytes = &bytes
	}
	for _, def := range retentionDatasets {
		m := StorageMetric{Dataset: def.Key, Name: def.Name}
		var size, records int64
		condition := "1=1"
		wholeTable := def.Key != "resolved-incidents"
		if !wholeTable {
			condition = "hr.state='INCIDENT_STATE_RESOLVED'"
		}
		if d.Provider() == "postgres" && wholeTable {
			var estimate sql.NullInt64
			if d.QueryRow(ctx, "SELECT NULLIF(reltuples,-1)::bigint, pg_total_relation_size(oid) FROM pg_class WHERE oid=to_regclass(?)", def.table).Scan(&estimate, &size) == nil {
				m.Bytes = &size
				if estimate.Valid {
					m.Records, m.Estimated = &estimate.Int64, true
				}
			}
		} else {
			if d.QueryRow(ctx, "SELECT COUNT(*) FROM (SELECT 1 FROM "+def.table+" hr WHERE "+condition+" LIMIT 10001) sampled").Scan(&records) == nil {
				m.AtLeast = records > 10000
				records = min(10000, records)
				m.Records = &records
			}
			if d.Provider() == "sqlite" && wholeTable && d.QueryRow(ctx, "SELECT SUM(pgsize) FROM dbstat WHERE name=?", def.table).Scan(&size) == nil {
				m.Bytes = &size
			}
		}
		m.Oldest, _ = d.retentionBound(ctx, def, condition)
		m.Newest, _ = d.newestRetention(ctx, def, condition)
		result.Datasets = append(result.Datasets, m)
	}
	return result
}

func (d *Database) newestRetention(ctx context.Context, def RetentionDataset, condition string) (*time.Time, error) {
	var at time.Time
	var err error
	if strings.HasSuffix(def.date, "_us") {
		var value int64
		err = d.QueryRow(ctx, "SELECT "+def.date+" FROM "+def.table+" hr WHERE "+condition+" ORDER BY "+def.date+" DESC LIMIT 1").Scan(&value)
		at = time.UnixMicro(value).UTC()
	} else {
		column := def.date[len("julianday(") : len(def.date)-1]
		var raw sql.NullString
		err = d.QueryRow(ctx, "SELECT "+column+" FROM "+def.table+" hr WHERE "+condition+" ORDER BY "+def.date+" DESC LIMIT 1").Scan(&raw)
		at, _ = time.Parse(time.RFC3339Nano, raw.String)
	}
	if errors.Is(err, sql.ErrNoRows) || at.IsZero() {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &at, nil
}
