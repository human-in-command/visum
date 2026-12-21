// The client keys an agent presents to call Visum: the generation of a fresh key, the SHA-256 the store keeps, and the
// constant-time verification of a presented key against that hash. A key itself never reaches the store.

package core

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Refusals of a client-key label, told apart for the tests and the message the CLI shows.
var (
	ErrClientKeyLabelEmpty   = errors.New("the label is empty")
	ErrClientKeyLabelTooLong = errors.New("the label is longer than 80 characters")
	ErrClientKeyLabelControl = errors.New("the label holds a control character")
)

// clientKeyLabelMax is the longest label an owner may give a key, in runes.
const clientKeyLabelMax = 80

// ValidateClientKeyLabel reads the label an owner gives a new client key: trimmed, never empty,
// never longer than 80 runes, never holding a control character.
func ValidateClientKeyLabel(raw string) (string, error) {
	label := strings.TrimSpace(raw)
	switch {
	case label == "":
		return "", ErrClientKeyLabelEmpty
	case utf8.RuneCountInString(label) > clientKeyLabelMax:
		return "", ErrClientKeyLabelTooLong
	}
	for _, r := range label {
		if unicode.IsControl(r) {
			return "", ErrClientKeyLabelControl
		}
	}
	return label, nil
}

const (
	// codeClientKeyRequired answers a call that carries no client key.
	codeClientKeyRequired = "client_key_required"
	// codeClientKeyInvalid answers a key that matches no active one: wrong or revoked are the same answer.
	codeClientKeyInvalid = "client_key_invalid"
	// clientKeyPrefix starts every generated key; the owner recognises a key by the short prefix after it.
	clientKeyPrefix = "vk_"
	// clientKeyPrefixLen is the length of the public prefix of a key, the first characters after clientKeyPrefix.
	clientKeyPrefixLen = 8
	// clientKeyBytes is the entropy of a generated key, read from crypto/rand.
	clientKeyBytes = 32
)

// GenerateClientKey makes a fresh client key: 32 random bytes, base64url without padding, prefixed `vk_`. It returns
// the plain key (shown once to the owner), its short public prefix, and the SHA-256 hash the store keeps.
func GenerateClientKey() (plain, prefix, hash string, err error) {
	raw := make([]byte, clientKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", "", err
	}
	plain = clientKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return plain, KeyPrefix(plain), HashClientKey(plain), nil
}

// KeyPrefix is the short public prefix of a key, the characters the owner reads to recognise it.
func KeyPrefix(plain string) string {
	if len(plain) <= len(clientKeyPrefix) {
		return ""
	}
	rest := plain[len(clientKeyPrefix):]
	if len(rest) > clientKeyPrefixLen {
		rest = rest[:clientKeyPrefixLen]
	}
	return rest
}

// HashClientKey is the lowercase hex SHA-256 of a key, the only form the store keeps.
func HashClientKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// VerifyClientKey checks a presented key against the hash the store keeps and its revocation time. An empty key is
// `client_key_required`; a wrong key and a revoked one are both `client_key_invalid`, never telling which. The
// comparison of the hashes runs in constant time.
func VerifyClientKey(plain, storedHash, revokedAt string) error {
	if plain == "" {
		return &AppError{Code: codeClientKeyRequired, Reason: "no client key presented"}
	}
	if subtle.ConstantTimeCompare([]byte(HashClientKey(plain)), []byte(storedHash)) != 1 || revokedAt != "" {
		return &AppError{Code: codeClientKeyInvalid, Reason: "the client key matches no active key"}
	}
	return nil
}

// AuditActor is the actor the write audit (`historique.par`) records: the base actor, tagged with the
// label and public prefix of the client key that authenticated the call and, through the Visum
// socket, the uid of the calling process. With neither — the default local open mode — it returns
// the base actor unchanged. It never holds the key itself or its hash.
func AuditActor(baseActor, keyLabel, keyPrefix, peerUID string) string {
	switch {
	case keyLabel == "" && peerUID == "":
		return baseActor
	case keyLabel == "":
		return fmt.Sprintf("%s [uid:%s]", baseActor, peerUID)
	case peerUID == "":
		return fmt.Sprintf("%s [key:%s/%s]", baseActor, keyLabel, keyPrefix)
	default:
		return fmt.Sprintf("%s [key:%s/%s uid:%s]", baseActor, keyLabel, keyPrefix, peerUID)
	}
}
