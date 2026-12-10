package auth

import (
	"net/http"
	"strings"
)

const networkPath = "/api/v1/security/network-policies"
const settingsPath = "/api/v1/settings"

func AdministrationPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/security/") || path == settingsPath || strings.HasPrefix(path, settingsPath+"/")
}

func administrationScope(method, path string) Scope {
	switch {
	case path == settingsPath+"/execution-requests" || strings.HasPrefix(path, settingsPath+"/execution-requests/"):
		if method == http.MethodGet {
			return "agents.read"
		}
		return "agents.manage"
	case strings.HasPrefix(path, settingsPath+"/agents"):
		switch {
		case method == http.MethodGet:
			return "agents.read"
		case strings.HasSuffix(path, "/assignment") || strings.HasSuffix(path, "/test"):
			return "agents.assign"
		case strings.HasSuffix(path, "/enrollments") || strings.HasSuffix(path, "/enrollment"):
			return "agents.enroll"
		case strings.HasSuffix(path, "/revoke"):
			return "agents.revoke"
		default:
			return "agents.manage"
		}
	case path == settingsPath+"/secret-cache" || strings.HasPrefix(path, settingsPath+"/secret-cache/") || strings.HasPrefix(path, settingsPath+"/secret-references/") && strings.HasSuffix(path, "/cache"):
		return ScopeAdmin
	case path == settingsPath+"/secret-groups" || strings.HasPrefix(path, settingsPath+"/secret-groups/"):
		return ScopeAdmin
	case strings.HasPrefix(path, settingsPath+"/secret-"):
		switch {
		case strings.HasSuffix(path, "/approve"):
			return "secrets.bindings.approve"
		case strings.HasPrefix(path, settingsPath+"/secret-bindings/"):
			return "secrets.use"
		case method == http.MethodGet:
			return "secrets.read"
		case strings.HasPrefix(path, settingsPath+"/secret-providers"):
			return "secrets.providers.manage"
		default:
			return "secrets.references.manage"
		}
	case path == networkPath && method == http.MethodPost:
		return "security.policies.create"
	case path == networkPath+"/evaluate":
		return "security.policies.evaluate"
	case path == networkPath+"/preview":
		return "security.policies.evaluate"
	case path == networkPath+"/configuration" && method != http.MethodGet:
		return ScopeAdmin
	case strings.HasPrefix(path, networkPath+"/") && method == http.MethodPut:
		return "security.policies.update"
	case strings.HasPrefix(path, networkPath+"/") && method == http.MethodDelete:
		return "security.policies.delete"
	case path == networkPath || strings.HasPrefix(path, networkPath+"/") || path == "/api/v1/security/blocked-destinations" || path == "/api/v1/security/blocked-destinations/attempts":
		return "security.policies.read"
	case strings.HasPrefix(path, "/api/v1/security/audit"):
		return "security.audit.read"
	case path == settingsPath && method == http.MethodGet:
		return "settings.read"
	case path == settingsPath+"/operational" && method == http.MethodGet:
		return "settings.read"
	case path == settingsPath+"/retention/preview":
		return "retention.preview"
	case strings.HasPrefix(path, settingsPath+"/retention") && method == http.MethodPut:
		return "retention.update"
	case strings.HasPrefix(path, settingsPath+"/retention"):
		return "retention.read"
	case path == settingsPath+"/maintenance/schedule" && method == http.MethodPut:
		return "maintenance.configure"
	case path == settingsPath+"/maintenance/cleanup":
		return "maintenance.execute"
	case strings.HasPrefix(path, settingsPath+"/maintenance/"):
		return "maintenance.read"
	}
	return ScopeAdmin
}

var AdministrationCapabilities = []Scope{
	"agents.read", "agents.assign", "agents.enroll", "agents.manage", "agents.revoke",
	"secrets.read", "secrets.providers.manage", "secrets.references.manage", "secrets.bindings.approve", "secrets.use", "secrets.execute",
	"security.policies.read", "security.policies.create", "security.policies.update", "security.policies.delete", "security.policies.evaluate", "security.audit.read",
	"settings.read", "retention.read", "retention.update", "retention.preview", "retention.activate", "retention.execute", "maintenance.read", "maintenance.configure", "maintenance.execute",
}
