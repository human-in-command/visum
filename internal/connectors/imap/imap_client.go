// Minimal RFC-3501 IMAP4rev1 client over the Go standard library (net, crypto/tls, bufio).
// Supports implicit TLS, STARTTLS (refusing plaintext fallback), and plain connections with strict
// certificate verification, bounded deadlines, and zero secret leakage in errors.

package imap

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const maxIMAPLiteralBytes = 25 << 20

type imapClient struct {
	conn        net.Conn
	r           *bufio.Reader
	tagSeq      int
	timeout     time.Duration
	uidValidity string
	stopCancel  func() bool
}

type imapArg struct {
	raw   string
	value string
	isRaw bool
}

func rawArg(s string) imapArg    { return imapArg{raw: s, isRaw: true} }
func stringArg(s string) imapArg { return imapArg{value: s} }

func (c *imapClient) close() {
	if c == nil {
		return
	}
	if c.stopCancel != nil {
		c.stopCancel()
	}
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

func (c *imapClient) setDeadline() {
	if c.conn != nil && c.timeout > 0 {
		_ = c.conn.SetDeadline(time.Now().Add(c.timeout))
	}
}

func (c *imapClient) nextTag() string {
	c.tagSeq++
	return fmt.Sprintf("A%04d", c.tagSeq)
}

func dialAndWrapTLS(ctx context.Context, host string, port int, mode tlsMode, timeout time.Duration, dial DialFunc, tlsFn TLSConfigFunc) (net.Conn, bool, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, false, classifyNetworkError(ctx, err, false)
	}
	if mode != tlsModeImplicit {
		return conn, false, nil
	}
	tlsConn, err := upgradeTLS(ctx, conn, host, timeout, tlsFn)
	if err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	return tlsConn, true, nil
}

func upgradeTLS(ctx context.Context, conn net.Conn, host string, timeout time.Duration, tlsFn TLSConfigFunc) (*tls.Conn, error) {
	cfg := tlsFn(host)
	if cfg == nil {
		cfg = defaultTLSConfig(host)
	} else {
		cfg = cfg.Clone()
		if cfg.MinVersion == 0 {
			cfg.MinVersion = tls.VersionTLS12
		}
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}
	}
	hsLimit := handshakeTimeout
	if timeout > 0 && timeout < hsLimit {
		hsLimit = timeout
	}
	hsCtx, cancel := context.WithTimeout(ctx, hsLimit)
	defer cancel()
	tlsConn := tls.Client(conn, cfg)
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		return nil, classifyNetworkError(hsCtx, err, false)
	}
	return tlsConn, nil
}

func classifyNetworkError(ctx context.Context, err error, writeUncertain bool) *core.ConnectorError {
	code := core.CodeExternal
	if writeUncertain {
		code = core.CodeWriteUncertain
	}
	kind := "connection interrupted"
	if cause := context.Cause(ctx); cause != nil {
		if errors.Is(cause, context.DeadlineExceeded) {
			kind = "timeout"
		} else {
			kind = "canceled"
		}
		return (&core.ConnectorError{Code: code, Reason: "mail server exchange failed: " + kind}).WithContextCause(cause)
	}
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var netErr net.Error
	var opErr *net.OpError
	switch {
	case errors.As(err, &dnsErr):
		kind = "name resolution failed"
		if writeUncertain {
			code = core.CodeExternal
		}
	case errors.As(err, &certErr):
		kind = "certificate refused"
		if writeUncertain {
			code = core.CodeExternal
		}
	case errors.As(err, &netErr) && netErr.Timeout():
		kind = "timeout"
	case errors.As(err, &opErr) && opErr.Op == "dial":
		kind = "connection failed"
		if writeUncertain {
			code = core.CodeExternal
		}
	}
	return &core.ConnectorError{Code: code, Reason: "mail server exchange failed: " + kind}
}

func openIMAP(ctx context.Context, cfg config, opts adapterOptions, tr *core.Translator) (*imapClient, error) {
	opts.stats.countIMAP()
	conn, _, err := dialAndWrapTLS(ctx, cfg.imapHost, cfg.imapPort, cfg.imapTLS, opts.timeout, opts.dial, opts.tlsConfig)
	if err != nil {
		return nil, err
	}
	client := &imapClient{
		conn:       conn,
		timeout:    opts.timeout,
		stopCancel: context.AfterFunc(ctx, func() { _ = conn.Close() }),
	}
	client.r = client.newReader(conn)
	greeting, err := client.readLine(ctx)
	if err != nil {
		client.close()
		return nil, err
	}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(greeting)), "* BYE") {
		client.close()
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "IMAP server closed connection"}
	}
	if cfg.imapTLS == tlsModeStartTLS {
		caps, err := client.capabilities(ctx)
		if err != nil {
			client.close()
			return nil, err
		}
		if !caps["STARTTLS"] {
			client.close()
			return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "IMAP server does not support STARTTLS"}
		}
		if _, _, err := client.run(ctx, rawArg("STARTTLS")); err != nil {
			client.close()
			return nil, err
		}
		tlsConn, err := upgradeTLS(ctx, client.conn, cfg.imapHost, opts.timeout, opts.tlsConfig)
		if err != nil {
			client.close()
			return nil, err
		}
		client.conn = tlsConn
		client.r = client.newReader(tlsConn)
		client.stopCancel()
		client.stopCancel = context.AfterFunc(ctx, func() { _ = tlsConn.Close() })
	}
	if err := client.login(ctx, cfg.imapUser, cfg.imapPassword(), tr); err != nil {
		client.close()
		return nil, err
	}
	return client, nil
}

func (c *imapClient) newReader(source deadlineSource) *bufio.Reader {
	return bufio.NewReader(&idleReader{source: source, delay: func() time.Duration { return c.timeout }})
}

func (c *imapClient) readLine(ctx context.Context) (string, error) {
	c.setDeadline()
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", classifyNetworkError(ctx, err, false)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func parseLiteralSize(line string) (int, bool) {
	if !strings.HasSuffix(line, "}") {
		return 0, false
	}
	open := strings.LastIndexByte(line, '{')
	if open < 0 {
		return 0, false
	}
	inner := strings.TrimSuffix(line[open+1:len(line)-1], "+")
	n, err := strconv.Atoi(inner)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

type imapLine struct {
	text     string
	literals [][]byte
	oversize bool // a literal over maxIMAPLiteralBytes was read and dropped
}

func (c *imapClient) readResponseUnit(ctx context.Context) (imapLine, error) {
	var unit imapLine
	var combined strings.Builder
	for {
		line, err := c.readLine(ctx)
		if err != nil {
			return unit, err
		}
		size, hasLiteral := parseLiteralSize(line)
		combined.WriteString(line)
		if !hasLiteral {
			unit.text = combined.String()
			return unit, nil
		}
		if size > maxIMAPLiteralBytes {
			unit.oversize = true
			if err := c.readLiteral(ctx, size, nil); err != nil {
				return unit, err
			}
		} else {
			buf := make([]byte, size)
			if err := c.readLiteral(ctx, size, buf); err != nil {
				return unit, err
			}
			unit.literals = append(unit.literals, buf)
		}
		combined.WriteByte('\n')
	}
}

// readLiteral reads the size bytes of a literal into buf, or drops them when buf is nil. Its delay is the reader's
// (idleReader): a large mail on a slow link is not a silent server.
func (c *imapClient) readLiteral(ctx context.Context, size int, buf []byte) error {
	c.setDeadline()
	var err error
	if buf == nil {
		_, err = c.r.Discard(size)
	} else {
		_, err = io.ReadFull(c.r, buf)
	}
	if err != nil {
		return classifyNetworkError(ctx, err, false)
	}
	return nil
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func quoteIMAPString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

func (c *imapClient) writeBytes(ctx context.Context, data []byte) error {
	c.setDeadline()
	if _, err := c.conn.Write(data); err != nil {
		return classifyNetworkError(ctx, err, false)
	}
	return nil
}

type imapStatus struct {
	kind string // "OK", "NO", "BAD"
	text string
}

func (c *imapClient) run(ctx context.Context, args ...imapArg) (imapStatus, []imapLine, error) {
	tag := c.nextTag()
	var buf bytes.Buffer
	buf.WriteString(tag)
	for _, arg := range args {
		buf.WriteByte(' ')
		if arg.isRaw {
			buf.WriteString(arg.raw)
			continue
		}
		if isPrintableASCII(arg.value) {
			buf.WriteString(quoteIMAPString(arg.value))
			continue
		}
		// Non-ASCII or control characters use an IMAP synchronizing literal.
		fmt.Fprintf(&buf, "{%d}\r\n", len(arg.value))
		if err := c.writeBytes(ctx, buf.Bytes()); err != nil {
			return imapStatus{}, nil, err
		}
		buf.Reset()
		line, err := c.readLine(ctx)
		if err != nil {
			return imapStatus{}, nil, err
		}
		if !strings.HasPrefix(line, "+") {
			return parseTaggedOrFail(tag, line), nil, nil
		}
		buf.WriteString(arg.value)
	}
	buf.WriteString("\r\n")
	if err := c.writeBytes(ctx, buf.Bytes()); err != nil {
		return imapStatus{}, nil, err
	}
	return c.collectUntilTag(ctx, tag)
}

func parseTaggedOrFail(tag, line string) imapStatus {
	if strings.HasPrefix(line, tag+" ") {
		rest := strings.TrimSpace(line[len(tag)+1:])
		upper := strings.ToUpper(rest)
		for _, kind := range []string{"OK", "NO", "BAD"} {
			if strings.HasPrefix(upper, kind) {
				return imapStatus{kind: kind, text: strings.TrimSpace(rest[len(kind):])}
			}
		}
	}
	return imapStatus{kind: "BAD", text: "unexpected IMAP server response"}
}

func (c *imapClient) collectUntilTag(ctx context.Context, tag string) (imapStatus, []imapLine, error) {
	var untagged []imapLine
	prefix := tag + " "
	for {
		unit, err := c.readResponseUnit(ctx)
		if err != nil {
			return imapStatus{}, nil, err
		}
		if strings.HasPrefix(unit.text, prefix) {
			return parseTaggedOrFail(tag, unit.text), untagged, nil
		}
		untagged = append(untagged, unit)
	}
}

func (c *imapClient) capabilities(ctx context.Context) (map[string]bool, error) {
	status, lines, err := c.run(ctx, rawArg("CAPABILITY"))
	if err != nil {
		return nil, err
	}
	if status.kind != "OK" {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "IMAP CAPABILITY failed"}
	}
	caps := map[string]bool{}
	for _, line := range lines {
		fields := strings.Fields(line.text)
		if len(fields) >= 2 && fields[0] == "*" && strings.EqualFold(fields[1], "CAPABILITY") {
			for _, capName := range fields[2:] {
				caps[strings.ToUpper(capName)] = true
			}
		}
	}
	return caps, nil
}

func (c *imapClient) login(ctx context.Context, user, password string, tr *core.Translator) error {
	status, _, err := c.run(ctx, rawArg("LOGIN"), stringArg(user), stringArg(password))
	if err != nil {
		return err
	}
	if status.kind != "OK" {
		return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: tr.M("msg.imap_auth.required_settings")}
	}
	return nil
}

// examineArgs opens a folder read-only: nothing in it changes, and no \Seen flag is set by a fetch.
func examineArgs(folder string) []imapArg {
	return []imapArg{rawArg("EXAMINE"), stringArg(folder)}
}

func (c *imapClient) examine(ctx context.Context, folder string) (string, error) {
	status, lines, err := c.run(ctx, examineArgs(folder)...)
	if err != nil {
		return "", err
	}
	if status.kind != "OK" {
		return "", errFolderInaccessible
	}
	c.uidValidity = extractUIDValidity(lines, status.text)
	return c.uidValidity, nil
}

var errFolderInaccessible = errors.New("folder inaccessible")

func extractUIDValidity(lines []imapLine, taggedText string) string {
	candidates := make([]string, 0, len(lines)+1)
	for _, l := range lines {
		candidates = append(candidates, l.text)
	}
	candidates = append(candidates, taggedText)
	for _, text := range candidates {
		upper := strings.ToUpper(text)
		idx := strings.Index(upper, "[UIDVALIDITY ")
		if idx < 0 {
			continue
		}
		rest := text[idx+len("[UIDVALIDITY "):]
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			continue
		}
		val := strings.TrimSpace(rest[:end])
		if isDigits(val) {
			return val
		}
	}
	return ""
}

func (c *imapClient) uidSearch(ctx context.Context, args ...imapArg) ([]int, error) {
	cmd := append([]imapArg{rawArg("UID"), rawArg("SEARCH")}, args...)
	status, lines, err := c.run(ctx, cmd...)
	if err != nil {
		return nil, err
	}
	if status.kind != "OK" {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "IMAP UID SEARCH failed"}
	}
	var uids []int
	for _, line := range lines {
		fields := strings.Fields(line.text)
		if len(fields) >= 2 && fields[0] == "*" && strings.EqualFold(fields[1], "SEARCH") {
			for _, tok := range fields[2:] {
				if uid, convErr := strconv.Atoi(tok); convErr == nil && uid > 0 {
					uids = append(uids, uid)
				}
			}
		}
	}
	return uids, nil
}

// fetchMailArgs is the UID FETCH of one mail with its FLAGS in the same round trip.
func fetchMailArgs(uid string) []imapArg {
	return []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(uid), rawArg("(FLAGS RFC822)")}
}

// uidFetchMail fetches one mail by UID with its FLAGS, cut when it is too large (fetchBounded). The folder is
// EXAMINEd, so no fetch sets the \Seen flag: the flags are read, never changed.
func (c *imapClient) uidFetchMail(ctx context.Context, uid string) (fetchedMail, error) {
	mail, err := fetchBounded(c.exchange(ctx), uid, fetchMailArgs(uid))
	if errors.Is(err, errFetchRefused) {
		err = errUIDStale
	}
	return mail, err
}

func (c *imapClient) exchange(ctx context.Context) imapExchange {
	return func(args ...imapArg) (imapStatus, []imapLine, error) { return c.run(ctx, args...) }
}

var errUIDStale = errors.New("uid stale")

func (c *imapClient) appendMessage(ctx context.Context, folder, flag string, when time.Time, raw []byte) error {
	tag := c.nextTag()
	dateStr := when.UTC().Format(" 2-Jan-2006 15:04:05 -0700")
	var header bytes.Buffer
	header.WriteString(tag)
	header.WriteString(" APPEND ")
	if isPrintableASCII(folder) {
		header.WriteString(quoteIMAPString(folder))
	} else {
		fmt.Fprintf(&header, "{%d}\r\n", len(folder))
		if err := c.writeBytes(ctx, header.Bytes()); err != nil {
			return err
		}
		header.Reset()
		cont, err := c.readLine(ctx)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(cont, "+") {
			return errAppendRefused
		}
		header.WriteString(folder)
	}
	fmt.Fprintf(&header, " (%s) %q {%d}\r\n", flag, dateStr, len(raw))
	if err := c.writeBytes(ctx, header.Bytes()); err != nil {
		return err
	}
	line, err := c.readLine(ctx)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(line, "+") {
		return errAppendRefused
	}
	var payload bytes.Buffer
	payload.Grow(len(raw) + 2)
	payload.Write(raw)
	payload.WriteString("\r\n")
	if err := c.writeBytes(ctx, payload.Bytes()); err != nil {
		return err
	}
	status, _, err := c.collectUntilTag(ctx, tag)
	if err != nil {
		return err
	}
	if status.kind != "OK" {
		return errAppendRefused
	}
	return nil
}

var errAppendRefused = errors.New("append refused")

func (c *imapClient) logout(ctx context.Context) {
	if c == nil || c.conn == nil {
		return
	}
	logoutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// A goodbye must never hold the caller for a full network timeout.
	c.timeout = min(c.timeout, 2*time.Second)
	_, _, _ = c.run(logoutCtx, rawArg("LOGOUT"))
	c.close()
}
