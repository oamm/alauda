package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrInvalidCredentials = errors.New("invalid credentials")

type Service struct {
	repo     *Repository
	tokenTTL time.Duration
}

func NewService(repo *Repository, tokenTTL time.Duration) *Service {
	return &Service{repo: repo, tokenTTL: tokenTTL}
}

func (s *Service) Login(ctx context.Context, username, password string) (*CreatedToken, *User, error) {
	user, err := s.repo.GetUserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrInvalidCredentials
		}
		return nil, nil, err
	}
	if !user.Enabled || !CheckPassword(user.PasswordHash, password) {
		return nil, nil, ErrInvalidCredentials
	}
	expiresAt := time.Now().UTC().Add(s.tokenTTL)
	created, err := s.repo.CreateToken(ctx, CreateTokenInput{
		UserID:    user.ID,
		Name:      "session",
		Scopes:    RoleScopes(user.Role),
		ExpiresAt: &expiresAt,
		CreatedBy: user.ID,
	})
	if err != nil {
		return nil, nil, err
	}
	_ = s.repo.TouchLogin(ctx, user.ID)
	return created, user, nil
}

func (s *Service) LoginSession(ctx context.Context, username, password, userAgent, clientIP string) (*CreatedSession, *User, error) {
	user, err := s.repo.GetUserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrInvalidCredentials
		}
		return nil, nil, err
	}
	if !user.Enabled || !CheckPassword(user.PasswordHash, password) {
		return nil, nil, ErrInvalidCredentials
	}
	session, err := s.repo.CreateSession(ctx, user.ID, s.tokenTTL, userAgent, clientIP)
	if err != nil {
		return nil, nil, err
	}
	_ = s.repo.TouchLogin(ctx, user.ID)
	return session, user, nil
}

func (s *Service) AuthenticateToken(ctx context.Context, secret string) (*Principal, error) {
	return s.authenticateToken(ctx, HashToken(secret), true)
}

func (s *Service) authenticateToken(ctx context.Context, verifier string, touch bool) (*Principal, error) {
	token, user, err := s.repo.findToken(ctx, verifier, touch)
	if err != nil {
		return nil, err
	}
	return &Principal{
		UserID:                user.ID,
		Username:              user.Username,
		Role:                  user.Role,
		TokenID:               token.ID,
		Scopes:                intersectRoleScopes(token.Scopes, RoleScopes(user.Role)),
		EnvironmentIDs:        token.EnvironmentIDs,
		MustChangePassword:    user.MustChangePassword,
		AuthorizationRevision: user.UpdatedAt,
	}, nil
}

func (s *Service) AuthenticateApplicationKey(ctx context.Context, secret string) (*Principal, error) {
	return s.authenticateApplicationKey(ctx, HashToken(secret), true)
}

func (s *Service) authenticateApplicationKey(ctx context.Context, verifier string, touch bool) (*Principal, error) {
	key, err := s.repo.findApplicationKey(ctx, verifier, touch)
	if err != nil {
		return nil, err
	}
	return &Principal{ApplicationKeyID: key.ID, Scopes: key.Scopes, EnvironmentIDs: key.EnvironmentIDs}, nil
}

func (s *Service) AuthenticateSession(ctx context.Context, secret string) (*Principal, error) {
	return s.authenticateSession(ctx, HashToken(secret), true)
}

func (s *Service) authenticateSession(ctx context.Context, verifier string, touch bool) (*Principal, error) {
	session, user, err := s.repo.findSession(ctx, verifier, touch)
	if err != nil {
		return nil, err
	}
	return &Principal{UserID: user.ID, Username: user.Username, Role: user.Role, SessionID: session.ID, Scopes: RoleScopes(user.Role), MustChangePassword: user.MustChangePassword, AuthorizationRevision: user.UpdatedAt}, nil
}

func (s *Service) CreateToken(ctx context.Context, principal *Principal, input CreateTokenInput) (*CreatedToken, error) {
	if principal == nil || !HasScope(principal.Scopes, ScopeAdmin) {
		return nil, errors.New("admin scope is required")
	}
	if len(input.Scopes) == 0 {
		input.Scopes = []Scope{ScopeRead}
	}
	input.CreatedBy = principal.UserID
	return s.repo.CreateToken(ctx, input)
}

func (s *Service) CreateApplicationKey(ctx context.Context, principal *Principal, input CreateApplicationKeyInput) (*CreatedApplicationKey, error) {
	if principal == nil || !HasScope(principal.Scopes, ScopeAdmin) {
		return nil, errors.New("admin scope is required")
	}
	if len(input.Scopes) == 0 {
		input.Scopes = []Scope{ScopeRead}
	}
	input.CreatedBy = principal.UserID
	return s.repo.CreateApplicationKey(ctx, input)
}
