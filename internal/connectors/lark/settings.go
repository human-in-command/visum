// Settings for Lark (Feishu) live in core.SecretStore only: nothing here reads environment variables or files.
package lark

import (
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name         = "lark"
	Label        = "Lark (Feishu)"
	RefPrefix    = "lk"
	MaxTextRunes = 4096

	defaultAttachmentMaxBytes int64 = 25 << 20
	defaultRedirectURI              = "http://127.0.0.1:8789/callback"

	larkAPIBase   = "https://open.larksuite.com"
	larkAPIHost   = "open.larksuite.com"
	larkAuthBase  = "https://accounts.larksuite.com"
	feishuAPIBase = "https://open.feishu.cn"
	feishuAPIHost = "open.feishu.cn"
	feishuAuth    = "https://accounts.feishu.cn"
)

const (
	settingClientID     = "CLIENT_ID"
	settingClientSecret = "CLIENT_SECRET"
	settingDomain       = "LARK_DOMAIN"
	settingRedirectURI  = "LARK_REDIRECT_URI"
	settingSendMode     = "ENVOI"
	directSendValue     = "direct"
)

const redactedSettings = "lark.settings([redacted])"

type settings struct {
	clientID           string
	clientSecret       string
	apiBase            string
	apiHost            string
	authBase           string
	redirectURI        string
	redirectListenAddr string
	redirectPath       string
	directSend         bool
}

func (settings) String() string { return redactedSettings }

func (settings) GoString() string { return redactedSettings }

func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

func loadSettings(env connectors.Environment) (settings, error) {
	stored, err := connectors.LoadSettings(env.Secrets, Name)
	if err != nil {
		return settings{}, err
	}
	normalized := make(map[string]string, stored.Len())
	for _, key := range stored.Names() {
		value, _ := stored.Get(key)
		normalized[strings.ToUpper(strings.TrimSpace(key))] = value
	}
	tr := env.Translator

	clientID := strings.TrimSpace(normalized[settingClientID])
	clientSecret := strings.TrimSpace(normalized[settingClientSecret])
	missing := []string{}
	if clientID == "" {
		missing = append(missing, settingClientID)
	}
	if clientSecret == "" {
		missing = append(missing, settingClientSecret)
	}
	if len(missing) > 0 {
		return settings{}, authFailure(tr.M("msg.lark.settings_missing",
			core.StringParam("keys", strings.Join(missing, ", "))))
	}

	apiBase, apiHost, authBase, ok := resolveDomain(normalized[settingDomain])
	if !ok {
		return settings{}, authFailure(tr.M("msg.lark.invalid_domain"))
	}

	rawRedirect := strings.TrimSpace(normalized[settingRedirectURI])
	if rawRedirect == "" {
		rawRedirect = defaultRedirectURI
	}
	redirectURI, listenAddr, redirectPath, ok := validateLoopbackRedirectURI(rawRedirect)
	if !ok {
		return settings{}, authFailure(tr.M("msg.lark.invalid_redirect_uri"))
	}

	directSend := strings.EqualFold(strings.TrimSpace(normalized[settingSendMode]), directSendValue)
	return settings{
		clientID:           clientID,
		clientSecret:       clientSecret,
		apiBase:            apiBase,
		apiHost:            apiHost,
		authBase:           authBase,
		redirectURI:        redirectURI,
		redirectListenAddr: listenAddr,
		redirectPath:       redirectPath,
		directSend:         directSend,
	}, nil
}

func resolveDomain(raw string) (apiBase, apiHost, authBase string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "lark":
		return larkAPIBase, larkAPIHost, larkAuthBase, true
	case "feishu":
		return feishuAPIBase, feishuAPIHost, feishuAuth, true
	default:
		return "", "", "", false
	}
}

func validateLoopbackRedirectURI(raw string) (normalized, listenAddr, path string, ok bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "127.0.0.1" && host != "localhost" {
		return "", "", "", false
	}
	portText := parsed.Port()
	if portText == "" {
		return "", "", "", false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", "", "", false
	}
	if parsed.Path == "" || !strings.HasPrefix(parsed.Path, "/") || strings.Contains(parsed.Path, "..") {
		return "", "", "", false
	}
	return parsed.String(), host + ":" + portText, parsed.Path, true
}

func authFailure(reason string) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: reason}
}
