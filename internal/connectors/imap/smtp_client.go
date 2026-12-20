// SMTP delivery client over the Go standard library (net/smtp, crypto/tls, net/textproto).
// Enforces certificate verification on TLS/STARTTLS, refuses plaintext fallback when STARTTLS is requested,
// distinguishes pre-DATA recipient rejections (certain) from failures during/after DATA (uncertain), and
// never exposes credentials in errors.

package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type boundedConn struct {
	net.Conn
	ctx     context.Context
	timeout time.Duration
}

func (b *boundedConn) deadline(now time.Time) time.Time {
	d := now.Add(b.timeout)
	if ctxDeadline, ok := b.ctx.Deadline(); ok && (b.timeout <= 0 || ctxDeadline.Before(d)) {
		return ctxDeadline
	}
	return d
}

func (b *boundedConn) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if b.timeout > 0 {
		_ = b.SetReadDeadline(b.deadline(time.Now()))
	} else if d, ok := b.ctx.Deadline(); ok {
		_ = b.SetReadDeadline(d)
	}
	return b.Conn.Read(p)
}

func (b *boundedConn) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if b.timeout > 0 {
		_ = b.SetWriteDeadline(b.deadline(time.Now()))
	} else if d, ok := b.ctx.Deadline(); ok {
		_ = b.SetWriteDeadline(d)
	}
	return b.Conn.Write(p)
}

type loginAuth struct {
	user     string
	password string
}

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalHost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", []byte(a.user), nil
}

func (a loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
		case "username:":
			return []byte(a.user), nil
		case "password:":
			return []byte(a.password), nil
		}
	}
	return nil, nil
}

func isLocalHost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

func openSMTP(ctx context.Context, cfg config, opts adapterOptions, tr *core.Translator) (*smtp.Client, func(), error) {
	opts.stats.countSMTP()
	rawConn, err := opts.dial(ctx, "tcp", net.JoinHostPort(cfg.smtpHost, strconv.Itoa(cfg.smtpPort)))
	if err != nil {
		return nil, func() {}, classifyNetworkError(ctx, err, false)
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	cleanup := func() {
		stopCancel()
		_ = rawConn.Close()
	}
	var conn net.Conn = &boundedConn{Conn: rawConn, ctx: ctx, timeout: opts.timeout}
	if cfg.smtpTLS == tlsModeImplicit {
		tlsConn, tlsErr := upgradeTLS(ctx, conn, cfg.smtpHost, opts.timeout, opts.tlsConfig)
		if tlsErr != nil {
			cleanup()
			return nil, func() {}, tlsErr
		}
		conn = tlsConn
	}
	client, err := smtp.NewClient(conn, cfg.smtpHost)
	if err != nil {
		cleanup()
		return nil, func() {}, classifyNetworkError(ctx, err, false)
	}
	if cfg.smtpTLS == tlsModeStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			_ = client.Close()
			stopCancel()
			return nil, func() {}, &core.ConnectorError{Code: core.CodeExternal, Reason: "SMTP server does not support STARTTLS"}
		}
		tlsCfg := opts.tlsConfig(cfg.smtpHost)
		if tlsCfg == nil {
			tlsCfg = defaultTLSConfig(cfg.smtpHost)
		} else {
			tlsCfg = tlsCfg.Clone()
			if tlsCfg.MinVersion == 0 {
				tlsCfg.MinVersion = tls.VersionTLS12
			}
			if tlsCfg.ServerName == "" {
				tlsCfg.ServerName = cfg.smtpHost
			}
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			stopCancel()
			return nil, func() {}, classifyNetworkError(ctx, err, false)
		}
	}
	if authErr := authenticateSMTP(ctx, client, cfg, tr); authErr != nil {
		_ = client.Close()
		stopCancel()
		return nil, func() {}, authErr
	}
	return client, func() {
		stopCancel()
		_ = client.Close()
	}, nil
}

func authenticateSMTP(ctx context.Context, client *smtp.Client, cfg config, tr *core.Translator) error {
	ok, mechanisms := client.Extension("AUTH")
	if !ok {
		return &core.ConnectorError{Code: core.CodeExternal, Reason: "SMTP server does not support AUTH"}
	}
	var auth smtp.Auth
	upper := strings.ToUpper(mechanisms)
	switch {
	case strings.Contains(upper, "PLAIN"):
		auth = smtp.PlainAuth("", cfg.smtpUser, cfg.smtpPassword(), cfg.smtpHost)
	case strings.Contains(upper, "LOGIN"):
		auth = loginAuth{user: cfg.smtpUser, password: cfg.smtpPassword()}
	default:
		auth = smtp.PlainAuth("", cfg.smtpUser, cfg.smtpPassword(), cfg.smtpHost)
	}
	if err := client.Auth(auth); err != nil {
		var tpErr *textproto.Error
		if errors.As(err, &tpErr) && tpErr.Code >= 500 && tpErr.Code < 600 {
			return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.M("msg.imap_auth.required_settings")}
		}
		return classifyNetworkError(ctx, err, false)
	}
	return nil
}

// sendSMTP delivers a Bcc-stripped RFC-5322 payload over SMTP. Refusal of all recipients before DATA is a certain
// failure; any error once DATA payload transmission starts is reported as CodeWriteUncertain.
func sendSMTP(ctx context.Context, cfg config, opts adapterOptions, tr *core.Translator, from string, envelope []string, payload []byte) ([]string, error) {
	client, cleanup, err := openSMTP(ctx, cfg, opts, tr)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	if err := client.Mail(from); err != nil {
		return nil, classifySMTPPreDataError(ctx, err)
	}
	accepted := 0
	var refused []string
	for _, rcpt := range envelope {
		if rcptErr := client.Rcpt(rcpt); rcptErr != nil {
			var tpErr *textproto.Error
			if errors.As(rcptErr, &tpErr) {
				refused = append(refused, rcpt)
				continue
			}
			return nil, classifyNetworkError(ctx, rcptErr, false)
		}
		accepted++
	}
	if accepted == 0 {
		slices.Sort(refused)
		return refused, &core.ConnectorError{
			Code: core.CodeExternal,
			Reason: tr.T("msg.imap_connecteur.smtp_recipients_refused", //nolint:misspell // catalogue key shared with Python
				core.StringParam("addresses", strings.Join(refused, ", "))),
		}
	}

	writer, err := client.Data()
	if err != nil {
		return nil, classifySMTPPreDataError(ctx, err)
	}
	if _, err := writer.Write(payload); err != nil {
		return nil, uncertainSMTPError(err, tr)
	}
	if err := writer.Close(); err != nil {
		return nil, uncertainSMTPError(err, tr)
	}
	_ = client.Quit()
	slices.Sort(refused)
	return refused, nil
}

func classifySMTPPreDataError(ctx context.Context, err error) error {
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		return &core.ConnectorError{
			Code:       core.CodeExternal,
			RemoteCode: strings.TrimSpace(tpErr.Msg),
			Reason:     "SMTP command refused",
		}
	}
	return classifyNetworkError(ctx, err, false)
}

func uncertainSMTPError(err error, tr *core.Translator) error {
	typeName := fmtErrorType(err)
	return &core.ConnectorError{
		Code:   core.CodeWriteUncertain,
		Reason: tr.T("msg.imap_connecteur.smtp_uncertain", core.StringParam("type", typeName)), //nolint:misspell // catalogue key shared with Python
	}
}

func fmtErrorType(err error) string {
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		return "SMTPDataError"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "TimeoutError"
	}
	return "SMTPServerDisconnected"
}
