// Package smsgateway implements the Android SMS Gateway connector adapter (`assistant/connecteurs/sms_gateway/`).
//
// The self-hosted gateway (`capcom6/android-sms-gateway`) exposes a loopback/HTTPS REST API with HTTP Basic
// authentication. This package implements the core connector ports over the shared connectors.Client: zero real
// network dials, zero disk writes, strict secret redaction, and pre-flight authorization on every write.
package smsgateway

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// Public connector identity and text limits (`assistant/connecteurs/sms_gateway/connecteur.py`).
const (
	Name         = "sms_gateway"
	Label        = "SMS gateway"
	RefPrefix    = "sms"
	MaxTextRunes = 1600
)

// Stored setting keys in the vault (`assistant/connecteurs/sms_gateway/auth.py`).
const (
	settingURL      = "SMS_GATEWAY_URL"
	settingUser     = "SMS_GATEWAY_USER"
	settingPassword = "SMS_GATEWAY_PASSWORD"
	settingPhone    = "SMS_GATEWAY_PHONE"
	settingSend     = "ENVOI"
)

const redactedSettings = "sms_gateway.settings([redacted])"

type settings struct {
	baseURL            *url.URL
	baseURLText        string
	credential         connectors.Credential
	phone              string
	defaultCountryCode string
	directSend         bool
}

// String redacts every setting field so logs and formatted values never expose the URL, the phone, the user or the password.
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
	user := strings.TrimSpace(normalized[settingUser])
	password := normalized[settingPassword]
	var missing []string
	if rawURL == "" {
		missing = append(missing, settingURL)
	}
	if user == "" {
		missing = append(missing, settingUser)
	}
	if strings.TrimSpace(password) == "" {
		missing = append(missing, settingPassword)
	}
	if len(missing) > 0 {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: env.Translator.M("msg.sms_gateway.settings_missing",
				core.StringParam("cles", strings.Join(missing, ", "))), //nolint:misspell // locale parameter name shared with Python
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
		credential:         connectors.BasicCredential(user, password),
		phone:              phone,
		defaultCountryCode: defaultCode,
		directSend:         strings.EqualFold(strings.TrimSpace(normalized[settingSend]), "direct"),
	}, nil
}

func (s settings) rights() core.ConnectorRights {
	scopes := []string{"sms:read"}
	if s.directSend {
		scopes = append(scopes, "sms:send")
	}
	return core.ConnectorRights{Valid: true, Scopes: scopes}
}

func (s settings) ownerAccount() core.SourceAccount {
	if s.phone == "" {
		return core.SourceAccount{}
	}
	return core.SourceAccount{
		Phones:       []string{s.phone},
		MessagingIDs: []string{RefPrefix + ":" + s.phone},
	}
}
