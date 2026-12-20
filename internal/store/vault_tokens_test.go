// Unit tests of the token port over the vault: the stored fields are those Python writes and reads
// (`jeton_depuis_reponse` of its auth modules), in both directions. No database is opened.
//
//nolint:misspell // the secret fields shared with Python are French, byte for byte
package store

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// pythonToken is a row as `coffre.serialiser` writes it.
const pythonToken = `{"access_token": "ACCES-SECRET", "expires_at": 1768469400.25, ` +
	`"refresh_token": "REFRESH-SECRET", "scope": "Mail.Read offline_access"}`

func TestTokenFromThePythonRow(t *testing.T) {
	got := tokenFromSecret(deserializeSecret(pythonToken))
	want := core.ConnectorToken{Access: "ACCES-SECRET", Refresh: "REFRESH-SECRET", Scope: "Mail.Read offline_access",
		ExpiresAt: time.Date(2026, time.January, 15, 9, 30, 0, 250_000_000, time.UTC)}
	if !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Errorf("the expiry is %s, want %s", got.ExpiresAt, want.ExpiresAt)
	}
	got.ExpiresAt = want.ExpiresAt
	if got != want {
		t.Error("a field is not read as it was written")
	}
}

func TestTokenRowIsTheOnePythonWrites(t *testing.T) {
	text, err := serializeSecret(secretFromToken(tokenFromSecret(deserializeSecret(pythonToken))))
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if json.Unmarshal([]byte(text), &got) != nil || json.Unmarshal([]byte(pythonToken), &want) != nil {
		t.Fatal("a row is not JSON")
	}
	if !maps.Equal(got, want) {
		t.Errorf("the row does not come back as it was; its fields are %v", slices.Sorted(maps.Keys(got)))
	}
}

func TestTokenRowWithoutARefreshToken(t *testing.T) {
	row := secretFromToken(core.ConnectorToken{Access: "ACCES-SECRET"})
	if value, present := row["refresh_token"]; !present || value != nil {
		t.Error("Python writes a missing refresh token as a null")
	}
	if _, present := row["refuse_le"]; present {
		t.Error("a token that was not refused carries a refusal")
	}
	if token := tokenFromSecret(row); token.Refresh != "" || !token.ExpiresAt.IsZero() {
		t.Error("an absent field is read as a value")
	}
}

func TestTokenRowKeepsARefusal(t *testing.T) {
	stored := deserializeSecret(pythonToken)
	stored["refuse_le"] = "2026-01-15T09:30:00Z"
	token := tokenFromSecret(stored)
	if token.RefusedAt != "2026-01-15T09:30:00Z" || secretFromToken(token)["refuse_le"] != token.RefusedAt {
		t.Error("the refusal is lost")
	}
}

func TestTokenRowOfAnotherShapeIsNeverTrusted(t *testing.T) {
	for name, row := range map[string]string{
		"an expiry that is a text": `{"access_token":"ACCES-SECRET","expires_at":"soon"}`,
		"an expiry out of range":   `{"access_token":"ACCES-SECRET","expires_at":1e300}`,
		"a negative expiry":        `{"access_token":"ACCES-SECRET","expires_at":-1}`,
		"no expiry":                `{"access_token":"ACCES-SECRET"}`,
	} {
		if token := tokenFromSecret(deserializeSecret(row)); !token.ExpiresAt.IsZero() || !token.Expired(time.Now()) {
			t.Errorf("%s: the token is not told expired", name)
		}
	}
}

func TestTokenLockFileIsTheOnePythonTakes(t *testing.T) {
	folder := filepath.Join("data", "visum")
	base := filepath.Join(folder, "visum.db")
	for name, c := range map[string]struct{ base, provider, account, want string }{
		"a database in memory": {"", "m365", "perso", ""},
		"the default account":  {base, "m365", "", filepath.Join(folder, "jeton-m365.lock")},
		"a named account":      {base, "gmail", "perso", filepath.Join(folder, "jeton-gmail-perso.lock")},
	} {
		if got := tokenLockPath(c.base, c.provider, c.account); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
