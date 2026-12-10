package secrets

import "context"

type Binding struct {
	GroupID             string      `json:"groupId,omitempty"`
	CredentialMappingID string      `json:"credentialMappingId,omitempty"`
	UsernameMappingID   string      `json:"usernameMappingId,omitempty"`
	UsernameGroupID     string      `json:"usernameGroupId,omitempty"`
	Destination         Destination `json:"destination,omitempty"`
	CheckID             string      `json:"checkId"`
	CredentialID        string      `json:"credentialId"`
	UsernameID          string      `json:"usernameId,omitempty"`
	CredentialStamp     string      `json:"credentialRevision"`
	UsernameStamp       string      `json:"usernameRevision,omitempty"`
	Configuration       string      `json:"configurationRevision"`
	Updated             string      `json:"checkUpdatedAt"`
	Revision            string      `json:"revision"`
}
type ExecutionTarget struct {
	Check, Instance, Endpoint, Service, Environment, Host, Path, Stamp string
	Port                                                               int32
	Protocol                                                           int32
	Draft                                                              bool
}
type Store interface {
	ValidateCredentialTarget(context.Context, ExecutionTarget) error
	SecretBinding(context.Context, string) (Binding, error)
	SecretEntry(context.Context, string, ...string) (Entry, error)
	SecretEvent(context.Context, Event) error
}
type Event struct {
	PolicyDiagnostics []ProviderPolicyDiagnostic `json:"networkPolicy,omitempty"`
	Actor             string                     `json:"actor"`
	ExecutionID       string                     `json:"executionId"`
	CheckID           string                     `json:"checkId"`
	Binding           string                     `json:"bindingRevision"`
	Provider          string                     `json:"providerId"`
	Reference         string                     `json:"referenceId"`
	Service           string                     `json:"serviceId"`
	Environment       string                     `json:"environmentId"`
	Source            string                     `json:"executionSource"`
	Action            string                     `json:"action"`
	Outcome           string                     `json:"outcome"`
}

// Guard is executor-local. It cannot be supplied on an HTTP request or encoded in a check.
type guardKey struct{}

func WithGuard(ctx context.Context, guard func() error) context.Context {
	return WithContextGuard(ctx, func(context.Context) error { return guard() })
}
func WithContextGuard(ctx context.Context, guard func(context.Context) error) context.Context {
	return context.WithValue(ctx, guardKey{}, guard)
}
func Revalidate(ctx context.Context) error {
	if guard, ok := ctx.Value(guardKey{}).(func(context.Context) error); ok {
		return guard(ctx)
	}
	return nil
}

type permissionKey struct{}
type authorityGuardKey struct{}
type Authority struct {
	Actor   string
	Execute bool
	Scope   string
}

func WithAuthority(ctx context.Context, a Authority) context.Context {
	return context.WithValue(ctx, permissionKey{}, a)
}
func ExecutionAuthority(ctx context.Context) Authority {
	a, _ := ctx.Value(permissionKey{}).(Authority)
	return a
}

func WithAuthorityGuard(ctx context.Context, guard func(context.Context) error) context.Context {
	return context.WithValue(ctx, authorityGuardKey{}, guard)
}

func RevalidateAuthority(ctx context.Context) error {
	if guard, ok := ctx.Value(authorityGuardKey{}).(func(context.Context) error); ok {
		return guard(ctx)
	}
	return nil
}
