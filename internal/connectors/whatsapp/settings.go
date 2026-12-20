// Package whatsapp implements the WhatsApp (GOWA) connector adapter (`assistant/connecteurs/whatsapp/`).
//
// GOWA (`aldinokemal/go-whatsapp-web-multidevice`) runs beside Visum as an external HTTP REST bridge.
// This package implements the core connector ports over the shared connectors.Client: zero real network
// dials, zero disk writes, strict secret redaction, and pre-flight authorization enforcement on every write.
package whatsapp

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// Public connector identity and text limits matching `assistant/connecteurs/whatsapp/connecteur.py`.
const (
	Name         = "whatsapp"
	Label        = "WhatsApp (GOWA)"
	RefPrefix    = "wa"
	MaxTextRunes = 4096

	defaultAttachmentMaxBytes int64 = 25 << 20
)

// Stored setting keys in the vault (`assistant/connecteurs/whatsapp/auth.py`).
const (
	settingURL      = "WHATSAPP_URL"
	settingUser     = "WHATSAPP_USER"
	settingPassword = "WHATSAPP_PASSWORD"
	settingDevice   = "WHATSAPP_DEVICE"
	settingPhone    = "WHATSAPP_PHONE"
	settingSend     = "ENVOI"
)

const redactedSettings = "whatsapp.settings([redacted])"

type settings struct {
	baseURL            *url.URL
	baseURLText        string
	credential         connectors.Credential
	deviceID           string
	phone              string
	defaultCountryCode string
	directSend         bool
}

// String redacts every setting field so logs and formatted values never expose URLs, device IDs, or passwords.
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
	if rawURL == "" {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: env.Translator.M("msg.whatsapp.settings_missing",
				core.StringParam("cles", settingURL)),
		}
	}
	parsedURL, err := connectors.CheckURL(rawURL, env.Translator)
	if err != nil {
		return settings{}, err
	}
	user := strings.TrimSpace(normalized[settingUser])
	password := normalized[settingPassword]
	var cred connectors.Credential
	if user != "" || password != "" {
		cred = connectors.BasicCredential(user, password)
	}
	defaultCode := ""
	if env.Config != nil {
		defaultCode, _ = env.Config.Value("general", "default_country_code")
	}
	phone, _ := core.TryNormalizePhoneNumber(normalized[settingPhone], nil, defaultCode)
	directSend := strings.EqualFold(strings.TrimSpace(normalized[settingSend]), "direct")
	return settings{
		baseURL:            parsedURL,
		baseURLText:        strings.TrimRight(rawURL, "/"),
		credential:         cred,
		deviceID:           strings.TrimSpace(normalized[settingDevice]),
		phone:              phone,
		defaultCountryCode: strings.TrimSpace(defaultCode),
		directSend:         directSend,
	}, nil
}

func (s settings) ownerAccount() core.SourceAccount {
	if s.phone == "" {
		return core.SourceAccount{}
	}
	jid := strings.TrimPrefix(s.phone, "+") + "@s.whatsapp.net"
	mid := RefPrefix + ":" + jid
	return core.SourceAccount{
		Phones:       []string{s.phone},
		MessagingIDs: []string{mid},
	}
}

func (s settings) ownerMember() (core.SourcePerson, bool) {
	if s.phone == "" {
		return core.SourcePerson{}, false
	}
	jid := strings.TrimPrefix(s.phone, "+") + "@s.whatsapp.net"
	return core.SourcePerson{
		Phone:       s.phone,
		MessagingID: RefPrefix + ":" + jid,
	}, true
}

func (s settings) rights() core.ConnectorRights {
	scopes := []string{"whatsapp:read"}
	if s.directSend {
		scopes = append(scopes, "whatsapp:send")
	}
	return core.ConnectorRights{
		Valid:  true,
		Scopes: scopes,
	}
}
