// A credential is redacted under every print, log and encoding: its one way out is the request header.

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

// The zero value sends none.
type Credential struct{ header string }

func BearerCredential(token string) Credential { return Credential{header: "Bearer " + token} }

func BasicCredential(user, password string) Credential {
	return Credential{header: "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))}
}

func (c Credential) apply(header http.Header) {
	if c.header != "" {
		header.Set(authorizationHeader, c.header)
	}
}

// Redacts under every verb: a Stringer alone would let %#v and %d through.
func (c Credential) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// String says whether there is a credential, never which one.
func (c Credential) String() string {
	if c.header == "" {
		return "Credential()"
	}
	return "Credential(" + redacted + ")"
}

func (c Credential) MarshalText() ([]byte, error) { return []byte(c.String()), nil }
