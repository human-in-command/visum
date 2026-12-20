// The doubles of an adapter under test: a clock that does not move, secrets in memory, an empty configuration, and
// authorizations issued by the core itself, from a synthetic confirmed pre-flight.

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

// Now is the instant of every contract test.
var Now = time.Date(2026, time.January, 15, 9, 30, 0, 0, time.UTC)

// Clock is stopped at Now.
type Clock struct{}

// Now implements core.Clock.
func (Clock) Now() time.Time { return Now }

// Secrets is a secret store in memory: the stored JSON of each connector.
type Secrets map[string]string

// Get implements core.SecretStore.
func (s Secrets) Get(name string) (string, bool, error) {
	text, found := s[name]
	return text, found, nil
}

// Names implements core.SecretStore.
func (s Secrets) Names() ([]string, error) { return slices.Sorted(maps.Keys(s)), nil }

// Tokens is a token store in memory. It locks nothing between two processes: OnLock stands for what another one did while
// the lock was awaited.
type Tokens struct {
	OnLock func(*Tokens)

	mu      sync.Mutex
	stored  map[string]core.ConnectorToken
	seen    []core.ConnectorToken
	renewed int
	held    bool
}

// NewTokens holds the token of one connector.
func NewTokens(connector string, token core.ConnectorToken) *Tokens {
	return &Tokens{stored: map[string]core.ConnectorToken{connector: token}, seen: []core.ConnectorToken{token}}
}

// ReadToken implements core.TokenStore.
func (s *Tokens) ReadToken(_ context.Context, connector string) (core.ConnectorToken, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, found := s.stored[connector]
	return token, found, nil
}

// WriteToken implements core.TokenStore.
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

// RefuseToken implements core.TokenStore.
func (s *Tokens) RefuseToken(_ context.Context, connector string, token core.ConnectorToken, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, found := s.stored[connector]
	if core.IsFinalTokenRefusal(code) && found && stored.RefusedAt == "" && stored.Refresh == token.Refresh {
		stored.RefusedAt = core.ToUTCISO(Now)
		s.stored[connector] = stored
	}
}

// LockToken implements core.TokenStore.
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

// Held reports whether the renewal lock is taken.
func (s *Tokens) Held() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}

// Writes is how many tokens were stored.
func (s *Tokens) Writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renewed
}

// secrets is every secret the store ever held, to look for them in what the adapter says.
func (s *Tokens) secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	secrets := []string{}
	for _, token := range s.seen {
		secrets = append(secrets, token.Access, token.Refresh)
	}
	return secrets
}

// NoConfig is a configuration that declares nothing.
type NoConfig struct{}

// Value implements core.Config.
func (NoConfig) Value(_, _ string) (string, bool) { return "", false }

// Bool implements core.Config.
func (NoConfig) Bool(_, _ string) (value, declared bool) { return false, false }

// Int implements core.Config.
func (NoConfig) Int(_, _ string) (int, bool) { return 0, false }

// Section implements core.Config.
func (NoConfig) Section(string) map[string]string { return map[string]string{} }

// noWait is the pause between two attempts of a read, without the pause.
func noWait(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// Authorize issues an authorization the way a command does, from a pre-flight confirmed for this action.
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
