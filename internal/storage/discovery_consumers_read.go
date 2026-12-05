package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/company/service-registry/internal/discovery"
)

type ConsumerSummary struct {
	Activity     discovery.Activity
	Known        int
	Identified   int64
	Unidentified int64
	Unattributed int64
	Historical   int64
}

func (r *ServiceRepository) ConsumerSummary(ctx context.Context, serviceID, environmentID string) (ConsumerSummary, error) {
	scope, args := relationshipScope(ctx, environmentID)
	activity, historyArgs := activityFrom(ctx, environmentID)
	known := "(SELECT COUNT(*) FROM (SELECT rel.consumer_name,rel.consumer_namespace FROM discovery_consumer_relationships rel JOIN environments e ON e.id=rel.environment_id AND e.deleted_at IS NULL WHERE rel.service_id=?" + scope + " GROUP BY rel.consumer_name,rel.consumer_namespace) consumers)"
	params := append([]any{serviceID}, args...)
	params = append(params, historyArgs...)
	params = append(params, serviceID)
	var result ConsumerSummary
	var total int64
	var last sql.NullInt64
	err := r.db.QueryRow(ctx, "SELECT COALESCE("+sumDiscoveryCount()+",0),MAX(activity.last_discovered_at_us),"+
		"COALESCE("+sumDiscoveryColumn("activity.identified_count")+",0),COALESCE("+sumDiscoveryColumn("activity.unidentified_count")+",0),COALESCE("+sumDiscoveryColumn("activity.unattributed_count")+",0),"+known+
		activity+" AND activity.service_id=?", params...).Scan(&total, &last, &result.Identified, &result.Unidentified, &result.Unattributed, &result.Known)
	result.Activity = makeActivity(total, last)
	// Totals saturate at int64 max. Keep the accounting invariant in that projection.
	result.Identified = min(result.Identified, total)
	result.Unidentified = min(result.Unidentified, total-result.Identified)
	result.Unattributed = min(result.Unattributed, total-result.Identified-result.Unidentified)
	result.Historical = total - result.Identified - result.Unidentified - result.Unattributed
	return result, err
}

// ServiceVisible checks the same active deployment scope as the service catalog.
func (r *ServiceRepository) ServiceVisible(ctx context.Context, serviceID, environmentID string) (bool, error) {
	if environmentID == "" && len(environmentAccess(ctx)) == 0 {
		return true, nil
	}
	scope, args := catalogDeployments(ctx, environmentID)
	var visible bool
	err := r.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM service_deployments d WHERE d.service_id=? AND "+scope+")", append([]any{serviceID}, args...)...).Scan(&visible)
	return visible, err
}

type ConsumerRelationshipQuery struct {
	ServiceID     string
	EnvironmentID string
	Outgoing      bool
	Search        string
	Sort          string
	Kind          string
	PageSize      int
	Offset        int
}

type ConsumerRelationship struct {
	Name        string
	Namespace   string
	ServiceID   string
	DisplayName string
	First       time.Time
	Last        time.Time
	Count       int64
}

func relationshipScope(ctx context.Context, environmentID string) (string, []any) {
	var args []any
	where := ""
	if environmentID != "" {
		where = " AND rel.environment_id=?"
		args = append(args, environmentID)
	}
	return appendEnvironmentAccess(ctx, where, "rel.environment_id", args)
}

func canonicalConsumerAssociation(ctx context.Context, environmentID string) (string, []any) {
	match, args := catalogDeployments(ctx, environmentID)
	return ` EXISTS (SELECT 1 FROM service_deployments d
		JOIN environments ns ON ns.id=d.environment_id AND ns.deleted_at IS NULL
		WHERE d.service_id=consumer.id AND ` + match + `
		AND ((rel.consumer_namespace='' AND ns.id=rel.environment_id) OR (rel.consumer_namespace<>'' AND ns.key=rel.consumer_namespace)))`, args
}

func (r *ServiceRepository) ConsumerRelationships(ctx context.Context, q ConsumerRelationshipQuery) ([]ConsumerRelationship, int, error) {
	observed, args := relationshipScope(ctx, q.EnvironmentID)
	observed = " FROM discovery_consumer_relationships rel JOIN environments e ON e.id=rel.environment_id AND e.deleted_at IS NULL " + observed
	association, scopeArgs := canonicalConsumerAssociation(ctx, q.EnvironmentID)

	var from string
	var params []any
	const firstLast = "MIN(rel.first_discovered_at_us),MAX(rel.last_discovered_at_us),"
	count := sumDiscoveryColumn("rel.discovery_count")
	if q.Outgoing {
		from = "SELECT target.name,'',target.id,target.display_name," + firstLast + count + observed +
			" JOIN services target ON target.id=rel.service_id AND target.deleted_at IS NULL" +
			" JOIN services consumer ON consumer.id=? AND consumer.name=rel.consumer_name AND consumer.deleted_at IS NULL AND " + association
		if q.EnvironmentID != "" || len(environmentAccess(ctx)) > 0 {
			from += " WHERE EXISTS (SELECT 1 FROM service_deployments visible WHERE visible.service_id=target.id AND visible.environment_id=rel.environment_id AND visible.deleted_at IS NULL)"
		}
		from += " GROUP BY target.id,target.name,target.display_name"
		params = append(args, q.ServiceID)
		params = append(params, scopeArgs...)
	} else {
		from = "SELECT rel.consumer_name,rel.consumer_namespace,COALESCE(MAX(consumer.id),''),''," + firstLast + count + observed +
			" LEFT JOIN services consumer ON consumer.name=rel.consumer_name AND consumer.deleted_at IS NULL AND " + association +
			" WHERE rel.service_id=? GROUP BY rel.consumer_name,rel.consumer_namespace"
		params = append(args, scopeArgs...)
		params = append(params, q.ServiceID)
	}
	query := "WITH grouped(name,namespace,service_id,display_name,first_us,last_us,discoveries) AS (" + from + ")"
	where := " FROM grouped WHERE 1=1"
	var filters []any
	if q.Search != "" {
		where += " AND (LOWER(name) LIKE ? ESCAPE '!' OR LOWER(namespace) LIKE ? ESCAPE '!' OR LOWER(display_name) LIKE ? ESCAPE '!')"
		value := catalogPattern(q.Search)
		filters = append(filters, value, value, value)
	}
	switch q.Kind {
	case "REGISTERED":
		where += " AND service_id<>''"
	case "EXTERNAL":
		where += " AND service_id=''"
	}
	order := "last_us DESC, LOWER(name), name, namespace, service_id"
	switch q.Sort {
	case "count":
		order = "discoveries DESC, last_us DESC, LOWER(name), name, namespace, service_id"
	case "name":
		order = "LOWER(COALESCE(NULLIF(display_name,''),name)), name, namespace, service_id"
	}

	// One statement returns both the requested page and its unsliced size, even
	// when a previously valid page becomes empty.
	sqlQuery := query + ", result_count AS (SELECT COUNT(*) AS total" + where + "), page AS (SELECT *" + where +
		" ORDER BY " + order + " LIMIT ? OFFSET ?) SELECT page.*,result_count.total FROM result_count LEFT JOIN page ON 1=1 ORDER BY " + order
	readArgs := append(append(params, filters...), filters...)
	rows, err := r.db.Query(ctx, sqlQuery, append(readArgs, q.PageSize, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]ConsumerRelationship, 0, q.PageSize)
	var total int
	for rows.Next() {
		var name, namespace, id, display sql.NullString
		var first, last, number sql.NullInt64
		if err := rows.Scan(&name, &namespace, &id, &display, &first, &last, &number, &total); err != nil {
			return nil, 0, err
		}
		if name.Valid {
			items = append(items, ConsumerRelationship{Name: name.String, Namespace: namespace.String, ServiceID: id.String, DisplayName: display.String,
				First: time.UnixMicro(first.Int64).UTC(), Last: time.UnixMicro(last.Int64).UTC(), Count: number.Int64})
		}
	}
	return items, total, rows.Err()
}

func ValidateConsumerRelationshipQuery(q ConsumerRelationshipQuery) error {
	if q.PageSize < 1 || q.PageSize > 100 || q.Offset < 0 || len(q.Search) > 256 {
		return errors.New("invalid pagination or search length")
	}
	switch q.Sort {
	case "", "recent", "count", "name":
	default:
		return errors.New("sort must be recent, count or name")
	}
	switch q.Kind {
	case "", "REGISTERED", "EXTERNAL":
	default:
		return errors.New("consumerType must be REGISTERED or EXTERNAL")
	}
	if q.Outgoing && strings.TrimSpace(q.Kind) != "" {
		return errors.New("consumerType applies to incoming consumers")
	}
	return nil
}
