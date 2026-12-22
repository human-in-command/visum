// Configuration, secret loading, TLS options, and registry wiring for the IMAP/SMTP connector.
// Passwords live solely inside core.SecretMap so no formatted struct or error ever leaks a credential.

package imap

import (
	"context"
	"crypto/tls"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// Name and Label identify this connector in the registry and user-facing messages.
const (
	Name  = "imap"
	Label = "IMAP/SMTP"
)

// AuthServIDSetting is the IMAP setting naming the authserv-id of the owner's provider (visum#870): the server
// whose Authentication-Results decide DMARC. Read by the connector and by `health`.
const AuthServIDSetting = "IMAP_AUTHSERV_ID"

const (
	sendModeDraft  = "brouillon" //nolint:misspell // stored setting value shared with Python
	sendModeDirect = "direct"

	defaultNetworkTimeout = 30 * time.Second
	connectTimeout        = 10 * time.Second
	handshakeTimeout      = 10 * time.Second
	keepAliveInterval     = 30 * time.Second
)

type tlsMode int

const (
	tlsModeImplicit tlsMode = iota
	tlsModeStartTLS
	tlsModePlain
)

// DialFunc opens a network connection to an IMAP or SMTP endpoint.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// TLSConfigFunc returns the TLS configuration for a target host.
type TLSConfigFunc func(host string) *tls.Config

// Option customizes an Adapter at construction (primarily for offline test doubles).
type Option func(*adapterOptions)

type adapterOptions struct {
	dial      DialFunc
	tlsConfig TLSConfigFunc
	timeout   time.Duration
	stats     *callStats // the opening counts of the adapter, shared by its copies of the options
}

// WithDialer injects a custom connection dialer (for in-memory servers in tests).
func WithDialer(dial DialFunc) Option {
	return func(o *adapterOptions) {
		if dial != nil {
			o.dial = dial
		}
	}
}

// WithTLSConfig injects a custom TLS configuration builder (for synthetic CAs in tests).
func WithTLSConfig(fn TLSConfigFunc) Option {
	return func(o *adapterOptions) {
		if fn != nil {
			o.tlsConfig = fn
		}
	}
}

// WithTimeout bounds each network exchange (zero keeps the default).
func WithTimeout(timeout time.Duration) Option {
	return func(o *adapterOptions) {
		if timeout > 0 {
			o.timeout = timeout
		}
	}
}

func defaultTLSConfig(host string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
	}
}

func defaultDialer(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: keepAliveInterval}
	return dialer.DialContext(ctx, network, address)
}

// Register adds the IMAP/SMTP adapter to a connector registry.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Adapter{}).Capabilities(), tr)
}

// Open constructs an IMAP/SMTP connector in the given environment without dialing the network.
func Open(env connectors.Environment) (core.ConnectorRead, error) {
	return NewFactory()(env)
}

// NewFactory returns a connector factory configured with the provided options.
func NewFactory(opts ...Option) connectors.Factory {
	cfgOpts := adapterOptions{
		dial:      defaultDialer,
		tlsConfig: defaultTLSConfig,
		timeout:   defaultNetworkTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfgOpts)
		}
	}
	return func(env connectors.Environment) (core.ConnectorRead, error) {
		cfg, err := loadConfig(env.Secrets, env.Translator)
		if err != nil {
			return nil, err
		}
		clock := env.Clock
		if clock == nil {
			clock = systemClock{}
		}
		opened := cfgOpts
		opened.stats = &callStats{}
		return &Adapter{
			secrets: env.Secrets,
			clock:   clock,
			tr:      env.Translator,
			cfg:     cfg,
			opts:    opened,
		}, nil
	}
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type config struct {
	imapHost    string
	imapPort    int
	imapUser    string
	imapTLS     tlsMode
	imapFolder  string
	imapDrafts  string
	imapSent    string
	smtpHost    string
	smtpPort    int
	smtpUser    string
	smtpTLS     tlsMode
	fromEmail   string
	sendMode    string
	authServID  string // the authserv-id of the owner's provider (IMAP_AUTHSERV_ID), "" when none is named
	passSecrets core.SecretMap
}

func (c config) imapPassword() string {
	v, _ := c.passSecrets.Get("IMAP_PASSWORD")
	return v
}

func (c config) smtpPassword() string {
	v, _ := c.passSecrets.Get("SMTP_PASSWORD")
	return v
}

func parseTLSMode(raw string) tlsMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "starttls":
		return tlsModeStartTLS
	case "0", "false", "non", "off":
		return tlsModePlain
	default:
		return tlsModeImplicit
	}
}

func parsePort(raw string, fallback int, tr *core.Translator) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback, nil
	}
	port, err := strconv.Atoi(trimmed)
	if err != nil || port < 1 || port > 65535 {
		return 0, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.T("msg.imap_auth.invalid_port")}
	}
	return port, nil
}

func loadConfig(secrets core.SecretStore, tr *core.Translator) (config, error) {
	raw, err := connectors.LoadSettings(secrets, Name)
	if err != nil {
		return config{}, err
	}
	if raw.Len() == 0 {
		return config{}, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.M("msg.imap_auth.env_file_missing")}
	}
	upperValues := make(map[string]string, raw.Len())
	for _, key := range raw.Names() {
		value, _ := raw.Get(key)
		upperValues[strings.ToUpper(strings.TrimSpace(key))] = value
	}
	normalized := core.NewSecretMap(upperValues)
	get := func(key string) string {
		v, _ := normalized.Get(key)
		return v
	}

	imapHost := strings.TrimSpace(get("IMAP_HOST"))
	imapUser := strings.TrimSpace(get("IMAP_USER"))
	imapPass := get("IMAP_PASSWORD")
	if imapHost == "" || imapUser == "" || imapPass == "" {
		return config{}, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.M("msg.imap_auth.required_settings")}
	}

	imapTLS := parseTLSMode(get("IMAP_SSL"))
	defaultIMAPPort := 993
	if imapTLS == tlsModeStartTLS || imapTLS == tlsModePlain {
		defaultIMAPPort = 143
	}
	imapPort, err := parsePort(get("IMAP_PORT"), defaultIMAPPort, tr)
	if err != nil {
		return config{}, err
	}

	smtpHost := strings.TrimSpace(get("SMTP_HOST"))
	if smtpHost == "" {
		smtpHost = imapHost
	}
	smtpUser := strings.TrimSpace(get("SMTP_USER"))
	if smtpUser == "" {
		smtpUser = imapUser
	}
	smtpPass := get("SMTP_PASSWORD")
	if smtpPass == "" {
		smtpPass = imapPass
	}
	smtpTLS := parseTLSMode(get("SMTP_SSL"))
	defaultSMTPPort := 465
	if smtpTLS == tlsModeStartTLS {
		defaultSMTPPort = 587
	}
	smtpPort, err := parsePort(get("SMTP_PORT"), defaultSMTPPort, tr)
	if err != nil {
		return config{}, err
	}

	imapFolder := strings.TrimSpace(get("IMAP_FOLDER"))
	if imapFolder == "" {
		imapFolder = "INBOX"
	}
	imapDrafts := strings.TrimSpace(get("IMAP_DRAFTS_FOLDER"))
	if imapDrafts == "" {
		imapDrafts = "Drafts"
	}
	imapSent := strings.TrimSpace(get("IMAP_SENT_FOLDER"))
	for _, folder := range []string{imapFolder, imapDrafts, imapSent} {
		if folder != "" && !isSafeFolder(folder) {
			return config{}, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: "IMAP folder name contains control characters"}
		}
	}
	fromEmail := strings.ToLower(strings.TrimSpace(get("FROM_EMAIL")))
	if fromEmail == "" {
		fromEmail = strings.ToLower(imapUser)
	}
	sendMode := strings.ToLower(strings.TrimSpace(get("ENVOI")))
	if sendMode == "" {
		sendMode = sendModeDraft
	}
	// Not validated: a value no header carries reads DMARC absent, which is the safe answer.
	authServID := strings.ToLower(strings.TrimSpace(get(AuthServIDSetting)))

	return config{
		imapHost:    imapHost,
		imapPort:    imapPort,
		imapUser:    imapUser,
		imapTLS:     imapTLS,
		imapFolder:  imapFolder,
		imapDrafts:  imapDrafts,
		imapSent:    imapSent,
		smtpHost:    smtpHost,
		smtpPort:    smtpPort,
		smtpUser:    smtpUser,
		smtpTLS:     smtpTLS,
		fromEmail:   fromEmail,
		sendMode:    sendMode,
		authServID:  authServID,
		passSecrets: core.NewSecretMap(map[string]string{"IMAP_PASSWORD": imapPass, "SMTP_PASSWORD": smtpPass}),
	}, nil
}
