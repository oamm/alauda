package auth

type Role string

const (
	RoleAdministrator Role = "Administrator"
	RoleOperator      Role = "Operator"
	RoleViewer        Role = "Viewer"
	RoleAutomation    Role = "Automation"
)

type Scope string

const (
	ScopeMetricsRead        Scope = "metrics.read"
	ScopeRead               Scope = "read"
	ScopeWrite              Scope = "write"
	ScopeAdmin              Scope = "admin"
	ScopeDiscoveryRead      Scope = "discovery.read"
	ScopeRegistryRead       Scope = "registry.read"
	ScopeRegistryWrite      Scope = "registry.write"
	ScopeHealthRead         Scope = "health.read"
	ScopeHealthWrite        Scope = "health.write"
	ScopeHealthExecute      Scope = "health.execute"
	ScopeHealthReport       Scope = "health.report"
	ScopeIncidentRead       Scope = "incident.read"
	ScopeIncidentResolve    Scope = "incident.resolve"
	ScopeEventsRead         Scope = "events.read"
	ScopeCategoriesRead     Scope = "categories.read"
	ScopeCategoriesCreate   Scope = "categories.create"
	ScopeCategoriesUpdate   Scope = "categories.update"
	ScopeCategoriesDelete   Scope = "categories.delete"
	ScopeAssignCategory     Scope = "services.assign-category"
	ScopeBulkAssignCategory Scope = "services.bulk-assign-category"
)

func RoleScopes(role Role) []Scope {
	switch role {
	case RoleAdministrator:
		return []Scope{ScopeRead, ScopeWrite, ScopeAdmin}
	case RoleOperator:
		return []Scope{ScopeRead, ScopeWrite, ScopeAssignCategory, ScopeBulkAssignCategory}
	case RoleAutomation:
		return []Scope{ScopeRead, ScopeWrite}
	case RoleViewer:
		return []Scope{ScopeRead}
	default:
		return nil
	}
}

// Narrow both sides of a delegated credential. A token minted before a role reduction
// must immediately lose privileges removed from the user's current role.
func intersectRoleScopes(granted, current []Scope) []Scope {
	result := make([]Scope, 0, len(granted))
	seen := map[Scope]bool{}
	add := func(candidates, ceiling []Scope) {
		for _, scope := range candidates {
			if !seen[scope] && HasScope(ceiling, scope) {
				result = append(result, scope)
				seen[scope] = true
			}
		}
	}
	add(granted, current)
	add(current, granted)
	return result
}
func ValidRole(role Role) bool {
	switch role {
	case RoleAdministrator, RoleOperator, RoleViewer, RoleAutomation:
		return true
	default:
		return false
	}
}

func HasScope(scopes []Scope, required Scope) bool {
	for _, scope := range scopes {
		if scope == ScopeAdmin || scope == required {
			return true
		}
		if scope == ScopeRead {
			switch required {
			case ScopeDiscoveryRead, ScopeRegistryRead, ScopeHealthRead, ScopeIncidentRead, ScopeEventsRead, ScopeCategoriesRead:
				return true
			}
		}
		if scope == ScopeWrite {
			switch required {
			case ScopeRegistryWrite, ScopeHealthWrite, ScopeHealthExecute, ScopeIncidentResolve:
				return true
			}
		}
	}
	return false
}
