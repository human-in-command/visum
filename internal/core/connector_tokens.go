// The renewable token of a connector that signs in through OAuth (ported from the token half of `assistant/coffre.py`
// and of the `auth.py` of the Microsoft 365 and Gmail connectors). The settings of a connector are read through
// SecretStore and never change during a command; a token is replaced while the command runs, by this process or by
// another one. It has a port of its own, so that an adapter can renew it without knowing where it is kept.

package core

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// TokenRenewalMargin is how long before its end an access token is renewed (`MARGE_EXPIRATION`).
const TokenRenewalMargin = 120 * time.Second

const redactedToken = "ConnectorToken(" + redactedValue + ")"

// ConnectorToken is the stored token of one account. Access and Refresh are secrets: printed, logged or encoded, the
// whole value is redacted. fmt does not reach the methods of an unexported field: a struct that keeps one redacts
// itself.
type ConnectorToken struct {
	Access    string
	Refresh   string    // "" when the provider gave none: the owner signs in again at the end of Access
	ExpiresAt time.Time // the end of Access, zero when it is not known
	Scope     string    // the scopes granted, as the provider wrote them
	RefusedAt string    // UTC ISO, set when the provider refused for good to renew it; a new token never carries it
}

// Expired reports whether the access token has to be renewed before it is used. An unknown end is expired.
func (t ConnectorToken) Expired(now time.Time) bool {
	return t.ExpiresAt.IsZero() || !now.Before(t.ExpiresAt.Add(-TokenRenewalMargin))
}

// Usable reports whether the access token can be sent as it is.
func (t ConnectorToken) Usable(now time.Time) bool { return t.Access != "" && !t.Expired(now) }

// Format redacts the token under every verb.
func (t ConnectorToken) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedToken) }

// String redacts the token.
func (t ConnectorToken) String() string { return redactedToken }

// GoString redacts the token.
func (t ConnectorToken) GoString() string { return redactedToken }

// MarshalText redacts the token in JSON and in structured logs: only the store writes it, field by field.
func (t ConnectorToken) MarshalText() ([]byte, error) { return []byte(redactedToken), nil }

// TokenStore is the port that keeps the renewable token of a connector, named as in SecretStore and scoped to the same
// account. No error of it holds a token.
type TokenStore interface {
	// ReadToken gives the stored token, false when there is none that can be read.
	ReadToken(ctx context.Context, connector string) (ConnectorToken, bool, error)
	// WriteToken replaces the stored token.
	WriteToken(ctx context.Context, connector string, token ConnectorToken) error
	// RefuseToken records that the provider answered code to the renewal of token. It does something only when
	// IsFinalTokenRefusal(code) and when token is still the stored one. It tells no failure: the caller already has one.
	RefuseToken(ctx context.Context, connector string, token ConnectorToken, code string)
	// LockToken waits until no other process renews the token, and gives the function that ends the renewal. Whoever
	// holds the lock reads the token again before renewing it: the one before may have done it.
	LockToken(ctx context.Context, connector string) (release func(), err error)
}

// IsFinalTokenRefusal reports whether only the owner, by signing in again, gets out of this OAuth error
// (`coffre.REFUS_DEFINITIFS`).
func IsFinalTokenRefusal(code string) bool {
	return code == "invalid_grant" || code == "interaction_required"
}

// ShortScopes is the sorted short names of the scopes of a token: `Mail.Read` for
// `https://graph.microsoft.com/Mail.Read`.
func ShortScopes(scope string) []string {
	names := []string{}
	for _, name := range strings.Fields(scope) {
		names = append(names, name[strings.LastIndex(name, "/")+1:])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// TokenRefusalText says that the provider refused a connection since refusedAt, with the command that renews it
// (`coffre.texte_refus`); "" when refusedAt is empty or is no date. account is "" for the default account.
func TokenRefusalText(refusedAt, connector, account string, loc *time.Location, tr *Translator) string {
	if refusedAt == "" {
		return ""
	}
	at, err := ParseUTC(refusedAt)
	if err != nil {
		return ""
	}
	target := "--connector " + connector
	if account != "" {
		target = "--account " + account
	}
	return tr.M("msg.coffre.connection_refused", //nolint:misspell // locale key shared with Python
		StringParam("le", LocalISO(at, loc)), StringParam("cible", target)) //nolint:misspell // locale parameter name
}
