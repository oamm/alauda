package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/discovery"
)

var ServiceCatalogSorts = []string{
	"name-asc", "name-desc", "health", "instances-asc", "instances-desc",
	"discovered-desc", "discovered-asc", "discovery-count-desc", "discovery-count-asc",
}

type ServiceCatalogQuery struct {
	EnvironmentID      string
	PageSize           int
	Offset             int
	IDs                []string
	CategoryIDs        []string
	GroupByCategory    bool
	CategoryDescending bool
	Sort               string
	Activity           string
	Search             string
	Tag                string
	Health             string
	HealthStates       map[string]string
	TrackingEnabled    bool
	RecentCutoff       time.Time
	InactiveCutoff     time.Time
}

type ServiceCatalogRow struct {
	Service  *registryv1.Service
	Activity discovery.Activity
}

func (r *ServiceRepository) QueryCatalog(ctx context.Context, q ServiceCatalogQuery) ([]ServiceCatalogRow, string, int, error) {
	from, args, order, err := r.catalogSource(ctx, q)
	if err != nil {
		return nil, "", 0, err
	}
	rows, err := r.db.Query(ctx, "SELECT "+serviceFields+","+categoryIdentityFields+
		",COALESCE(history.discovery_count,0),history.last_discovered_at_us,COUNT(*) OVER()"+from+" ORDER BY "+order+" LIMIT ? OFFSET ?",
		append(slices.Clone(args), q.PageSize, q.Offset)...)
	if err != nil {
		return nil, "", 0, err
	}
	defer rows.Close()
	items := make([]ServiceCatalogRow, 0, q.PageSize)
	var total int
	for rows.Next() {
		var count int64
		var timestamp sql.NullInt64
		item, err := scanService(rows, &count, &timestamp, &total)
		if err != nil {
			return nil, "", 0, err
		}
		items = append(items, ServiceCatalogRow{Service: item, Activity: makeActivity(count, timestamp)})
	}
	if err := rows.Err(); err != nil {
		return nil, "", 0, err
	}
	if len(items) == 0 && q.Offset > 0 {
		rows.Close()
		if err := r.db.QueryRow(ctx, "SELECT COUNT(*)"+from, args...).Scan(&total); err != nil {
			return nil, "", 0, err
		}
	}
	next := ""
	if len(items) > 0 && q.Offset+len(items) < total {
		next = strconv.Itoa(q.Offset + len(items))
	}
	return items, next, total, nil
}

type CategoryGroup struct {
	CategoryIdentity
	Count int `json:"count"`
}

func (r *ServiceRepository) CatalogCategoryGroups(ctx context.Context, q ServiceCatalogQuery) ([]CategoryGroup, error) {
	from, args, _, err := r.catalogSource(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.Query(ctx, "SELECT "+categoryIdentityFields+",COUNT(*)"+from+
		" GROUP BY c.id,c.key,c.name,c.icon_key,c.color_key,c.name_fold ORDER BY "+categoryCatalogOrder(q.CategoryDescending), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []CategoryGroup{}
	for rows.Next() {
		var group CategoryGroup
		if err := rows.Scan(&group.ID, &group.Key, &group.Name, &group.IconKey, &group.ColorKey, &group.Count); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func categoryCatalogOrder(descending bool) string {
	direction := " ASC"
	if descending {
		direction = " DESC"
	}
	return "CASE WHEN c.id='category-uncategorized' THEN 1 ELSE 0 END,c.name_fold" + direction + ",c.id"
}

func (r *ServiceRepository) catalogSource(ctx context.Context, q ServiceCatalogQuery) (string, []any, string, error) {
	history, args := activityFrom(ctx, q.EnvironmentID)
	from := ` FROM services s JOIN service_categories c ON c.id=s.category_id
		LEFT JOIN (SELECT activity.service_id, ` + sumDiscoveryCount() + ` AS discovery_count,
			MAX(activity.last_discovered_at_us) AS last_discovered_at_us ` + history + `
			GROUP BY activity.service_id) history ON history.service_id=s.id`

	var state string
	if q.Health != "" || q.Sort == "health" {
		if q.HealthStates == nil {
			q.HealthStates = map[string]string{}
		}
		states, err := json.Marshal(q.HealthStates)
		if err != nil {
			return "", nil, "", err
		}
		from += " LEFT JOIN " + r.db.jsonObjectRows("?") + " health ON health.key=s.id"
		args = append(args, string(states))
		state = "LOWER(COALESCE(health.value,'Unknown'))"
	}

	countExpr := "COALESCE(history.discovery_count,0)"
	if q.Sort == "instances-asc" || q.Sort == "instances-desc" {
		topology, topologyArgs := catalogDeployments(ctx, q.EnvironmentID)
		from += ` LEFT JOIN (SELECT d.service_id, COUNT(DISTINCT m.instance_id) AS instance_count
			FROM service_deployments d JOIN instance_environment_scope m ON m.deployment_id=d.id
			WHERE ` + topology + ` GROUP BY d.service_id) topology ON topology.service_id=s.id`
		args = append(args, topologyArgs...)
	}

	from += " WHERE s.deleted_at IS NULL"
	if q.EnvironmentID != "" || len(environmentAccess(ctx)) > 0 {
		scope, scopeArgs := catalogDeployments(ctx, q.EnvironmentID)
		from += " AND EXISTS (SELECT 1 FROM service_deployments d WHERE d.service_id=s.id AND " + scope + ")"
		args = append(args, scopeArgs...)
	}

	if len(q.IDs) > 0 {
		from += " AND s.id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(q.IDs)), ",") + ")"
		for _, id := range q.IDs {
			args = append(args, id)
		}
	}
	if len(q.CategoryIDs) > 0 {
		marks, categoryArgs := topologyIDs(q.CategoryIDs)
		from += " AND s.category_id IN " + marks
		args = append(args, categoryArgs...)
	}
	if q.Search != "" {
		search := "s.name || ' ' || s.display_name || ' ' || c.name || ' ' || COALESCE(s.description,'') || ' ' || " + r.db.mapSearchText("s.tags") + " || ' ' || " + r.db.mapSearchText("s.metadata")
		from += " AND LOWER(" + search + ") LIKE ? ESCAPE '!'"
		args = append(args, catalogPattern(q.Search))
	}
	if q.Tag != "" {
		from += " AND LOWER(" + r.db.mapSearchText("s.tags") + ") LIKE ? ESCAPE '!'"
		args = append(args, catalogPattern(q.Tag))
	}
	if q.Health != "" {
		from += " AND " + state + "=?"
		args = append(args, q.Health)
	}

	last := "history.last_discovered_at_us"
	switch q.Activity {
	case discovery.Recent:
		from += " AND " + last + ">?"
		args = append(args, q.RecentCutoff.UnixMicro())
	case discovery.Idle:
		from += " AND " + last + "<=? AND " + last + ">?"
		args = append(args, q.RecentCutoff.UnixMicro(), q.InactiveCutoff.UnixMicro())
	case discovery.Inactive:
		from += " AND " + last + "<=?"
		args = append(args, q.InactiveCutoff.UnixMicro())
	case discovery.Never:
		if q.TrackingEnabled {
			from += " AND " + last + " IS NULL"
		} else {
			from += " AND 1=0"
		}
	}

	name := "LOWER(COALESCE(NULLIF(s.display_name,''),s.name))"
	order := "julianday(s.created_at), s.id"
	direction := " ASC"
	if strings.HasSuffix(q.Sort, "-desc") {
		direction = " DESC"
	}
	switch q.Sort {
	case "name-asc", "name-desc":
		order = name + direction + ", s.id"
	case "discovered-asc", "discovered-desc":
		order = "CASE WHEN " + last + " IS NULL THEN 1 ELSE 0 END, " + last + direction + ", " + name + ", s.id"
	case "discovery-count-asc", "discovery-count-desc":
		order = countExpr + direction + ", " + name + ", s.id"
	case "health":
		order = "CASE " + state + " WHEN 'unhealthy' THEN 0 WHEN 'degraded' THEN 1 WHEN 'healthy' THEN 2 WHEN 'unknown' THEN 3 ELSE 4 END, " + name + ", s.id"
	case "instances-asc", "instances-desc":
		order = "COALESCE(topology.instance_count,0)" + direction + ", " + name + ", s.id"
	}

	if q.GroupByCategory {
		order = categoryCatalogOrder(q.CategoryDescending) + "," + name + ",s.id"
	}
	return from, args, order, nil
}

func catalogDeployments(ctx context.Context, environmentID string) (string, []any) {
	query := "d.deleted_at IS NULL"
	var args []any
	if environmentID != "" {
		query += " AND d.environment_id=?"
		args = append(args, environmentID)
	}
	return appendEnvironmentAccess(ctx, query, "d.environment_id", args)
}

func (d *Database) jsonObjectRows(expr string) string {
	if d.provider == "postgres" {
		value := "CAST(" + expr + " AS jsonb)"
		if expr == "?" {
			return "jsonb_each_text(" + value + ")"
		}
		return "jsonb_each_text(CASE WHEN jsonb_typeof(" + value + ")='object' THEN " + value + " ELSE '{}'::jsonb END)"
	}
	if expr == "?" {
		return "json_each(?)"
	}
	return "json_each(CASE WHEN json_valid(" + expr + ") THEN " + expr + " ELSE '{}' END)"
}

func (d *Database) mapSearchText(column string) string {
	aggregate := "group_concat(key || ': ' || value, ', ' ORDER BY key)"
	if d.provider == "postgres" {
		aggregate = "string_agg(key || ': ' || value, ', ' ORDER BY key)"
	}
	return "COALESCE((SELECT " + aggregate + " FROM " + d.jsonObjectRows(column) + "),'None')"
}

var escapeCatalogPattern = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func catalogPattern(value string) string {
	return "%" + escapeCatalogPattern.Replace(strings.ToLower(strings.TrimSpace(value))) + "%"
}
