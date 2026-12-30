// Same row, fields and lock file as `assistant/coffre.py`: each reads the token the other renews, and the two
// never renew it at the same time.

//nolint:misspell // the secret natures and the fields shared with Python are French, byte for byte
package store

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

const (
	natureToken = "jeton"
	// sourceToken is the origin Python gives a token it stores (`coffre.ecrire`).
	sourceToken = "connexion"
)

const (
	fieldAccess    = "access_token"
	fieldRefresh   = "refresh_token"
	fieldExpiresAt = "expires_at" // seconds since the epoch, with a fraction
	fieldScope     = "scope"
	fieldRefusedAt = "refuse_le"
)

// Seconds since the epoch at the end of the year 9999, the most a date can hold.
const maxExpirySeconds = 253402300799

var _ core.TokenStore = (*Vault)(nil)

func (v *Vault) ReadToken(ctx context.Context, connector string) (core.ConnectorToken, bool, error) {
	stored, err := v.Read(ctx, connector, natureToken)
	if err != nil || stored == nil {
		return core.ConnectorToken{}, false, err
	}
	return tokenFromSecret(stored), true, nil
}

func (v *Vault) WriteToken(ctx context.Context, connector string, token core.ConnectorToken) error {
	return v.Write(ctx, connector, natureToken, secretFromToken(token), sourceToken)
}

func (v *Vault) RefuseToken(ctx context.Context, connector string, token core.ConnectorToken, code string) {
	v.RecordRefusal(ctx, connector, secretFromToken(token), code)
}

// A wait that the context ends leaves the lock to whoever takes it next.
func (v *Vault) LockToken(ctx context.Context, connector string) (func(), error) {
	path, err := v.TokenLockPath(ctx, connector)
	if err != nil {
		return nil, err
	}
	lock := platform.NewFileLock(path, true)
	type attempt struct {
		held bool
		err  error
	}
	acquired := make(chan attempt, 1)
	go func() {
		held, err := lock.Acquire()
		acquired <- attempt{held, err}
	}()
	select {
	case got := <-acquired:
		if got.err != nil {
			return nil, fmt.Errorf("take the renewal lock of the %s token: %w", connector, got.err)
		}
		if !got.held {
			return nil, fmt.Errorf("take the renewal lock of the %s token", connector)
		}
		return lock.Release, nil
	case <-ctx.Done():
		go func() {
			if (<-acquired).held {
				lock.Release()
			}
		}()
		return nil, context.Cause(ctx)
	}
}

// tokenFromSecret reads the stored fields. A field of another type than the one Python writes is an absent one.
func tokenFromSecret(stored map[string]any) core.ConnectorToken {
	text := func(field string) string {
		value, _ := stored[field].(string)
		return value
	}
	token := core.ConnectorToken{Access: text(fieldAccess), Refresh: text(fieldRefresh), Scope: text(fieldScope),
		RefusedAt: text(fieldRefusedAt)}
	if seconds, ok := stored[fieldExpiresAt].(float64); ok && seconds > 0 && seconds <= maxExpirySeconds {
		whole, fraction := math.Modf(seconds)
		token.ExpiresAt = time.Unix(int64(whole), int64(fraction*float64(time.Second))).UTC()
	}
	return token
}

// The fields Python writes: a missing refresh token is a null, a refusal is there only when there is one.
func secretFromToken(token core.ConnectorToken) map[string]any {
	stored := map[string]any{fieldAccess: token.Access, fieldRefresh: nil, fieldExpiresAt: 0, fieldScope: token.Scope}
	if token.Refresh != "" {
		stored[fieldRefresh] = token.Refresh
	}
	if !token.ExpiresAt.IsZero() {
		stored[fieldExpiresAt] = float64(token.ExpiresAt.UnixMicro()) / float64(time.Second/time.Microsecond)
	}
	if token.RefusedAt != "" {
		stored[fieldRefusedAt] = token.RefusedAt
	}
	return stored
}
