// The token port of the connectors over the vault (core.TokenStore): the same row, the same fields and the same lock
// file as `assistant/coffre.py`, so that a token renewed by one implementation is read by the other, and that the two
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

// The fields of a stored token.
const (
	fieldAccess    = "access_token"
	fieldRefresh   = "refresh_token"
	fieldExpiresAt = "expires_at" // seconds since the epoch, with a fraction
	fieldScope     = "scope"
	fieldRefusedAt = "refuse_le"
)

// maxExpirySeconds bounds a stored expiry to what a date can hold (the year 9999).
const maxExpirySeconds = 253402300799

var _ core.TokenStore = (*Vault)(nil)

// ReadToken implements core.TokenStore.
func (v *Vault) ReadToken(ctx context.Context, connector string) (core.ConnectorToken, bool, error) {
	stored, err := v.Read(ctx, connector, natureToken)
	if err != nil || stored == nil {
		return core.ConnectorToken{}, false, err
	}
	return tokenFromSecret(stored), true, nil
}

// WriteToken implements core.TokenStore.
func (v *Vault) WriteToken(ctx context.Context, connector string, token core.ConnectorToken) error {
	return v.Write(ctx, connector, natureToken, secretFromToken(token), sourceToken)
}

// RefuseToken implements core.TokenStore.
func (v *Vault) RefuseToken(ctx context.Context, connector string, token core.ConnectorToken, code string) {
	v.RecordRefusal(ctx, connector, secretFromToken(token), code)
}

// LockToken implements core.TokenStore. A wait that the context ends leaves the lock to whoever takes it next.
func (v *Vault) LockToken(ctx context.Context, connector string) (func(), error) {
	path, err := v.TokenLockPath(ctx, connector)
	if err != nil {
		return nil, err
	}
	lock := platform.NewFileLock(path, true)
	acquired := make(chan bool, 1)
	go func() { acquired <- lock.Acquire() }()
	select {
	case held := <-acquired:
		if !held {
			return nil, fmt.Errorf("take the renewal lock of the %s token", connector)
		}
		return lock.Release, nil
	case <-ctx.Done():
		go func() {
			if <-acquired {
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

// secretFromToken is the fields Python writes: a missing refresh token is a null, and a refusal is there only when
// there is one.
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
