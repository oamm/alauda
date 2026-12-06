package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const UncategorizedID = "category-uncategorized"
const categoryMigration = "030_service_categories.sql"

type CategoryAppearance struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	IconKey  string `json:"iconKey"`
	ColorKey string `json:"colorKey"`
}

var builtinCategories = []CategoryAppearance{
	{"api", "APIs", "globe", "blue"},
	{"database", "Databases", "database", "violet"},
	{"cache", "Cache", "zap", "amber"},
	{"rpc", "RPC Services", "network", "cyan"},
	{"messaging", "Messaging", "messages-square", "pink"},
	{"monitoring", "Monitoring", "activity", "teal"},
	{"storage", "Storage", "hard-drive", "slate"},
	{"security", "Identity & Security", "shield-check", "indigo"},
	{"infrastructure", "Infrastructure", "server", "slate"},
	{"worker", "Background Workers", "workflow", "purple"},
	{"external", "External Services", "cloud", "sky"},
	{"uncategorized", "Uncategorized", "box", "gray"},
}

var CategoryIcons = []string{"globe", "database", "zap", "network", "messages-square", "activity", "hard-drive", "shield-check", "server", "workflow", "cloud", "box", "layers", "terminal", "folder", "cpu"}
var CategoryColors = []string{"blue", "violet", "amber", "cyan", "pink", "teal", "slate", "indigo", "purple", "sky", "gray"}

var exactCategoryNames = map[string]string{
	"postgres": "database", "postgresql": "database", "mysql": "database", "mariadb": "database",
	"sqlserver": "database", "sql server": "database", "sql-server": "database", "mssql": "database", "mongodb": "database", "oracle database": "database", "oracle-database": "database",
	"redis": "cache", "memcached": "cache", "rabbitmq": "messaging", "kafka": "messaging", "nats": "messaging",
	"prometheus": "monitoring", "grafana": "monitoring", "jaeger": "monitoring", "loki": "monitoring", "zipkin": "monitoring",
	"minio": "storage", "s3": "storage", "keycloak": "security", "identityserver": "security",
	"nginx": "infrastructure", "traefik": "infrastructure", "haproxy": "infrastructure",
}

// ClassifyService uses stable catalogue keys and exact names before naming conventions.
func ClassifyService(name, explicitKey string) string {
	explicitKey = strings.ToLower(strings.TrimSpace(explicitKey))
	for _, category := range builtinCategories {
		if explicitKey == category.Key {
			return explicitKey
		}
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if exact := exactCategoryNames[name]; exact != "" {
		return exact
	}
	if strings.HasPrefix(name, "externalservices.") && len(name) > len("externalservices.") {
		return "external"
	}
	dot := strings.LastIndex(name, ".")
	if dot <= 0 {
		return "uncategorized"
	}
	switch name[dot+1:] {
	case "grpc":
		return "rpc"
	case "api":
		return "api"
	case "worker", "job", "scheduler":
		return "worker"
	}
	return "uncategorized"
}

type ClassificationChange struct {
	ServiceID   string `json:"serviceId"`
	Service     string `json:"service"`
	CategoryKey string `json:"categoryKey"`
}

type ClassificationReport struct {
	Processed     int                    `json:"processed"`
	Classified    int                    `json:"classified"`
	Uncategorized int                    `json:"uncategorized"`
	Categories    map[string]int         `json:"categories"`
	Changes       []ClassificationChange `json:"changes,omitempty"`
}

func classifyUncategorized(ctx context.Context, tx *Tx, includeDeleted, apply, includeChanges bool) (ClassificationReport, error) {
	report := ClassificationReport{Categories: map[string]int{}}
	// Extract just the explicit classification key. Other metadata is never loaded.
	value := "CASE WHEN json_valid(metadata) THEN json_extract(metadata,'$.categoryKey') END"
	if tx.provider == "postgres" {
		value = "(CAST(metadata AS jsonb)->>'categoryKey')"
	}
	sqlQuery := "SELECT id,name,COALESCE(CAST(" + value + " AS TEXT),'') FROM services WHERE (category_id IS NULL OR category_id=?)"
	if !includeDeleted {
		sqlQuery += " AND deleted_at IS NULL"
	}
	rows, err := tx.QueryContext(ctx, sqlQuery+" ORDER BY id", UncategorizedID)
	if err != nil {
		return report, err
	}
	var candidates []ClassificationChange
	for rows.Next() {
		var row ClassificationChange
		var explicit string
		if err := rows.Scan(&row.ServiceID, &row.Service, &explicit); err != nil {
			rows.Close()
			return report, err
		}
		report.Processed++
		row.CategoryKey = ClassifyService(row.Service, explicit)
		report.Categories[row.CategoryKey]++
		if row.CategoryKey == "uncategorized" {
			report.Uncategorized++
			continue
		}
		candidates = append(candidates, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return report, err
	}
	report.Classified = len(candidates)
	if includeChanges {
		report.Changes = candidates
	}
	if !apply {
		return report, nil
	}
	for _, row := range candidates {
		if _, err := tx.ExecContext(ctx, "UPDATE services SET category_id=? WHERE id=? AND (category_id IS NULL OR category_id=?)", "category-"+row.CategoryKey, row.ServiceID, UncategorizedID); err != nil {
			return report, err
		}
	}
	return report, nil
}

func finishCategoryMigration(ctx context.Context, tx *Tx) (ClassificationReport, error) {
	var report ClassificationReport
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, category := range builtinCategories {
		if _, err := tx.ExecContext(ctx, `INSERT INTO service_categories(id,key,name,name_fold,icon_key,color_key,is_system,created_at,updated_at)
			VALUES(?,?,?,?,?,?,TRUE,?,?) ON CONFLICT(id) DO NOTHING`,
			"category-"+category.Key, category.Key, category.Name, strings.ToLower(category.Name), category.IconKey, category.ColorKey, now, now); err != nil {
			return report, err
		}
	}
	report, err := classifyUncategorized(ctx, tx, true, true, false)
	if err != nil {
		return report, err
	}
	if tx.provider == "postgres" {
		if _, err := tx.ExecContext(ctx, `UPDATE services SET category_id='category-uncategorized' WHERE category_id IS NULL;
			ALTER TABLE services ALTER COLUMN category_id SET DEFAULT 'category-uncategorized';
			ALTER TABLE services ALTER COLUMN category_id SET NOT NULL;`); err != nil {
			return report, err
		}
	}
	var invalid int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM services s LEFT JOIN service_categories c ON c.id=s.category_id WHERE c.id IS NULL`).Scan(&invalid); err != nil {
		return report, err
	}
	if invalid != 0 {
		return report, fmt.Errorf("%d services reference invalid categories", invalid)
	}
	return report, nil
}

func (r *ServiceRepository) ClassifyUncategorized(ctx context.Context, apply bool) (ClassificationReport, error) {
	var report ClassificationReport
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	var installed bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM migrations WHERE name=?)", categoryMigration).Scan(&installed); err != nil {
		return report, fmt.Errorf("check category migration (run registry migrate up first): %w", err)
	}
	if !installed {
		return report, fmt.Errorf("run registry migrate up before classifying")
	}
	if apply {
		if err := lockServiceCategories(ctx, tx); err != nil {
			return report, err
		}
	}
	report, err = classifyUncategorized(ctx, tx, false, apply, true)
	if err != nil || !apply {
		return report, err
	}
	if len(report.Changes) > 0 {
		data, err := json.Marshal(report.Changes)
		if err != nil {
			return report, err
		}
		if err := writeCategoryAudit(ctx, tx, CategoryActor{Name: "registry-cli"}, "ServicesBulkCategorized", "classification", string(data)); err != nil {
			return report, err
		}
	}
	return report, tx.Commit()
}

func logCategoryMigration(report ClassificationReport) {
	slog.Info("Classified existing services", "processed", report.Processed, "classified", report.Classified,
		"uncategorized", report.Uncategorized, "by_category", report.Categories, "inconsistencies", 0)
}
