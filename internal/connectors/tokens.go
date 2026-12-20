// When the access token of an OAuth connector is renewed (ported from `jeton_acces` of the `auth.py` of the Microsoft
// 365 and Gmail connectors). The rule is the same for both, and a mistake in it disconnects the owner: it lives here
// once, and an adapter brings only the request that renews.

package connectors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/human-in-command/visum/internal/core"
)

// TokenRenewal asks the provider for a new token in exchange for the current one. The answer keeps what the provider
// did not give again (the refresh token, the scopes). A refusal is a *core.ConnectorError whose RemoteCode is the OAuth
// error: a final one is recorded with the token.
type TokenRenewal func(ctx context.Context, current core.ConnectorToken) (core.ConnectorToken, error)

// TokenKeeper gives the credential of one connection, renewed when it has to be.
type TokenKeeper struct {
	store        core.TokenStore
	clock        core.Clock
	connector    string
	notConnected string
	renewal      TokenRenewal
	mu           sync.Mutex // one renewal at a time in this process, even where the store has no lock
}

// NewTokenKeeper keeps the token of a connector in this environment. notConnected is what to tell the owner when no
// token is stored.
func (e Environment) NewTokenKeeper(connector, notConnected string, renewal TokenRenewal) (*TokenKeeper, error) {
	if e.Tokens == nil || e.Clock == nil || renewal == nil {
		return nil, settingsFailure(core.CodeExternal, connector, "no token store was given")
	}
	return &TokenKeeper{store: e.Tokens, clock: e.Clock, connector: connector, notConnected: notConnected,
		renewal: renewal}, nil
}

// Format says which connector the keeper serves: the store behind it can hold tokens.
func (k *TokenKeeper) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, k.String()) }

// String says which connector the keeper serves.
func (k *TokenKeeper) String() string { return "TokenKeeper(" + k.connector + ")" }

// GoString says which connector the keeper serves.
func (k *TokenKeeper) GoString() string { return k.String() }

// Token is the stored token, as it is. Its absence is a failure of code CodeAuthRequired.
func (k *TokenKeeper) Token(ctx context.Context) (core.ConnectorToken, error) {
	token, found, err := k.store.ReadToken(ctx, k.connector)
	if err != nil {
		return core.ConnectorToken{}, k.storeFailure(ctx, "the stored token could not be read")
	}
	if !found {
		return core.ConnectorToken{}, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: k.notConnected}
	}
	return token, nil
}

// Credential is the credential of the next request. A token close to its end is renewed first, so that a write, which
// is never sent twice, does not leave with a token about to die.
func (k *TokenKeeper) Credential(ctx context.Context) (Credential, error) {
	token, err := k.Token(ctx)
	if err != nil {
		return Credential{}, err
	}
	if token.Usable(k.clock.Now()) {
		return BearerCredential(token.Access), nil
	}
	return k.renewed(ctx, BearerCredential(token.Access))
}

// Replace is the credential to use after the provider refused one that looked valid (HTTP 401).
func (k *TokenKeeper) Replace(ctx context.Context, refused Credential) (Credential, error) {
	return k.renewed(ctx, refused)
}

// Store keeps the token of a new sign-in. It takes the renewal lock: a renewal of the old token that ended after it would
// put the old connection back.
func (k *TokenKeeper) Store(ctx context.Context, token core.ConnectorToken) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	release, err := k.store.LockToken(ctx, k.connector)
	if err != nil {
		return k.storeFailure(ctx, "the renewal lock of the token could not be taken")
	}
	defer release()
	token.RefusedAt = ""
	if k.store.WriteToken(context.WithoutCancel(ctx), k.connector, token) != nil {
		return k.storeFailure(ctx, "the token of the new connection could not be stored")
	}
	return nil
}

// renewed gives a credential other than the one that no longer serves. Under the lock, the token is read again: another
// process may have renewed it during the wait, and renewing a second time would throw its token away.
func (k *TokenKeeper) renewed(ctx context.Context, worn Credential) (Credential, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	release, err := k.store.LockToken(ctx, k.connector)
	if err != nil {
		return Credential{}, k.storeFailure(ctx, "the renewal lock of the token could not be taken")
	}
	defer release()

	current, err := k.Token(ctx)
	if err != nil {
		return Credential{}, err
	}
	if credential := BearerCredential(current.Access); credential != worn && current.Usable(k.clock.Now()) {
		return credential, nil
	}
	next, err := k.renewal(ctx, current)
	// What the provider answered is recorded even when the caller gave up meanwhile: a renewal may have ended the
	// token it replaces.
	settled := context.WithoutCancel(ctx)
	if err != nil {
		var refusal *core.ConnectorError
		if errors.As(err, &refusal) {
			k.store.RefuseToken(settled, k.connector, current, refusal.RemoteCode)
		}
		return Credential{}, err
	}
	next.RefusedAt = ""
	if k.store.WriteToken(settled, k.connector, next) != nil {
		return Credential{}, k.storeFailure(ctx, "the renewed token could not be stored")
	}
	return BearerCredential(next.Access), nil
}

// storeFailure never quotes the error of the store: it is not known to hold no secret.
func (k *TokenKeeper) storeFailure(ctx context.Context, what string) error {
	failure := &core.ConnectorError{Code: core.CodeExternal, Reason: "connector “" + k.connector + "”: " + what}
	return failure.WithContextCause(context.Cause(ctx))
}
