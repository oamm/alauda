package storage

import (
	"context"
	"strings"
	"time"
)

type StatusPublishedEnvironment struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type StatusPresentationGroup struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Components []StatusComponent `json:"components"`
}
type StatusComponent struct {
	ID            string   `json:"id"`
	ServiceID     string   `json:"serviceId"`
	EnvironmentID string   `json:"environmentId"`
	Name          string   `json:"displayName"`
	CheckIDs      []string `json:"checkIds"`
	Visibility    string   `json:"visibility"`
	Internal      *bool    `json:"internal,omitempty"`
}
type StatusCatalogItem struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	ServiceID       string `json:"serviceId"`
	ServiceName     string `json:"serviceName"`
	EnvironmentID   string `json:"environmentId"`
	EnvironmentName string `json:"environmentName"`
	CategoryID      string `json:"categoryId"`
	Category        string `json:"category"`
	Public          bool   `json:"publicApproved"`
	Revision        int64  `json:"revision"`
	CheckRevision   string `json:"checkRevision"`
	AffectsOverall  bool   `json:"affectsOverallStatus"`
}

func statusComponentKey(service, environment, check string) [3]string {
	if service != "" {
		check = ""
	}
	return [3]string{service, environment, check}
}

func (d *Database) StatusCatalog(ctx context.Context) ([]StatusCatalogItem, error) {
	return d.statusCatalog(ctx, nil)
}
func (d *Database) statusCatalog(ctx context.Context, selected []string) ([]StatusCatalogItem, error) {
	q := `SELECT h.id,h.name,scope.service_id,COALESCE(NULLIF(scope.service_name,''),h.name),scope.environment_id,scope.environment_name,
		COALESCE(c.id,''),COALESCE(c.name,''),COALESCE(h.status_visibility='public' AND h.status_published_revision=h.updated_at,FALSE),
		h.status_revision,h.updated_at,h.status_affects_overall FROM health_checks h JOIN health_check_scope scope ON scope.check_id=h.id
		LEFT JOIN service_categories c ON c.id=scope.category_id WHERE h.deleted_at IS NULL`
	q, args := appendEnvironmentAccess(ctx, q, "scope.environment_id", nil)
	if len(selected) > 0 {
		if len(selected) > 250 {
			return nil, ErrAdminInvalid
		}
		q += " AND h.id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(selected)), ",") + ")"
		for _, id := range selected {
			args = append(args, id)
		}
	}
	q += " ORDER BY scope.service_name,h.name,h.id"
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusCatalogItem{}
	for rows.Next() {
		var v StatusCatalogItem
		if err = rows.Scan(&v.ID, &v.Name, &v.ServiceID, &v.ServiceName, &v.EnvironmentID, &v.EnvironmentName, &v.CategoryID, &v.Category, &v.Public, &v.Revision, &v.CheckRevision, &v.AffectsOverall); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Pending approvals are explicit administrator intent, bound to current check revisions.
func (d *Database) pendingStatusApprovals(ctx context.Context, s PublicStatusSettings) (map[string]StatusCheckApproval, error) {
	out := map[string]StatusCheckApproval{}
	if len(s.CheckApprovals) > 250 || s.Groups == nil && len(s.CheckApprovals) > 0 {
		return nil, ErrAdminInvalid
	}
	selected := map[string]bool{}
	for _, g := range s.Groups {
		for _, c := range g.Components {
			if c.Visibility == "public" {
				for _, id := range c.CheckIDs {
					selected[id] = true
				}
			}
		}
	}
	for _, a := range s.CheckApprovals {
		if !selected[a.ID] || out[a.ID].ID != "" || strings.TrimSpace(a.DisplayName) == "" || !statusText(a.DisplayName, 100) {
			return nil, ErrAdminInvalid
		}
		current, err := d.StatusVisibility(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if current.Revision != a.Revision || current.CheckRevision != a.CheckRevision {
			return nil, ErrAdminConflict
		}
		out[a.ID] = a
	}
	return out, nil
}
func (d *Database) ValidateStatusComposition(ctx context.Context, s PublicStatusSettings) error {
	if len(s.Groups) > 100 || len(s.Environments) > 100 {
		return ErrAdminInvalid
	}
	if s.Groups == nil {
		if len(s.CheckApprovals) > 0 {
			return ErrAdminInvalid
		}
		return nil
	} // legacy request; existing composition is preserved
	pending, err := d.pendingStatusApprovals(ctx, s)
	if err != nil {
		return err
	}
	catalog, err := d.StatusCatalog(ctx)
	if err != nil {
		return err
	}
	checks := map[string]StatusCatalogItem{}
	for _, v := range catalog {
		checks[v.ID] = v
	}
	approved := map[string]bool{}
	labels := map[string]bool{}
	for _, e := range s.Environments {
		label := strings.ToLower(strings.TrimSpace(e.Label))
		if e.ID == "" || approved[e.ID] || !statusText(e.Label, 100) {
			return ErrAdminInvalid
		}
		var exists bool
		if err = d.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM environments WHERE id=? AND deleted_at IS NULL AND enabled=1)", e.ID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrAdminInvalid
		}
		if len(s.Environments) > 1 && (label == "" || labels[label]) {
			return ErrAdminInvalid
		}
		approved[e.ID] = true
		labels[label] = true
	}
	groups := map[string]bool{}
	names := map[string]bool{}
	components := map[string]bool{}
	identities := map[[3]string]bool{}
	total := 0
	checkTotal := 0
	for _, g := range s.Groups {
		name := strings.TrimSpace(g.Name)
		if g.ID == "" || groups[g.ID] || name == "" || !statusText(name, 80) || names[strings.ToLower(name)] {
			return ErrAdminInvalid
		}
		groups[g.ID] = true
		names[strings.ToLower(name)] = true
		for _, c := range g.Components {
			total++
			if len(c.CheckIDs) == 0 || c.ServiceID == "" && len(c.CheckIDs) != 1 {
				return ErrAdminInvalid
			}
			identity := statusComponentKey(c.ServiceID, c.EnvironmentID, c.CheckIDs[0])
			if total > 250 || c.ID == "" || components[c.ID] || identities[identity] || strings.TrimSpace(c.Name) == "" || !statusText(c.Name, 100) || len(c.CheckIDs) == 0 || len(c.CheckIDs) > 250 || c.Visibility != "internal" && c.Visibility != "public" {
				return ErrAdminInvalid
			}
			components[c.ID] = true
			identities[identity] = true
			checkTotal += len(c.CheckIDs)
			if checkTotal > 250 {
				return ErrAdminInvalid
			}
			seen := map[string]bool{}
			for _, id := range c.CheckIDs {
				v, ok := checks[id]
				if !ok || seen[id] || v.ServiceID != c.ServiceID || v.EnvironmentID != c.EnvironmentID {
					return ErrAdminInvalid
				}
				seen[id] = true
				if c.Visibility == "public" && (!v.Public && pending[id].ID == "" || !approved[c.EnvironmentID]) {
					return ErrAdminPermission
				}
			}
		}
	}
	return nil
}
func (d *Database) importLegacyStatusComposition(ctx context.Context, s *PublicStatusSettings) error {
	s.Groups = []StatusPresentationGroup{}
	s.Environments = []StatusPublishedEnvironment{}
	rows, err := d.Query(ctx, `SELECT h.id,sd.service_id,sd.environment_id,h.status_name,h.status_public_category,h.status_visibility FROM health_checks h JOIN health_check_scope sd ON sd.check_id=h.id WHERE h.instance_id IS NOT NULL AND h.deleted_at IS NULL AND h.status_visibility IN ('internal','public') ORDER BY CASE WHEN h.status_visibility='public' THEN 0 ELSE 1 END,h.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	groups := map[string]int{}
	env := map[string]bool{}
	count := 0
	identities := map[string][2]int{}
	for rows.Next() {
		count++
		if count > 250 {
			s.MigrationNotice = "Legacy layout exceeded 250 selected checks. Review additional monitored services in the composition catalog."
			break
		}
		var id, svc, e, name, category, visibility string
		if err = rows.Scan(&id, &svc, &e, &name, &category, &visibility); err != nil {
			return err
		}
		if name == "" {
			name = "Monitored component"
		}
		if category == "" || visibility == "public" && !s.GroupByCategory {
			// Previously hidden category labels are not new publication approval.
			category = "Services"
		}
		gi, ok := groups[category]
		if !ok {
			gi = len(s.Groups)
			groups[category] = gi
			s.Groups = append(s.Groups, StatusPresentationGroup{ID: "legacy-group:" + id, Name: category, Components: []StatusComponent{}})
		}
		identity := svc + "|" + e
		if at, exists := identities[identity]; exists {
			c := &s.Groups[at[0]].Components[at[1]]
			if c.Visibility == visibility && s.Groups[at[0]].Name == category {
				c.CheckIDs = append(c.CheckIDs, id)
			} else {
				s.MigrationNotice = "Some legacy checks had conflicting presentation settings for the same service and environment. Review their representative check selection."
			}
		} else {
			identities[identity] = [2]int{gi, len(s.Groups[gi].Components)}
			s.Groups[gi].Components = append(s.Groups[gi].Components, StatusComponent{ID: "legacy:" + id, ServiceID: svc, EnvironmentID: e, Name: name, CheckIDs: []string{id}, Visibility: visibility})
		}
		if visibility == "public" && !env[e] {
			env[e] = true
			s.Environments = append(s.Environments, StatusPublishedEnvironment{ID: e})
		}
	}
	if len(s.Environments) > 1 {
		s.MigrationNotice = "Review public environment labels before publishing multiple environments. Existing internal names were not published automatically."
	}
	s.DefaultToMonitored = len(s.Groups) == 0
	return rows.Err()
}
func (d *Database) ComposedStatus(ctx context.Context, s PublicStatusSettings, f StatusFilter, now time.Time) ([]InternalStatusItem, bool, error) {
	pending, err := d.pendingStatusApprovals(ctx, s)
	if err != nil {
		return nil, false, err
	}
	ids := []string{}
	for _, g := range s.Groups {
		for _, c := range g.Components {
			ids = append(ids, c.CheckIDs...)
		}
	}
	if len(ids) == 0 {
		return []InternalStatusItem{}, false, nil
	}
	catalog, err := d.statusCatalog(ctx, ids)
	if err != nil {
		return nil, false, err
	}
	categories := map[[3]string]string{}
	environmentNames := map[string]string{}
	contributes := map[string]bool{}
	for _, c := range catalog {
		categories[statusComponentKey(c.ServiceID, c.EnvironmentID, c.ID)] = c.CategoryID
		environmentNames[c.EnvironmentID] = c.EnvironmentName
		contributes[c.ID] = c.AffectsOverall
	}
	category, search := f.Category, strings.ToLower(f.Search)
	f.CheckIDs = ids
	f.AllMonitored = !f.Public
	f.Category = ""
	f.Search = ""
	rows, limited, err := d.ServiceStatus(ctx, f, now)
	if err != nil {
		return nil, false, err
	}
	byID := map[string]InternalStatusItem{}
	for _, row := range rows {
		byID[row.CheckID] = row
	}
	environments := map[string]string{}
	for _, e := range s.Environments {
		environments[e.ID] = e.Label
	}
	out := []InternalStatusItem{}
	for _, g := range s.Groups {
		for _, c := range g.Components {
			if len(c.CheckIDs) == 0 {
				continue
			}
			componentCategory, visible := categories[statusComponentKey(c.ServiceID, c.EnvironmentID, c.CheckIDs[0])]
			if !visible || category != "" && componentCategory != category {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(c.Name+" "+g.Name), search) {
				continue
			}
			label, approved := environments[c.EnvironmentID]
			if f.Public && (c.Visibility != "public" || !approved || len(s.Environments) > 1 && strings.TrimSpace(label) == "") {
				continue
			}
			if !f.Public && c.Internal != nil && !*c.Internal {
				continue
			}
			if f.Environment != "" && f.Environment != c.EnvironmentID {
				continue
			}
			item := InternalStatusItem{ComponentID: c.ID, ServiceID: c.ServiceID, EnvironmentID: c.EnvironmentID, StatusItem: StatusItem{Name: c.Name, Category: g.Name, Status: StatusOperational, Days: statusTimeline(f, now)}}
			if f.Public {
				item.Description = label
			} else {
				item.Description = environmentNames[c.EnvironmentID]
			}
			invalid := false
			for _, id := range c.CheckIDs {
				item.AffectsOverall = item.AffectsOverall || contributes[id]
				row, ok := byID[id]
				if !ok || row.ServiceID != c.ServiceID || row.EnvironmentID != c.EnvironmentID {
					if !f.Public || pending[id].ID == "" {
						invalid = true
					}
					item.Status = worseStatus(item.Status, StatusUnknown)
					item.CurrentReason = "InsufficientEvidence"
					continue
				}
				mergeStatusEvidence(&item, row)
			}
			if f.Public && invalid {
				continue
			}
			finishStatusComponent(&item)
			out = append(out, item)
		}
	}
	return out, limited, nil
}

func mergeStatusEvidence(item *InternalStatusItem, row InternalStatusItem) {
	item.EvidenceChecks = append(item.EvidenceChecks, row.CheckID)
	if !row.informational {
		current := row.Status
		if row.warning && current == StatusUnavailable {
			current = StatusDegraded
		}
		if next := worseStatus(item.Status, current); next != item.Status || item.CurrentReason == "" {
			item.Status, item.CurrentReason = next, row.CurrentReason
		}
		item.requiredChecks++
	}
	if item.CheckID == "" {
		item.CheckID = row.CheckID
	}
	if row.LastCompletedCheck != nil && (item.LastCompletedCheck == nil || row.LastCompletedCheck.After(*item.LastCompletedCheck)) {
		item.LastCompletedCheck = row.LastCompletedCheck
	}
	for i, b := range row.Days {
		dst := &item.Days[i]
		dst.Passed += b.Passed
		dst.Degraded += b.Degraded
		dst.Failed += b.Failed
		dst.Unknown += b.Unknown
		dst.Successful += b.Successful
		dst.Unsuccessful += b.Unsuccessful
		dst.Outcomes.Passed += b.Outcomes.Passed
		dst.Outcomes.Failed += b.Outcomes.Failed
		dst.Outcomes.Unknown += b.Outcomes.Unknown
		dst.Outcomes.Blocked += b.Outcomes.Blocked
		dst.Outcomes.NotExecuted += b.Outcomes.NotExecuted
		if dst.FirstObservation == "" || b.FirstObservation != "" && b.FirstObservation < dst.FirstObservation {
			dst.FirstObservation = b.FirstObservation
		}
		if b.LastObservation > dst.LastObservation {
			dst.LastObservation = b.LastObservation
		}
		dst.retainedFrom = b.retainedFrom
		if row.informational {
			continue
		}
		dst.required++
		if dst.required == 1 {
			dst.available, dst.impaired, dst.unavailable, dst.unknownTime = b.available, b.impaired, b.unavailable, b.unknownTime
			dst.stamped, dst.unstamped = b.stamped, b.unstamped
			if row.warning {
				dst.impaired += dst.unavailable
				dst.unavailable = 0
			}
		}
		status := b.Status
		if row.warning && status == StatusUnavailable {
			status = StatusDegraded
		}
		if dst.requiredStatus == "" || dst.requiredStatus == StatusNoData {
			dst.requiredStatus = status
			if dst.required > 1 && status == StatusOperational {
				dst.requiredStatus = StatusUnknown
			}
		} else if status == StatusNoData {
			dst.requiredStatus = worseStatus(dst.requiredStatus, StatusUnknown)
		} else {
			dst.requiredStatus = worseStatus(dst.requiredStatus, status)
		}
	}
}

func finishStatusComponent(item *InternalStatusItem) {
	if item.requiredChecks == 0 {
		item.Status, item.CurrentReason = StatusUnknown, "InsufficientEvidence"
		for i := range item.Days {
			if item.Days[i].Outcomes.Total() > 0 {
				item.Days[i].requiredStatus = StatusUnknown
			}
		}
	}
	for i := range item.Days {
		bucket := &item.Days[i]
		if bucket.requiredStatus == StatusNoData && bucket.Outcomes.Total() > 0 {
			bucket.requiredStatus = StatusUnknown
		}
	}
	summarizeStatusHistory(&item.StatusItem)
}

// MonitoredStatus groups registered checks and presents each direct check independently.
func (d *Database) MonitoredStatus(ctx context.Context, f StatusFilter, now time.Time) ([]InternalStatusItem, bool, error) {
	f.AllMonitored = true
	search := strings.ToLower(f.Search)
	f.Search = ""
	rows, limited, err := d.ServiceStatus(ctx, f, now)
	if err != nil {
		return nil, false, err
	}
	items := []InternalStatusItem{}
	positions := map[[3]string]int{}
	for _, row := range rows {
		if search != "" && !strings.Contains(strings.ToLower(row.ServiceName), search) {
			continue
		}
		identity := statusComponentKey(row.ServiceID, row.EnvironmentID, row.CheckID)
		i, exists := positions[identity]
		if !exists {
			i = len(items)
			positions[identity] = i
			items = append(items, InternalStatusItem{ServiceID: row.ServiceID, EnvironmentID: row.EnvironmentID, StatusItem: StatusItem{
				Name: row.ServiceName, Description: row.EnvironmentName, Category: row.Category, Status: StatusOperational, Days: statusTimeline(f, now),
			}})
		}
		items[i].AffectsOverall = items[i].AffectsOverall || row.AffectsOverall
		mergeStatusEvidence(&items[i], row)
	}
	for i := range items {
		finishStatusComponent(&items[i])
	}
	return items, limited, nil
}
func worseStatus(a, b string) string {
	rank := func(s string) int {
		switch s {
		case StatusUnavailable:
			return 3
		case StatusDegraded:
			return 2
		case StatusUnknown:
			return 1
		case StatusOperational:
			return 0
		}
		return 1
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}
