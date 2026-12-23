package imap

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAppend struct {
	folder string
	flags  string
	raw    []byte
}

type fakeSentMail struct {
	from string
	rcpt []string
	raw  []byte
}

type fakeMailServer struct {
	mu                sync.Mutex
	mailboxes         map[string]map[int][]byte
	uidValidity       map[string]string
	appends           []fakeAppend
	sent              []fakeSentMail
	imapUser          string
	imapPass          string
	smtpUser          string
	smtpPass          string
	imapImplicitTLS   bool
	smtpImplicitTLS   bool
	advertiseStartTLS bool
	omitSMTPAuth      bool
	rejectAppend      bool
	rejectRcpts       map[string]bool
	failAfterData     bool
	hangConn          bool
	dialErr           error
	connections       int
	writeEffects      int
	flagged           map[int]bool // by UID
	stores            []string     // the UID STORE commands received
	dropStore         bool         // cut the connection on a STORE, without an answer
	serverTLS         *tls.Config
	rootCAs           *x509.CertPool
}

func newFakeMailServer(t *testing.T, imapUser, imapPass, smtpUser, smtpPass string) *fakeMailServer {
	t.Helper()
	serverTLS, rootCAs := makeTestTLSConfig(t, "imap.example.test", "smtp.example.test")
	return &fakeMailServer{
		mailboxes:         map[string]map[int][]byte{"INBOX": {}, "Drafts": {}, "Sent": {}},
		uidValidity:       map[string]string{},
		imapUser:          imapUser,
		imapPass:          imapPass,
		smtpUser:          smtpUser,
		smtpPass:          smtpPass,
		imapImplicitTLS:   true,
		smtpImplicitTLS:   true,
		advertiseStartTLS: true,
		rejectRcpts:       map[string]bool{},
		serverTLS:         serverTLS,
		rootCAs:           rootCAs,
	}
}

func makeTestTLSConfig(t *testing.T, dnsNames ...string) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatalf("generate serial: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: dnsNames[0]},
		NotBefore:             time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              dnsNames,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create test cert: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse test cert: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	tlsCert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return &tls.Config{Certificates: []tls.Certificate{tlsCert}, MinVersion: tls.VersionTLS12}, pool
}

func (s *fakeMailServer) effects() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeEffects
}

func (s *fakeMailServer) connCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections
}

func (s *fakeMailServer) tlsConfigFor(host string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
		RootCAs:    s.rootCAs,
	}
}

func (s *fakeMailServer) dial(_ context.Context, _, addr string) (net.Conn, error) {
	s.mu.Lock()
	s.connections++
	dialErr := s.dialErr
	hang := s.hangConn
	s.mu.Unlock()
	if dialErr != nil {
		return nil, dialErr
	}
	clientConn, serverConn := net.Pipe()
	if hang {
		// Hold server side open without replying so client deadlines trigger a timeout.
		return clientConn, nil
	}
	_, port, _ := net.SplitHostPort(addr)
	if port == "465" || port == "587" || port == "25" || strings.HasPrefix(addr, "smtp") {
		go s.serveSMTP(serverConn)
	} else {
		go s.serveIMAP(serverConn)
	}
	return clientConn, nil
}

func (s *fakeMailServer) serveIMAP(conn net.Conn) {
	// Close the pipe itself: a TLS close would wait 5 s to hand its close_notify to a client that no longer reads.
	defer func(raw net.Conn) { _ = raw.Close() }(conn)
	s.mu.Lock()
	implicit := s.imapImplicitTLS
	tlsCfg := s.serverTLS
	s.mu.Unlock()

	if implicit {
		tlsConn := tls.Server(conn, tlsCfg)
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		conn = tlsConn
	}
	r := bufio.NewReader(conn)
	w := conn
	_, _ = io.WriteString(w, "* OK IMAP4rev1 Service Ready\r\n")

	authed := false
	selected := ""

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) < 2 {
			return
		}
		tag, rest := parts[0], parts[1]
		cmdParts := strings.SplitN(rest, " ", 2)
		cmd := strings.ToUpper(cmdParts[0])
		argStr := ""
		if len(cmdParts) > 1 {
			argStr = cmdParts[1]
		}

		switch cmd {
		case "CAPABILITY":
			s.mu.Lock()
			startTLS := s.advertiseStartTLS
			s.mu.Unlock()
			caps := "* CAPABILITY IMAP4rev1 AUTH=PLAIN"
			if startTLS {
				caps += " STARTTLS"
			}
			_, _ = io.WriteString(w, caps+"\r\n"+tag+" OK CAPABILITY completed\r\n")

		case "STARTTLS":
			_, _ = io.WriteString(w, tag+" OK Begin TLS negotiation now\r\n")
			tlsConn := tls.Server(conn, tlsCfg)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			r = bufio.NewReader(conn)
			w = conn

		case "LOGIN":
			args, ok := readIMAPArgs(r, w, argStr)
			if !ok || len(args) < 2 {
				_, _ = io.WriteString(w, tag+" BAD invalid LOGIN\r\n")
				continue
			}
			s.mu.Lock()
			valid := args[0] == s.imapUser && args[1] == s.imapPass
			s.mu.Unlock()
			if !valid {
				_, _ = io.WriteString(w, tag+" NO authentication failed\r\n")
				continue
			}
			authed = true
			_, _ = io.WriteString(w, tag+" OK LOGIN completed\r\n")

		case "EXAMINE", "SELECT":
			if !authed {
				_, _ = io.WriteString(w, tag+" NO authenticate first\r\n")
				continue
			}
			args, ok := readIMAPArgs(r, w, argStr)
			if !ok || len(args) < 1 {
				_, _ = io.WriteString(w, tag+" BAD missing folder\r\n")
				continue
			}
			folder := args[0]
			s.mu.Lock()
			box, exists := s.mailboxes[folder]
			validity := s.uidValidity[folder]
			count := len(box)
			s.mu.Unlock()
			if !exists {
				_, _ = io.WriteString(w, tag+" NO [NONEXISTENT] folder not found\r\n")
				continue
			}
			selected = folder
			_, _ = fmt.Fprintf(w, "* %d EXISTS\r\n", count)
			if validity != "" {
				_, _ = fmt.Fprintf(w, "* OK [UIDVALIDITY %s] UIDs valid\r\n", validity)
			}
			_, _ = io.WriteString(w, tag+" OK [READ-ONLY] EXAMINE completed\r\n")

		case "UID":
			if !authed || selected == "" {
				_, _ = io.WriteString(w, tag+" NO select folder first\r\n")
				continue
			}
			s.handleIMAPUID(r, w, tag, selected, argStr)

		case "APPEND":
			if !authed {
				_, _ = io.WriteString(w, tag+" NO authenticate first\r\n")
				continue
			}
			s.handleIMAPAppend(r, w, tag, argStr)

		case "LOGOUT":
			_, _ = io.WriteString(w, "* BYE Logging out\r\n"+tag+" OK LOGOUT completed\r\n")
			return

		default:
			_, _ = io.WriteString(w, tag+" BAD unsupported command\r\n")
		}
	}
}

func (s *fakeMailServer) handleIMAPUID(r *bufio.Reader, w io.Writer, tag, folder, rest string) {
	sub := strings.SplitN(rest, " ", 2)
	if len(sub) < 2 {
		_, _ = io.WriteString(w, tag+" BAD invalid UID command\r\n")
		return
	}
	subCmd := strings.ToUpper(sub[0])
	args, ok := readIMAPArgs(r, w, sub[1])
	if !ok {
		_, _ = io.WriteString(w, tag+" BAD invalid arguments\r\n")
		return
	}
	s.mu.Lock()
	box := s.mailboxes[folder]
	snapshot := make(map[int][]byte, len(box))
	for k, v := range box {
		snapshot[k] = v
	}
	s.mu.Unlock()

	switch subCmd {
	case "SEARCH":
		uids := make([]int, 0, len(snapshot))
		for u := range snapshot {
			uids = append(uids, u)
		}
		slices.Sort(uids)
		var matched []string
		if len(args) == 1 && strings.EqualFold(args[0], "ALL") {
			for _, u := range uids {
				matched = append(matched, strconv.Itoa(u))
			}
		} else if len(args) >= 2 && strings.EqualFold(args[0], "TEXT") {
			needle := strings.ToLower(args[1])
			for _, u := range uids {
				if strings.Contains(strings.ToLower(string(snapshot[u])), needle) {
					matched = append(matched, strconv.Itoa(u))
				}
			}
		} else if len(args) >= 3 && strings.EqualFold(args[0], "HEADER") && strings.EqualFold(args[1], "Message-ID") {
			needle := args[2]
			for _, u := range uids {
				if msg, err := mail.ReadMessage(bytes.NewReader(snapshot[u])); err == nil {
					if strings.Contains(msg.Header.Get("Message-ID"), needle) {
						matched = append(matched, strconv.Itoa(u))
					}
				}
			}
		}
		if len(matched) > 0 {
			_, _ = io.WriteString(w, "* SEARCH "+strings.Join(matched, " ")+"\r\n")
		} else {
			_, _ = io.WriteString(w, "* SEARCH\r\n")
		}
		_, _ = io.WriteString(w, tag+" OK SEARCH completed\r\n")

	case "FETCH":
		if len(args) < 1 {
			_, _ = io.WriteString(w, tag+" BAD missing UID\r\n")
			return
		}
		uid, convErr := strconv.Atoi(args[0])
		if convErr != nil {
			_, _ = io.WriteString(w, tag+" NO invalid UID\r\n")
			return
		}
		raw, exists := snapshot[uid]
		if !exists {
			_, _ = io.WriteString(w, tag+" NO UID not found\r\n")
			return
		}
		if strings.Contains(strings.ToUpper(sub[1]), "RFC822.SIZE") {
			s.mu.Lock()
			flags := ""
			if s.flagged[uid] {
				flags = `\Flagged`
			}
			s.mu.Unlock()
			_, _ = fmt.Fprintf(w, "* 1 FETCH (UID %d FLAGS (%s) RFC822.SIZE %d)\r\n%s OK FETCH completed\r\n",
				uid, flags, len(raw), tag)
			return
		}
		if !strings.Contains(strings.ToUpper(sub[1]), "RFC822") {
			s.mu.Lock()
			flags := ""
			if s.flagged[uid] {
				flags = `\Flagged`
			}
			s.mu.Unlock()
			_, _ = fmt.Fprintf(w, "* 1 FETCH (UID %d FLAGS (%s))\r\n%s OK FETCH completed\r\n", uid, flags, tag)
			return
		}
		_, _ = fmt.Fprintf(w, "* 1 FETCH (UID %d RFC822 {%d}\r\n", uid, len(raw))
		_, _ = w.Write(raw)
		_, _ = io.WriteString(w, ")\r\n"+tag+" OK FETCH completed\r\n")

	case "STORE":
		uid, convErr := strconv.Atoi(args[0])
		if convErr != nil {
			_, _ = io.WriteString(w, tag+" NO invalid UID\r\n")
			return
		}
		s.mu.Lock()
		s.stores = append(s.stores, sub[1])
		s.writeEffects++
		if s.flagged == nil {
			s.flagged = map[int]bool{}
		}
		s.flagged[uid] = strings.Contains(sub[1], "+FLAGS")
		drop := s.dropStore
		s.mu.Unlock()
		if drop {
			if closer, ok := w.(io.Closer); ok {
				_ = closer.Close()
			}
			return
		}
		_, _ = io.WriteString(w, tag+" OK STORE completed\r\n")

	default:
		_, _ = io.WriteString(w, tag+" BAD unsupported UID command\r\n")
	}
}

func (s *fakeMailServer) handleIMAPAppend(r *bufio.Reader, w io.Writer, tag, rest string) {
	open := strings.LastIndexByte(rest, '{')
	closeIdx := strings.LastIndexByte(rest, '}')
	if open < 0 || closeIdx <= open {
		_, _ = io.WriteString(w, tag+" BAD missing literal\r\n")
		return
	}
	size, err := strconv.Atoi(rest[open+1 : closeIdx])
	if err != nil || size < 0 {
		_, _ = io.WriteString(w, tag+" BAD invalid literal size\r\n")
		return
	}
	prefix := strings.TrimSpace(rest[:open])
	args, ok := parseSimpleTokens(prefix)
	if !ok || len(args) < 1 {
		_, _ = io.WriteString(w, tag+" BAD invalid APPEND target\r\n")
		return
	}
	folder := args[0]
	flags := ""
	if len(args) > 1 {
		flags = args[1]
	}
	s.mu.Lock()
	reject := s.rejectAppend
	s.mu.Unlock()
	if reject {
		_, _ = io.WriteString(w, tag+" NO [TRYCREATE] append refused\r\n")
		return
	}
	_, _ = io.WriteString(w, "+ Ready for literal data\r\n")
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return
	}
	_, _ = r.ReadString('\n')

	s.mu.Lock()
	box := s.mailboxes[folder]
	if box == nil {
		box = map[int][]byte{}
		s.mailboxes[folder] = box
	}
	nextUID := 1
	for u := range box {
		if u >= nextUID {
			nextUID = u + 1
		}
	}
	box[nextUID] = buf
	s.appends = append(s.appends, fakeAppend{folder: folder, flags: flags, raw: buf})
	s.writeEffects++
	s.mu.Unlock()
	_, _ = io.WriteString(w, tag+" OK APPEND completed\r\n")
}

func readIMAPArgs(r *bufio.Reader, w io.Writer, initial string) ([]string, bool) {
	var out []string
	cur := initial
	for {
		cur = strings.TrimSpace(cur)
		if cur == "" {
			return out, true
		}
		if cur[0] == '"' {
			var b strings.Builder
			i := 1
			for i < len(cur) {
				if cur[i] == '\\' && i+1 < len(cur) {
					b.WriteByte(cur[i+1])
					i += 2
					continue
				}
				if cur[i] == '"' {
					i++
					break
				}
				b.WriteByte(cur[i])
				i++
			}
			out = append(out, b.String())
			cur = cur[i:]
			continue
		}
		if cur[0] == '{' {
			end := strings.IndexByte(cur, '}')
			if end < 0 {
				return nil, false
			}
			n, err := strconv.Atoi(cur[1:end])
			if err != nil || n < 0 {
				return nil, false
			}
			_, _ = io.WriteString(w, "+ Ready for literal data\r\n")
			buf := make([]byte, n)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, false
			}
			out = append(out, string(buf))
			nextLine, err := r.ReadString('\n')
			if err != nil {
				return nil, false
			}
			cur = strings.TrimRight(nextLine, "\r\n")
			continue
		}
		space := strings.IndexByte(cur, ' ')
		if space < 0 {
			out = append(out, cur)
			return out, true
		}
		out = append(out, cur[:space])
		cur = cur[space+1:]
	}
}

func parseSimpleTokens(s string) ([]string, bool) {
	return readIMAPArgs(nil, io.Discard, s)
}

func (s *fakeMailServer) serveSMTP(conn net.Conn) {
	// Close the pipe itself: a TLS close would wait 5 s to hand its close_notify to a client that no longer reads.
	defer func(raw net.Conn) { _ = raw.Close() }(conn)
	s.mu.Lock()
	implicit := s.smtpImplicitTLS
	tlsCfg := s.serverTLS
	s.mu.Unlock()

	isTLS := implicit
	if implicit {
		tlsConn := tls.Server(conn, tlsCfg)
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		conn = tlsConn
	}
	r := bufio.NewReader(conn)
	w := conn
	_, _ = io.WriteString(w, "220 smtp.example.test ESMTP Ready\r\n")

	authed := false
	curFrom := ""
	var curRcpts []string

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		trimmed := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(trimmed)

		switch {
		case strings.HasPrefix(upper, "EHLO "):
			s.mu.Lock()
			startTLS := s.advertiseStartTLS
			omitAuth := s.omitSMTPAuth
			s.mu.Unlock()
			ehloLines := []string{"smtp.example.test"}
			if !isTLS && startTLS {
				ehloLines = append(ehloLines, "STARTTLS")
			}
			if !omitAuth {
				ehloLines = append(ehloLines, "AUTH PLAIN LOGIN")
			} else {
				ehloLines = append(ehloLines, "PIPELINING")
			}
			for i, l := range ehloLines {
				sep := "-"
				if i == len(ehloLines)-1 {
					sep = " "
				}
				_, _ = io.WriteString(w, "250"+sep+l+"\r\n")
			}

		case strings.HasPrefix(upper, "HELO "):
			_, _ = io.WriteString(w, "250 smtp.example.test\r\n")

		case upper == "STARTTLS":
			_, _ = io.WriteString(w, "220 Ready to start TLS\r\n")
			tlsConn := tls.Server(conn, tlsCfg)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			r = bufio.NewReader(conn)
			w = conn
			isTLS = true

		case strings.HasPrefix(upper, "AUTH PLAIN"):
			payload := strings.TrimSpace(trimmed[len("AUTH PLAIN"):])
			if payload == "" {
				_, _ = io.WriteString(w, "334 \r\n")
				resp, rErr := r.ReadString('\n')
				if rErr != nil {
					return
				}
				payload = strings.TrimSpace(resp)
			}
			decoded, dErr := base64.StdEncoding.DecodeString(payload)
			if dErr != nil {
				_, _ = io.WriteString(w, "535 5.7.8 invalid auth\r\n")
				continue
			}
			segs := strings.Split(string(decoded), "\x00")
			if len(segs) < 3 {
				_, _ = io.WriteString(w, "535 5.7.8 invalid auth\r\n")
				continue
			}
			s.mu.Lock()
			valid := segs[1] == s.smtpUser && segs[2] == s.smtpPass
			s.mu.Unlock()
			if !valid {
				_, _ = io.WriteString(w, "535 5.7.8 authentication failed\r\n")
				continue
			}
			authed = true
			_, _ = io.WriteString(w, "235 2.7.0 authentication successful\r\n")

		case strings.HasPrefix(upper, "MAIL FROM:"):
			if !authed {
				_, _ = io.WriteString(w, "530 authentication required\r\n")
				continue
			}
			curFrom = extractBracketAddr(trimmed[len("MAIL FROM:"):])
			curRcpts = nil
			_, _ = io.WriteString(w, "250 2.1.0 Ok\r\n")

		case strings.HasPrefix(upper, "RCPT TO:"):
			addr := extractBracketAddr(trimmed[len("RCPT TO:"):])
			s.mu.Lock()
			refused := s.rejectRcpts[addr]
			s.mu.Unlock()
			if refused {
				_, _ = io.WriteString(w, "550 5.1.1 user unknown\r\n")
				continue
			}
			curRcpts = append(curRcpts, addr)
			_, _ = io.WriteString(w, "250 2.1.5 Ok\r\n")

		case upper == "DATA":
			_, _ = io.WriteString(w, "354 End data with <CR><LF>.<CR><LF>\r\n")
			var msgBuf bytes.Buffer
			for {
				dataLine, dErr := r.ReadString('\n')
				if dErr != nil {
					return
				}
				if dataLine == ".\r\n" || dataLine == ".\n" {
					break
				}
				if strings.HasPrefix(dataLine, "..") {
					dataLine = dataLine[1:]
				}
				msgBuf.WriteString(dataLine)
			}
			s.mu.Lock()
			failAfter := s.failAfterData
			if !failAfter {
				s.sent = append(s.sent, fakeSentMail{from: curFrom, rcpt: slices.Clone(curRcpts), raw: msgBuf.Bytes()})
				s.writeEffects++
			}
			s.mu.Unlock()
			if failAfter {
				return
			}
			_, _ = io.WriteString(w, "250 2.0.0 Ok: queued\r\n")

		case upper == "QUIT":
			_, _ = io.WriteString(w, "221 2.0.0 Bye\r\n")
			return

		default:
			_, _ = io.WriteString(w, "502 unimplemented\r\n")
		}
	}
}

func extractBracketAddr(raw string) string {
	s := strings.TrimSpace(raw)
	if start := strings.IndexByte(s, '<'); start >= 0 {
		if end := strings.IndexByte(s[start+1:], '>'); end >= 0 {
			return strings.TrimSpace(s[start+1 : start+1+end])
		}
	}
	return s
}

var errSimulatedDial = errors.New("dial tcp 192.0.2.1:993: connection refused")
