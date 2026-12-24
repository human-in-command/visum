package contracttest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var Now = time.Date(2026, time.January, 15, 9, 30, 0, 0, time.UTC)

type Clock struct{}

func (Clock) Now() time.Time { return Now }

type Secrets map[string]string

func (s Secrets) Get(name string) (string, bool, error) {
	text, found := s[name]
	return text, found, nil
}

func (s Secrets) Names() ([]string, error) { return slices.Sorted(maps.Keys(s)), nil }

// It locks nothing between two processes.
type Tokens struct {
	OnLock func(*Tokens)

	mu      sync.Mutex
	stored  map[string]core.ConnectorToken
	seen    []core.ConnectorToken
	renewed int
	held    bool
}

func NewTokens(connector string, token core.ConnectorToken) *Tokens {
	return &Tokens{stored: map[string]core.ConnectorToken{connector: token}, seen: []core.ConnectorToken{token}}
}

func (s *Tokens) ReadToken(_ context.Context, connector string) (core.ConnectorToken, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, found := s.stored[connector]
	return token, found, nil
}

func (s *Tokens) WriteToken(_ context.Context, connector string, token core.ConnectorToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stored == nil {
		s.stored = map[string]core.ConnectorToken{}
	}
	s.stored[connector] = token
	s.seen = append(s.seen, token)
	s.renewed++
	return nil
}

func (s *Tokens) RefuseToken(_ context.Context, connector string, token core.ConnectorToken, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, found := s.stored[connector]
	if core.IsFinalTokenRefusal(code) && found && stored.RefusedAt == "" && stored.Refresh == token.Refresh {
		stored.RefusedAt = core.ToUTCISO(Now)
		s.stored[connector] = stored
	}
}

func (s *Tokens) LockToken(ctx context.Context, _ string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.OnLock != nil {
		s.OnLock(s)
	}
	s.setHeld(true)
	return func() { s.setHeld(false) }, nil
}

func (s *Tokens) setHeld(held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = held
}

func (s *Tokens) Held() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}

func (s *Tokens) Writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renewed
}

func (s *Tokens) secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	secrets := []string{}
	for _, token := range s.seen {
		secrets = append(secrets, token.Access, token.Refresh)
	}
	return secrets
}

type NoConfig struct{}

func (NoConfig) Value(_, _ string) (string, bool) { return "", false }

func (NoConfig) Bool(_, _ string) (value, declared bool) { return false, false }

func (NoConfig) Int(_, _ string) (int, bool) { return 0, false }

func (NoConfig) Section(string) map[string]string { return map[string]string{} }

func noWait(ctx context.Context, _ time.Duration) error { return ctx.Err() }

func Authorize(action, targetRef string) (core.WriteAuthorization, error) {
	preflight := &core.SealedPreflight{ID: 1, State: core.PreflightStateConfirmed, Action: action,
		ExpiresAt: core.ToUTCISO(Now.Add(20 * time.Minute))}
	authorization, err := core.AuthorizeWrite(preflight,
		core.AuthorizedWrite{Subject: "owner@example.com", Action: action, TargetRef: targetRef}, core.ToUTCISO(Now), nil)
	if err != nil {
		return authorization, fmt.Errorf("authorize %s on %s: %w", action, targetRef, err)
	}
	return authorization, nil
}

var (
	_ core.Clock       = Clock{}
	_ core.SecretStore = Secrets{}
	_ core.TokenStore  = (*Tokens)(nil)
	_ core.Config      = NoConfig{}
)
