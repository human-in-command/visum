// Passwords live only in core.SecretMap: no formatted struct or error leaks a credential.

package imap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name  = "imap"
	Label = "IMAP/SMTP"
)

// The server whose Authentication-Results decide DMARC (visum#870).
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

type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

type TLSConfigFunc func(host string) *tls.Config

type Option func(*adapterOptions)

type adapterOptions struct {
	dial      DialFunc
	tlsConfig TLSConfigFunc
	timeout   time.Duration
	stats     *callStats
}

func WithDialer(dial DialFunc) Option {
	return func(o *adapterOptions) {
		if dial != nil {
			o.dial = dial
		}
	}
}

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

const maxCACertBytes = 1 << 20

func loadCertPool(path, settingName string, tr *core.Translator) (*x509.CertPool, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, nil
	}
	f, err := os.Open(trimmed)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.T("msg.imap_auth.ca_cert_unreadable", core.StringParam("setting", settingName))}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxCACertBytes {
		return nil, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.T("msg.imap_auth.ca_cert_unreadable", core.StringParam("setting", settingName))}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCACertBytes+1))
	if err != nil || len(data) > maxCACertBytes {
		return nil, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.T("msg.imap_auth.ca_cert_unreadable", core.StringParam("setting", settingName))}
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.T("msg.imap_auth.ca_cert_invalid", core.StringParam("setting", settingName))}
	}
	return pool, nil
}

func loadCACerts(imapPath, smtpPath string, tr *core.Translator) (*x509.CertPool, *x509.CertPool, error) {
	imapRootCAs, err := loadCertPool(imapPath, "IMAP_CA_CERT", tr)
	if err != nil {
		return nil, nil, err
	}
	var smtpRootCAs *x509.CertPool
	if smtpPath == "" || smtpPath == imapPath {
		smtpRootCAs = imapRootCAs
	} else {
		smtpRootCAs, err = loadCertPool(smtpPath, "SMTP_CA_CERT", tr)
		if err != nil {
			return nil, nil, err
		}
	}
	return imapRootCAs, smtpRootCAs, nil
}

func resolveTLSConfig(host string, rootCAs *x509.CertPool, tlsFn TLSConfigFunc) *tls.Config {
	var cfg *tls.Config
	if tlsFn != nil {
		cfg = tlsFn(host)
	}
	if cfg == nil {
		cfg = defaultTLSConfig(host)
	} else {
		cfg = cfg.Clone()
	}
	if cfg.MinVersion < tls.VersionTLS12 {
		cfg.MinVersion = tls.VersionTLS12
	}
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	if rootCAs != nil && cfg.RootCAs == nil {
		cfg.RootCAs = rootCAs
	}
	return cfg
}

func defaultDialer(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: keepAliveInterval}
	return dialer.DialContext(ctx, network, address)
}

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Adapter{}).Capabilities(), tr)
}

func Open(env connectors.Environment) (core.ConnectorRead, error) {
	return NewFactory()(env)
}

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
	imapRootCAs *x509.CertPool
	smtpRootCAs *x509.CertPool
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
	get, err := loadSettingsReader(secrets, tr)
	if err != nil {
		return config{}, err
	}
	var cfg config
	imapPass, err := readIMAPServer(get, tr, &cfg)
	if err != nil {
		return config{}, err
	}
	smtpPass, err := readSMTPServer(get, tr, imapPass, &cfg)
	if err != nil {
		return config{}, err
	}
	if err := readFolders(get, &cfg); err != nil {
		return config{}, err
	}
	readMailOptions(get, &cfg)

	imapCACert := strings.TrimSpace(get("IMAP_CA_CERT"))
	smtpCACert := strings.TrimSpace(get("SMTP_CA_CERT"))

	cfg.imapRootCAs, cfg.smtpRootCAs, err = loadCACerts(imapCACert, smtpCACert, tr)
	if err != nil {
		return config{}, err
	}
	cfg.passSecrets = core.NewSecretMap(map[string]string{"IMAP_PASSWORD": imapPass, "SMTP_PASSWORD": smtpPass})
	return cfg, nil
}

func loadSettingsReader(secrets core.SecretStore, tr *core.Translator) (func(string) string, error) {
	raw, err := connectors.LoadSettings(secrets, Name)
	if err != nil {
		return nil, err
	}
	if raw.Len() == 0 {
		return nil, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.M("msg.imap_auth.env_file_missing")}
	}
	upperValues := make(map[string]string, raw.Len())
	for _, key := range raw.Names() {
		value, _ := raw.Get(key)
		upperValues[strings.ToUpper(strings.TrimSpace(key))] = value
	}
	normalized := core.NewSecretMap(upperValues)
	return func(key string) string {
		v, _ := normalized.Get(key)
		return v
	}, nil
}

func readIMAPServer(get func(string) string, tr *core.Translator, cfg *config) (string, error) {
	imapHost := strings.TrimSpace(get("IMAP_HOST"))
	imapUser := strings.TrimSpace(get("IMAP_USER"))
	imapPass := get("IMAP_PASSWORD")
	if imapHost == "" || imapUser == "" || imapPass == "" {
		return "", &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.M("msg.imap_auth.required_settings")}
	}

	imapTLS := parseTLSMode(get("IMAP_SSL"))
	defaultIMAPPort := 993
	if imapTLS == tlsModeStartTLS || imapTLS == tlsModePlain {
		defaultIMAPPort = 143
	}
	imapPort, err := parsePort(get("IMAP_PORT"), defaultIMAPPort, tr)
	if err != nil {
		return "", err
	}
	cfg.imapHost, cfg.imapPort, cfg.imapUser, cfg.imapTLS = imapHost, imapPort, imapUser, imapTLS
	return imapPass, nil
}

func readSMTPServer(get func(string) string, tr *core.Translator, imapPass string, cfg *config) (string, error) {
	smtpHost := strings.TrimSpace(get("SMTP_HOST"))
	if smtpHost == "" {
		smtpHost = cfg.imapHost
	}
	smtpUser := strings.TrimSpace(get("SMTP_USER"))
	if smtpUser == "" {
		smtpUser = cfg.imapUser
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
		return "", err
	}
	cfg.smtpHost, cfg.smtpPort, cfg.smtpUser, cfg.smtpTLS = smtpHost, smtpPort, smtpUser, smtpTLS
	return smtpPass, nil
}

func readFolders(get func(string) string, cfg *config) error {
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
			return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: "IMAP folder name contains control characters"}
		}
	}
	cfg.imapFolder, cfg.imapDrafts, cfg.imapSent = imapFolder, imapDrafts, imapSent
	return nil
}

func readMailOptions(get func(string) string, cfg *config) {
	fromEmail := strings.ToLower(strings.TrimSpace(get("FROM_EMAIL")))
	if fromEmail == "" {
		fromEmail = strings.ToLower(cfg.imapUser)
	}
	sendMode := strings.ToLower(strings.TrimSpace(get("ENVOI")))
	if sendMode == "" {
		sendMode = sendModeDraft
	}
	// Not validated: a value no header carries reads DMARC absent, which is the safe answer.
	// Empty: the first authentication result is read, whatever server wrote it.
	authServID := strings.ToLower(strings.TrimSpace(get(AuthServIDSetting)))
	cfg.fromEmail, cfg.sendMode, cfg.authServID = fromEmail, sendMode, authServID
}
