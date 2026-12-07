package secrets

// RuntimeProfileID cannot collide with a deployment profile identifier.
const RuntimeProfileID = "@application"

// ApplicationProfile binds a runtime credential to the exact origin and access
// scope in its provider record. Egress still requires independent network authorization.
func (p Provider) ApplicationProfile() Profile {
	if p.CredentialSource != "Direct" || p.Profile != RuntimeProfileID {
		return Profile{}
	}
	environments, remotes := []string{p.Environment}, []string{p.ProviderEnvironment}
	if len(p.Mappings) > 0 {
		environments, remotes = nil, nil
		for _, m := range p.Mappings {
			environments = append(environments, m.Environment)
			remotes = append(remotes, m.Remote)
		}
	}
	return Profile{Runtime: true, Direct: true, ID: RuntimeProfileID, Type: "Infisical",
		Method: p.Method, Endpoint: p.Endpoint, Environments: environments,
		Projects: []string{p.Project}, ProviderEnvironments: remotes, Paths: []string{p.Path}}
}

// ApplicationCredentialConfig supplies deployment limits without machine identity inputs.
type ApplicationCredentialConfig struct {
	AllowRegistration *bool                  `yaml:"allowRegistration"`
	Connections       []CredentialConnection `yaml:"connections"`
	KeyFile           string                 `yaml:"keyFile"`
	AutomaticKeyFile  string                 `yaml:"automaticKeyFile"`
	PreviousKeyFile   string                 `yaml:"previousKeyFile"`
}

type CredentialConnection struct {
	ID                   string   `yaml:"id"`
	Endpoint             string   `yaml:"allowedProviderUrl"`
	Environments         []string `yaml:"allowedEnvironments"`
	Projects             []string `yaml:"allowedProjects"`
	ProviderEnvironments []string `yaml:"allowedProviderEnvironments"`
	Paths                []string `yaml:"allowedSecretPaths"`
}

// Profiles adapts deployment ceilings to the existing provider contract. Stable IDs
// let existing bindings and ciphertext continue to enforce the exact policy stamp.
func (c ApplicationCredentialConfig) Profiles() []Profile {
	var profiles []Profile
	for _, connection := range c.Connections {
		for _, method := range []string{"UniversalAuth", "TokenAuth"} {
			p := Profile{ID: "application-" + connection.ID + "-" + method, Name: connection.ID, Type: "Infisical", Direct: true,
				Method: method, Endpoint: connection.Endpoint, Environments: connection.Environments, Projects: connection.Projects,
				ProviderEnvironments: connection.ProviderEnvironments, Paths: connection.Paths}
			if !nameRE.MatchString(connection.ID) {
				p.ID = ""
			}
			profiles = append(profiles, p)
		}
	}
	return profiles
}
