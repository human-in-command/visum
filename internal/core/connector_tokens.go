// A token may be replaced while a command runs, by this process or another: it has its own port.

package core

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

const TokenRenewalMargin = 120 * time.Second

const redactedToken = "ConnectorToken(" + redactedValue + ")"

// Access and Refresh are secrets: printed, logged or encoded, the whole value is redacted.
// fmt does not reach the methods of an unexported field: a struct that keeps one redacts itself.
type ConnectorToken struct {
	Access    string
	Refresh   string    // "" when the provider gave none: the owner signs in again at the end of Access
	ExpiresAt time.Time // the end of Access, zero when it is not known
	Scope     string    // the scopes granted, as the provider wrote them
	RefusedAt string    // UTC ISO, set when the provider refused for good to renew it; a new token never carries it
}

// An unknown end counts as expired.
func (t ConnectorToken) Expired(now time.Time) bool {
	return t.ExpiresAt.IsZero() || !now.Before(t.ExpiresAt.Add(-TokenRenewalMargin))
}

func (t ConnectorToken) Usable(now time.Time) bool { return t.Access != "" && !t.Expired(now) }

func (t ConnectorToken) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedToken) }

func (t ConnectorToken) String() string { return redactedToken }

func (t ConnectorToken) GoString() string { return redactedToken }

// Only the store writes the token, field by field: JSON and structured logs get the redaction.
func (t ConnectorToken) MarshalText() ([]byte, error) { return []byte(redactedToken), nil }

// No error of it holds a token.
type TokenStore interface {
	// False when there is none that can be read.
	ReadToken(ctx context.Context, connector string) (ConnectorToken, bool, error)
	WriteToken(ctx context.Context, connector string, token ConnectorToken) error
	// Does something only when IsFinalTokenRefusal(code) and token is still the stored one; it returns no failure.
	RefuseToken(ctx context.Context, connector string, token ConnectorToken, code string)
	// Whoever holds the lock reads the token again before renewing it: the one before may have done it.
	LockToken(ctx context.Context, connector string) (release func(), err error)
}

func IsFinalTokenRefusal(code string) bool {
	return code == "invalid_grant" || code == "interaction_required"
}

func ShortScopes(scope string) []string {
	names := []string{}
	for _, name := range strings.Fields(scope) {
		names = append(names, name[strings.LastIndex(name, "/")+1:])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// "" when refusedAt is empty or not a date; account "" for the default account.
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
