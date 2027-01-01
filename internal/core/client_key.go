// A key itself never reaches the store: only its SHA-256 hash is kept.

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

var (
	ErrClientKeyLabelEmpty   = errors.New("the label is empty")
	ErrClientKeyLabelTooLong = errors.New("the label is longer than 80 characters")
	ErrClientKeyLabelControl = errors.New("the label holds a control character")
)

// Longest label, in runes.
const clientKeyLabelMax = 80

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
	codeClientKeyRequired = "client_key_required"
	// Wrong and revoked keys give the same answer, so a caller never learns which.
	codeClientKeyInvalid = "client_key_invalid"
	clientKeyPrefix      = "vk_"
	// Characters of the public prefix, after clientKeyPrefix.
	clientKeyPrefixLen = 8
	// Bytes of entropy, read from crypto/rand.
	clientKeyBytes = 32
)

// The plain key is shown once to the owner and never stored; only its hash is.
func GenerateClientKey() (plain, prefix, hash string, err error) {
	raw := make([]byte, clientKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", "", err
	}
	plain = clientKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return plain, KeyPrefix(plain), HashClientKey(plain), nil
}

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

// Lowercase hex; the only form the store keeps.
func HashClientKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// Wrong and revoked keys answer alike, and the hashes are compared in constant time.
func VerifyClientKey(plain, storedHash, revokedAt string) error {
	if plain == "" {
		return &AppError{Code: codeClientKeyRequired, Reason: "no client key presented"}
	}
	if subtle.ConstantTimeCompare([]byte(HashClientKey(plain)), []byte(storedHash)) != 1 || revokedAt != "" {
		return invalidClientKey()
	}
	return nil
}

func invalidClientKey() *AppError {
	return &AppError{Code: codeClientKeyInvalid, Reason: "the client key matches no active key"}
}

func LocalizeKeyRefusal(err error, tr *Translator) error {
	var refused *AppError
	if tr == nil || !errors.As(err, &refused) {
		return err
	}
	switch refused.Code {
	case codeClientKeyRequired:
		refused.Reason = tr.T("msg.client_key.required")
	case codeClientKeyInvalid:
		refused.Reason = tr.T("msg.client_key.invalid")
	}
	return err
}

// Empty (stored NULL) with neither a key nor a socket uid, the default open mode.
// Never holds the key itself or its hash.
func AuditCaller(keyLabel, keyPrefix, peerUID string) string {
	switch {
	case keyLabel == "" && peerUID == "":
		return ""
	case keyLabel == "":
		return fmt.Sprintf("uid:%s", peerUID)
	case peerUID == "":
		return fmt.Sprintf("key:%s/%s", keyLabel, keyPrefix)
	default:
		return fmt.Sprintf("key:%s/%s uid:%s", keyLabel, keyPrefix, peerUID)
	}
}
