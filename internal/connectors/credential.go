// The credential of a request. It is a type of its own so that a token has one way out, the header of the request that
// leaves: printed, logged or encoded, a credential is always redacted.

package connectors

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
)

const (
	authorizationHeader = "Authorization"
	redacted            = "[redacted]"
)

// Credential is the value of the Authorization header. The zero value sends none.
type Credential struct{ header string }

// BearerCredential is an access token.
func BearerCredential(token string) Credential { return Credential{header: "Bearer " + token} }

// BasicCredential is a user and a password.
func BasicCredential(user, password string) Credential {
	return Credential{header: "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))}
}

func (c Credential) apply(header http.Header) {
	if c.header != "" {
		header.Set(authorizationHeader, c.header)
	}
}

// Format redacts the credential under every verb, %#v and %d included, where a Stringer alone would let it through.
func (c Credential) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// String says whether there is a credential, never which one.
func (c Credential) String() string {
	if c.header == "" {
		return "Credential()"
	}
	return "Credential(" + redacted + ")"
}

// MarshalText redacts the credential in JSON and in structured logs.
func (c Credential) MarshalText() ([]byte, error) { return []byte(c.String()), nil }
