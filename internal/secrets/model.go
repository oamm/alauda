// Package secrets describes executor-local credential access. Only metadata types are serializable.
package secrets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/address"
)

type Profile struct {
	Direct               bool     `yaml:"direct,omitempty" json:"-"`
	Runtime              bool     `yaml:"-" json:"-"`
	Environments         []string `yaml:"allowedEnvironments,omitempty" json:"-"`
	Projects             []string `yaml:"allowedProjects,omitempty" json:"-"`
	Paths                []string `yaml:"allowedSecretPaths,omitempty" json:"-"`
	ProviderEnvironments []string `yaml:"allowedProviderEnvironments,omitempty" json:"-"`
	ID                   string   `yaml:"id" json:"id"`
	Name                 string   `yaml:"name,omitempty" json:"-"`
	Disabled             bool     `yaml:"disabled,omitempty" json:"-"`
	Type                 string   `yaml:"type" json:"type"`
	Method               string   `yaml:"authenticationMethod" json:"authenticationMethod"`
	Endpoint             string   `yaml:"allowedProviderUrl" json:"endpoint"`
	AccessTokenEnv       string   `yaml:"accessTokenEnvironmentVariable,omitempty" json:"-"`
	ClientIDEnv          string   `yaml:"clientIdEnvironmentVariable" json:"-"`
	ClientSecretEnv      string   `yaml:"clientSecretEnvironmentVariable" json:"-"`
}

var nameRE = regexp.MustCompile("^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$")
var envRE = regexp.MustCompile("^ALAUDA_INFISICAL_[A-Z0-9_]{1,80}$")

func (p Profile) Valid() bool {
	if len(p.Name) > 100 || strings.ContainsAny(p.Name, "\r\n\t\x00") {
		return false
	}
	u, e := url.Parse(p.Endpoint)
	if e != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") || strings.HasSuffix(u.Hostname(), ".") {
		return false
	}
	if raw := u.Port(); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != raw {
			return false
		}
	}
	for _, list := range [][]string{p.Environments, p.Projects, p.ProviderEnvironments} {
		for _, v := range list {
			if !nameRE.MatchString(v) {
				return false
			}
		}
	}
	for _, root := range p.Paths {
		if !validPath(root) {
			return false
		}
	}
	validID := nameRE.MatchString(p.ID) || p.Runtime && p.ID == RuntimeProfileID
	validOrigin := u.Scheme == "https" && u.User == nil && u.Hostname() != "" && address.ValidateHost(u.Hostname()) == nil && p.Endpoint == "https://"+u.Host && validID && p.Type == "Infisical"
	if !validOrigin {
		return false
	}
	if p.Direct {
		return (p.Method == "UniversalAuth" || p.Method == "TokenAuth") && p.ClientIDEnv == "" && p.ClientSecretEnv == "" && p.AccessTokenEnv == "" &&
			len(p.Environments) > 0 && len(p.Projects) > 0 && len(p.ProviderEnvironments) > 0 && len(p.Paths) > 0
	}
	if p.Method == "TokenAuth" {
		return envRE.MatchString(p.AccessTokenEnv) && p.ClientIDEnv == "" && p.ClientSecretEnv == ""
	}
	return p.Method == "UniversalAuth" && p.AccessTokenEnv == "" && envRE.MatchString(p.ClientIDEnv) && envRE.MatchString(p.ClientSecretEnv) && p.ClientIDEnv != p.ClientSecretEnv
}
func (p Profile) CredentialsConfigured() bool {
	if p.Method == "TokenAuth" {
		return (Credentials{AccessToken: os.Getenv(p.AccessTokenEnv)}).Valid(p.Method)
	}
	return strings.TrimSpace(os.Getenv(p.ClientIDEnv)) != "" && strings.TrimSpace(os.Getenv(p.ClientSecretEnv)) != ""
}
func (p Profile) AllowsProviderEnvironment(environment string) bool {
	return nameRE.MatchString(environment) && (len(p.ProviderEnvironments) == 0 || slices.Contains(p.ProviderEnvironments, environment))
}
func (p Profile) Stamp() string {
	fields := []any{p.ID, p.Type, p.Method, p.Endpoint, p.ClientIDEnv, p.ClientSecretEnv, p.Environments, p.Projects, p.Paths, p.ProviderEnvironments}
	if p.Direct {
		fields = append(fields, "direct")
	}
	if p.Method == "TokenAuth" && !p.Direct {
		fields = append(fields, p.AccessTokenEnv)
	}
	return Digest(fields)
}
func Digest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type Lifecycle struct {
	CreatedAt time.Time `json:"createdAtUtc"`
	UpdatedAt time.Time `json:"updatedAtUtc"`
	CreatedBy string    `json:"createdBy"`
	UpdatedBy string    `json:"updatedBy"`
}
type EnvironmentMapping struct {
	Environment string `json:"environmentId"`
	Remote      string `json:"providerEnvironment"`
}

type Provider struct {
	Mappings []EnvironmentMapping `json:"environmentMappings,omitempty"`
	// ExecutionEnvironment comes from an authorized reference or a server-selected verification scope.
	ExecutionEnvironment string `json:"-"`
	Lifecycle
	CredentialSource       string     `json:"credentialSource,omitempty"`
	CredentialEnvelope     string     `json:"-"`
	CredentialRevision     int64      `json:"-"`
	CredentialUpdatedAt    *time.Time `json:"-"`
	CredentialUpdatedBy    string     `json:"-"`
	CredentialVerification string     `json:"-"`
	ReferenceCount         int        `json:"referenceCount"`
	Type                   string     `json:"providerType"`
	Method                 string     `json:"authenticationMethod"`
	LastSuccess            *time.Time `json:"lastSuccessfulAt,omitempty"`
	ID                     string     `json:"id"`
	Name                   string     `json:"name"`
	Description            string     `json:"description"`
	Profile                string     `json:"profileId"`
	Endpoint               string     `json:"endpoint"`
	Environment            string     `json:"environmentId,omitempty"`
	Project                string     `json:"projectId"`
	ProviderEnvironment    string     `json:"providerEnvironment,omitempty"`
	Path                   string     `json:"pathScope"`
	Source                 string     `json:"executionSource"`
	Enabled                bool       `json:"enabled"`
	Timeout                int        `json:"timeoutSeconds"`
	Retries                int        `json:"maxRetries"`
	Revision               int64      `json:"revision"`
	VerifiedAt             *time.Time `json:"lastVerifiedAt,omitempty"`
	Verification           string     `json:"verification,omitempty"`
}

// NormalizeMappings projects the first mapping into the legacy API and index fields.
func (p *Provider) NormalizeMappings() {
	if p.Mappings == nil && p.Environment != "" {
		p.Mappings = []EnvironmentMapping{{p.Environment, p.ProviderEnvironment}}
	}
	if len(p.Mappings) > 0 {
		slices.SortFunc(p.Mappings, func(a, b EnvironmentMapping) int { return strings.Compare(a.Environment, b.Environment) })
		p.Environment, p.ProviderEnvironment = p.Mappings[0].Environment, p.Mappings[0].Remote
	}
}

func (p Provider) Mapping(environment string) (string, bool) {
	if p.Mappings == nil {
		return p.ProviderEnvironment, environment != "" && environment == p.Environment && p.ProviderEnvironment != ""
	}
	for _, m := range p.Mappings {
		if m.Environment == environment && m.Remote != "" {
			return m.Remote, true
		}
	}
	return "", false
}

func (p Provider) NetworkEnvironment() string {
	if p.ExecutionEnvironment != "" {
		return p.ExecutionEnvironment
	}
	return p.Environment
}

func validPath(s string) bool {
	if s == "/" {
		return true
	}
	if len(s) > 300 || path.Clean(s) != s || !strings.HasPrefix(s, "/") {
		return false
	}
	for _, part := range strings.Split(s[1:], "/") {
		if !nameRE.MatchString(part) {
			return false
		}
	}
	return true
}
func (p Profile) AllowsPath(value string) bool {
	return validPath(value) && (len(p.Paths) == 0 || slices.ContainsFunc(p.Paths, func(root string) bool { return root == "/" || value == root || strings.HasPrefix(value, root+"/") }))
}
func (p Provider) Valid(profile Profile) bool {
	seen := map[string]bool{}
	for _, m := range p.Mappings {
		if seen[m.Environment] || !nameRE.MatchString(m.Environment) || !profile.AllowsProviderEnvironment(m.Remote) || len(profile.Environments) > 0 && !slices.Contains(profile.Environments, m.Environment) {
			return false
		}
		seen[m.Environment] = true
	}
	if p.Mappings != nil && (len(p.Mappings) == 0 || p.Mappings[0].Environment != p.Environment || p.Mappings[0].Remote != p.ProviderEnvironment) {
		return false
	}
	if profile.Direct {
		if p.CredentialSource != "Direct" || !profile.AllowsProviderEnvironment(p.ProviderEnvironment) {
			return false
		}
	} else if p.CredentialSource != "" && p.CredentialSource != "Deployment" {
		return false
	}
	if (p.Type != "" && p.Type != profile.Type) || (p.Method != "" && p.Method != profile.Method) {
		return false
	}
	if profile.Disabled || p.ProviderEnvironment != "" && !profile.AllowsProviderEnvironment(p.ProviderEnvironment) {
		return false
	}
	if len(profile.Environments) > 0 && !slices.Contains(profile.Environments, p.Environment) || len(profile.Projects) > 0 && !slices.Contains(profile.Projects, p.Project) {
		return false
	}
	if p.Path != "/" && !profile.AllowsPath(p.Path) {
		return false
	}
	return profile.Valid() && p.Profile == profile.ID && p.Endpoint == profile.Endpoint && len(strings.TrimSpace(p.Name)) > 0 && len(p.Name) <= 100 && len(p.Description) <= 500 && p.Source == "Core" && nameRE.MatchString(p.Environment) && nameRE.MatchString(p.Project) && validPath(p.Path) && p.Timeout >= 1 && p.Timeout <= 30 && p.Retries >= 0 && p.Retries <= 2
}

type Destination struct {
	Service     string `json:"serviceId"`
	Environment string `json:"environmentId"`
	Source      string `json:"executionSource"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Operation   string `json:"operation"`
	Path        string `json:"endpointPath,omitempty"`
	Database    string `json:"database,omitempty"`
}

func (d Destination) IsHTTP() bool { return d.Protocol == "http" || d.Protocol == "https" }

func (d Destination) Valid() bool {
	if d.Source != "Core" || d.Port < 1 || d.Port > 65535 || address.ValidateHost(d.Host) != nil || d.Host != strings.ToLower(d.Host) || strings.HasSuffix(d.Host, ".") || !nameRE.MatchString(d.Environment) || d.Service != "" && !nameRE.MatchString(d.Service) {
		return false
	}
	switch d.Protocol {
	case "redis":
		return d.Operation == "RedisPing" && d.Path == "" && d.Database == ""
	case "postgres":
		return d.Operation == "PostgresSelectOne" && nameRE.MatchString(d.Database) && d.Path == ""
	case "http", "https":
		// The operation identifiers predate plaintext HTTP and are part of stored bindings.
		return (d.Operation == "HttpsBearer" || d.Operation == "HttpsBasic" || d.Operation == "HttpsApiKey") && validPath(d.Path) && d.Database == ""
	}
	return false
}

type Reference struct {
	CacheTTLSeconds    *int     `json:"cacheTTLSeconds,omitempty"`
	GroupID            string   `json:"groupId,omitempty"`
	MappingID          string   `json:"mappingId,omitempty"`
	Alias              string   `json:"alias,omitempty"`
	Reusable           bool     `json:"reusable,omitempty"`
	Source             string   `json:"source,omitempty"`
	Description        string   `json:"description,omitempty"`
	Environment        string   `json:"environmentId,omitempty"`
	EnvironmentIDs     []string `json:"environmentIds,omitempty"`
	DefinitionRevision int64    `json:"definitionRevision,omitempty"`
	BindingRevision    int64    `json:"bindingRevision,omitempty"`
	Lifecycle
	UsedBy              int         `json:"usedBy,omitempty"`
	ID                  string      `json:"id"`
	Name                string      `json:"name"`
	ProviderID          string      `json:"providerId"`
	Project             string      `json:"projectId"`
	ProviderEnvironment string      `json:"providerEnvironment"`
	Path                string      `json:"secretPath"`
	Key                 string      `json:"secretName"`
	Role                string      `json:"role"`
	Destination         Destination `json:"destination"`
	Revision            int64       `json:"revision"`
	Enabled             bool        `json:"enabled"`
	Approval            string      `json:"approval,omitempty"`
}

func (r Reference) Valid(p Provider) bool {
	remote, mapped := p.Mapping(r.Destination.Environment)
	if !mapped || r.ProviderEnvironment != remote || r.Destination.Service == "" && !r.Reusable {
		return false
	}
	return r.Destination.Valid() && len(strings.TrimSpace(r.Name)) > 0 && len(r.Name) <= 100 && r.ProviderID == p.ID && r.Project == p.Project && r.Destination.Source == p.Source && (r.Role == "credential" || r.Role == "username" && (!r.Destination.IsHTTP() || r.Destination.Operation == "HttpsBasic")) && nameRE.MatchString(r.ProviderEnvironment) && nameRE.MatchString(r.Key) && validPath(r.Path) && (p.Path == "/" || p.Path == r.Path || strings.HasPrefix(r.Path, p.Path+"/"))
}

type Entry struct {
	CacheRevision       int64 `json:"-"`
	GroupRevision       int64 `json:"-"`
	Provider            Provider
	Reference           Reference
	Envelope            string   `json:"-"`
	GroupEnvironment    string   `json:"-"`
	GroupEnvironmentIDs []string `json:"-"`
}

func (e Entry) Stamp(profile Profile) string {
	r := e.Reference
	if !r.Reusable {
		r.GroupID = ""
		r.Alias = ""
		r.MappingID = ""
	}
	r.Approval = ""
	r.UsedBy = 0
	r.Lifecycle = Lifecycle{}
	return Digest([]any{r, e.Provider.ID, e.Provider.Revision, profile.Stamp()})
}
func (e Entry) Authorize(profile Profile, dest Destination) error {
	switch {
	case !e.Provider.Enabled:
		return Code("SecretProviderDisabled")
	case !e.Reference.Enabled:
		return Code("SecretReferenceDisabled")
	case !e.Provider.Valid(profile):
		return Code("AuthenticationProfileUnavailable")
	case !profile.AllowsPath(e.Reference.Path) || !profile.AllowsProviderEnvironment(e.Reference.ProviderEnvironment):
		return Code("SecretBindingDenied")
	case !e.Reference.Valid(e.Provider) || e.Reference.Destination != dest:
		return Code("SecretBindingDenied")
	case e.Reference.Approval != e.Stamp(profile):
		return Code("SecretBindingRevisionMismatch")
	}
	return nil
}

type Code string

func (c Code) Error() string { return string(c) }
func Diagnostic(err error) Code {
	var c Code
	if errors.As(err, &c) {
		return c
	}
	return "SecretResolutionFailed"
}

type Capabilities struct {
	AuthenticationMethods []string `json:"authenticationMethods"`
	IndividualRead        bool     `json:"individualRead"`
	VerifyAuthentication  bool     `json:"verifyAuthentication"`
}

type Adapter interface {
	Capabilities() Capabilities
	Verify(context.Context, Provider, Profile) error
	Resolve(context.Context, Entry, Profile) ([]byte, error)
}

// DefinitionStamp excludes display aliases and consumption context. It is never
// authority by itself: a binding must independently authorize a concrete target.
func (e Entry) DefinitionStamp() string {
	r := e.Reference
	if r.DefinitionRevision != 0 {
		identity := []any{r.ID, r.GroupID, r.Source, r.Environment, r.Path, r.Key, r.DefinitionRevision, e.Provider.ID, e.Provider.Revision}
		if len(r.EnvironmentIDs) > 0 {
			identity = append(identity, r.EnvironmentIDs)
		}
		return Digest(identity)
	}
	revision := r.Revision
	if r.BindingRevision != 0 {
		revision = r.BindingRevision
	}
	return Digest([]any{r.ID, r.GroupID, r.Path, r.Key, revision, r.Enabled, e.Provider.ID, e.Provider.Revision})
}

// NormalizeEnvironmentScope retains the scalar environment for existing data
// and older readers. New selections may specify a nonempty list.
func NormalizeEnvironmentScope(environment string, ids []string) (string, []string, error) {
	if ids == nil {
		return environment, nil, nil
	}
	if len(ids) == 0 || len(ids) > 256 {
		return "", nil, Code("EnvironmentScopeMismatch")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	if ids[0] == "" || len(slices.Compact(slices.Clone(ids))) != len(ids) ||
		environment != "" && environment != ids[0] {
		return "", nil, Code("EnvironmentScopeMismatch")
	}
	if len(ids) == 1 {
		return ids[0], nil, nil
	}
	return ids[0], ids, nil
}

func ScopedEnvironmentIDs(environment string, ids []string) []string {
	if len(ids) > 0 {
		return ids
	}
	if environment != "" {
		return []string{environment}
	}
	return nil
}

func ScopeAllows(scope []string, environment string) bool {
	return len(scope) == 0 || slices.Contains(scope, environment)
}

func ScopeIncludes(scope, requested []string) bool {
	if len(scope) == 0 {
		return true
	}
	if len(requested) == 0 {
		return false
	}
	for _, id := range requested {
		if !slices.Contains(scope, id) {
			return false
		}
	}
	return true
}

func (r Reference) Scope() []string {
	return ScopedEnvironmentIDs(r.Environment, r.EnvironmentIDs)
}

func (r Reference) LocalCustodyScope() string {
	if len(r.EnvironmentIDs) == 0 {
		return r.Environment
	}
	return Digest(r.EnvironmentIDs)
}

func (e Entry) AllowsEnvironment(environment string) bool {
	return ScopeAllows(e.Reference.Scope(), environment) &&
		ScopeAllows(ScopedEnvironmentIDs(e.GroupEnvironment, e.GroupEnvironmentIDs), environment)
}

func (e Entry) ForConsumption(dest Destination, role string, profile Profile) (Entry, error) {
	if !e.Reference.Reusable {
		return e, nil
	}
	if !e.Reference.Enabled {
		return e, Code("SecretReferenceDisabled")
	}
	if !dest.Valid() || !e.AllowsEnvironment(dest.Environment) {
		return e, Code("SecretAccessDenied")
	}
	if e.Reference.Source == "Local" {
		e.Reference.Destination, e.Reference.Role = dest, role
		return e, nil
	}
	remote, ok := e.Provider.Mapping(dest.Environment)
	if !ok || !e.Reference.Enabled || !e.Provider.Enabled || !dest.Valid() || !validPath(e.Reference.Path) || !nameRE.MatchString(e.Reference.Key) || !profile.AllowsPath(e.Reference.Path) || !(e.Provider.Path == "/" || e.Reference.Path == e.Provider.Path || strings.HasPrefix(e.Reference.Path, e.Provider.Path+"/")) {
		return e, Code("SecretBindingDenied")
	}
	e.Provider.ExecutionEnvironment = dest.Environment
	e.Reference.Destination = dest
	e.Reference.Role = role
	e.Reference.Project = e.Provider.Project
	e.Reference.ProviderEnvironment = remote
	e.Reference.Approval = e.Stamp(profile)
	return e, nil
}

func ValidAlias(s string) bool       { return nameRE.MatchString(s) }
func ValidLocation(p, k string) bool { return validPath(p) && nameRE.MatchString(k) }

func LocalSecretContext(id, environment string) string {
	return Digest([]string{"alauda:registered-secret:v1", id, environment})
}
