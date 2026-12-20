// Package gmessages implements the Google Messages connector adapter (`assistant/connecteurs/gmessages/`).
//
// The bridge (`bridges/gmessages`, `visum-gmessages-bridge`) runs beside Visum and serves a loopback REST API with a
// Bearer token. This package implements the core connector ports over the shared connectors.Client: no real dial, no
// disk write, strict secret redaction, and the pre-flight authorization on every write. Pairing is the CLI of the bridge
// host; it is not part of this adapter, nor is the history backfill.
package gmessages

import (
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// Public connector identity and text limits (`assistant/connecteurs/gmessages/connecteur.py`).
const (
	Name         = "gmessages"
	Label        = "Google Messages"
	RefPrefix    = "gm"
	MaxTextRunes = 4096
)

// Stored setting keys in the vault (`assistant/connecteurs/gmessages/auth.py`).
const (
	settingURL   = "GMESSAGES_URL"
	settingToken = "GMESSAGES_TOKEN"
	settingPhone = "GMESSAGES_PHONE"
	settingSend  = "ENVOI"
)

const redactedSettings = "gmessages.settings([redacted])"

type settings struct {
	baseURL            *url.URL
	baseURLText        string
	credential         connectors.Credential
	phone              string
	defaultCountryCode string
	directSend         bool
}

// String redacts every setting field so logs and formatted values never expose the URL, the phone or the token.
func (settings) String() string { return redactedSettings }

// GoString redacts every setting field under %#v formatting.
func (settings) GoString() string { return redactedSettings }

// Format redacts every setting field under all fmt verbs, including %+v and %#v.
func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

// MarshalText redacts every setting field in structured encoding.
func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

func loadSettings(env connectors.Environment) (settings, error) {
	raw, err := connectors.LoadSettings(env.Secrets, Name)
	if err != nil {
		return settings{}, err
	}
	normalized := make(map[string]string, raw.Len())
	for _, key := range raw.Names() {
		value, _ := raw.Get(key)
		normalized[strings.ToUpper(strings.TrimSpace(key))] = value
	}
	rawURL := strings.TrimSpace(normalized[settingURL])
	token := strings.TrimSpace(normalized[settingToken])
	var missing []string
	if rawURL == "" {
		missing = append(missing, settingURL)
	}
	if token == "" {
		missing = append(missing, settingToken)
	}
	if len(missing) > 0 {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: env.Translator.M("msg.gmessages.settings_missing",
				core.StringParam("cles", strings.Join(missing, ", "))),
		}
	}
	parsedURL, err := connectors.CheckURL(rawURL, env.Translator)
	if err != nil {
		return settings{}, err
	}
	defaultCode := ""
	if env.Config != nil {
		defaultCode, _ = env.Config.Value("general", "default_country_code")
	}
	defaultCode = strings.TrimSpace(defaultCode)
	phone, _ := core.TryNormalizePhoneNumber(normalized[settingPhone], nil, defaultCode)
	return settings{
		baseURL:            parsedURL,
		baseURLText:        strings.TrimRight(rawURL, "/"),
		credential:         connectors.BearerCredential(token),
		phone:              phone,
		defaultCountryCode: defaultCode,
		directSend:         strings.EqualFold(strings.TrimSpace(normalized[settingSend]), "direct"),
	}, nil
}

func (s settings) rights() core.ConnectorRights {
	scopes := []string{"gmessages:read"}
	if s.directSend {
		scopes = append(scopes, "gmessages:send")
	}
	return core.ConnectorRights{Valid: true, Scopes: scopes}
}

// ownerPhones are the numbers of the owner: the one of the settings first, then the SIM numbers the bridge told.
type ownerPhones struct {
	mu      sync.Mutex
	learned []string
}

func (o *ownerPhones) learn(phones []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, phone := range phones {
		if phone != "" && !slices.Contains(o.learned, phone) {
			o.learned = append(o.learned, phone)
		}
	}
}

func (o *ownerPhones) all(configured string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	if configured != "" {
		out = append(out, configured)
	}
	for _, phone := range o.learned {
		if !slices.Contains(out, phone) {
			out = append(out, phone)
		}
	}
	return out
}

func messagingID(phone string) string {
	if phone == "" {
		return ""
	}
	return RefPrefix + ":" + phone
}

func (c *Connector) ownerAccount() core.SourceAccount {
	phones := c.owner.all(c.settings.phone)
	account := core.SourceAccount{Phones: phones}
	for _, phone := range phones {
		account.MessagingIDs = append(account.MessagingIDs, messagingID(phone))
	}
	return account
}

// ownerMember is the owner as a member of a conversation, with their first known number.
func (c *Connector) ownerMember() (core.SourcePerson, bool) {
	phones := c.owner.all(c.settings.phone)
	if len(phones) == 0 {
		return core.SourcePerson{}, false
	}
	return core.SourcePerson{Phone: phones[0], MessagingID: messagingID(phones[0])}, true
}
