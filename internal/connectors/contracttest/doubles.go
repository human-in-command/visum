// The doubles of an adapter under test: a clock that does not move, secrets in memory, an empty configuration, and
// authorizations issued by the core itself, from a synthetic confirmed pre-flight.

package contracttest

import (
	"context"
	"fmt"
	"maps"
	"slices"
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
	_ core.Config      = NoConfig{}
)
