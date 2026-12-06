package api

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/company/service-registry/internal/secrets"
)

type deploymentProfile struct {
	Direct               bool     `json:"direct,omitempty"`
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Type                 string   `json:"type"`
	Method               string   `json:"authenticationMethod"`
	Endpoint             string   `json:"endpoint"`
	Environments         []string `json:"allowedEnvironments"`
	Projects             []string `json:"allowedProjects"`
	ProviderEnvironments []string `json:"allowedProviderEnvironments"`
	Paths                []string `json:"allowedSecretPaths"`
	Source               string   `json:"source"`
	ExecutionScope       string   `json:"executionScope"`
	Status               string   `json:"status"`
	Reason               string   `json:"reason,omitempty"`
	Usable               bool     `json:"usable"`
}

func deploymentProfiles(declarations []secrets.Profile, resolution, custody bool) ([]deploymentProfile, map[string]secrets.Profile) {
	counts := map[string]int{}
	for _, p := range declarations {
		counts[p.ID]++
	}
	catalog := []deploymentProfile{}
	active := map[string]secrets.Profile{}
	for index, p := range declarations {
		row := deploymentProfile{
			Name: "Invalid deployment profile", Type: "Infisical", Method: "UniversalAuth",
			Projects: []string{}, Environments: []string{}, ProviderEnvironments: []string{}, Paths: []string{},
			Source: "Deployment configuration", ExecutionScope: "Core",
		}
		if !p.Valid() || counts[p.ID] != 1 {
			row.Status, row.Reason = "Invalid configuration", "InvalidOrDuplicateProfile"
			slog.Warn("Secret authentication profile rejected", "profileIndex", index+1, "reason", row.Reason)
			catalog = append(catalog, row)
			continue
		}
		row.ID, row.Endpoint, row.Method, row.Direct = p.ID, p.Endpoint, p.Method, p.Direct
		row.Name = strings.TrimSpace(p.Name)
		if row.Name == "" {
			row.Name = row.ID
		}
		row.Environments = append(row.Environments, p.Environments...)
		row.Projects = append(row.Projects, p.Projects...)
		row.ProviderEnvironments = append(row.ProviderEnvironments, p.ProviderEnvironments...)
		row.Paths = append(row.Paths, p.Paths...)
		switch {
		case p.Disabled:
			row.Status, row.Reason = "Disabled", "ProfileDisabled"
		case !resolution:
			row.Status, row.Reason = "Disabled", "CoreResolutionDisabled"
		case p.Direct && !custody:
			row.Status, row.Reason = "Unavailable", "CustodyUnavailable"
		case !p.Direct && !p.CredentialsConfigured():
			row.Status, row.Reason = "Unavailable", "MissingCredentials"
		default:
			row.Status, row.Usable = "Configured", true
			active[p.ID] = p
		}
		catalog = append(catalog, row)
	}
	slices.SortStableFunc(catalog, func(a, b deploymentProfile) int { return strings.Compare(a.ID, b.ID) })
	return catalog, active
}
