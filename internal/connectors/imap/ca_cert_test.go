package imap

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestCACertIMAPOnlyInheritedBySMTP(t *testing.T) {
	srv := seedFakeServer(t)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.serverTLS.Certificates[0].Certificate[0]})
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	settings := baseIMAPSettings("direct")
	settings["IMAP_CA_CERT"] = caPath
	encoded, _ := json.Marshal(settings)

	factory := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := conn.ReadMail(context.Background(), "INBOX:10"); err != nil {
		t.Fatalf("read: %v", err)
	}
	auth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	writer := conn.(core.ConnectorMailWrite)
	if _, err := writer.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "CA test",
		HTMLBody:   "<p>ok</p>",
	}); err != nil {
		t.Fatalf("write: %v", err)
	}

	settings2 := baseIMAPSettings("direct")
	settings2["IMAP_SSL"] = "starttls"
	settings2["IMAP_PORT"] = "143"
	settings2["SMTP_SSL"] = "starttls"
	settings2["SMTP_PORT"] = "587"
	settings2["IMAP_CA_CERT"] = caPath
	encoded2, _ := json.Marshal(settings2)
	srv.imapImplicitTLS = false
	srv.smtpImplicitTLS = false
	factory2 := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))
	conn2, err := factory2(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded2)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if err != nil {
		t.Fatalf("open starttls: %v", err)
	}
	if _, err := conn2.ReadMail(context.Background(), "INBOX:10"); err != nil {
		t.Fatalf("read starttls: %v", err)
	}
	auth2, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	writer2 := conn2.(core.ConnectorMailWrite)
	if _, err := writer2.WriteMail(context.Background(), auth2, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "CA test",
		HTMLBody:   "<p>ok</p>",
	}); err != nil {
		t.Fatalf("write starttls: %v", err)
	}
}

func TestCACertDistinctSMTP(t *testing.T) {
	imapSrv := seedFakeServer(t)
	smtpSrv := seedFakeServer(t)
	imapCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: imapSrv.serverTLS.Certificates[0].Certificate[0]})
	smtpCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: smtpSrv.serverTLS.Certificates[0].Certificate[0]})
	dir := t.TempDir()
	imapPath := filepath.Join(dir, "imap-ca.pem")
	smtpPath := filepath.Join(dir, "smtp-ca.pem")
	if err := os.WriteFile(imapPath, imapCA, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smtpPath, smtpCA, 0600); err != nil {
		t.Fatal(err)
	}

	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, _ := net.SplitHostPort(addr)
		if port == "465" || port == "587" {
			return smtpSrv.dial(ctx, network, addr)
		}
		return imapSrv.dial(ctx, network, addr)
	}

	settings := baseIMAPSettings("direct")
	settings["IMAP_CA_CERT"] = imapPath
	encoded, _ := json.Marshal(settings)
	factory := NewFactory(WithDialer(dial), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if err != nil {
		t.Fatalf("open imap-only: %v", err)
	}
	if _, err := conn.ReadMail(context.Background(), "INBOX:10"); err != nil {
		t.Fatalf("read: %v", err)
	}
	auth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	writer := conn.(core.ConnectorMailWrite)
	_, wErr := writer.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "CA test",
		HTMLBody:   "<p>ok</p>",
	})
	var ce *core.ConnectorError
	if !errors.As(wErr, &ce) || ce.Exit() != core.ExitExternal {
		t.Fatalf("expected smtp failure with imap-only CA, got %v", wErr)
	}

	settings2 := baseIMAPSettings("direct")
	settings2["IMAP_CA_CERT"] = imapPath
	settings2["SMTP_CA_CERT"] = smtpPath
	encoded2, _ := json.Marshal(settings2)
	conn2, err := NewFactory(WithDialer(dial), WithTimeout(3*time.Second))(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded2)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if err != nil {
		t.Fatalf("open both: %v", err)
	}
	if _, err := conn2.ReadMail(context.Background(), "INBOX:10"); err != nil {
		t.Fatalf("read both: %v", err)
	}
	auth2, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	writer2 := conn2.(core.ConnectorMailWrite)
	if _, err := writer2.WriteMail(context.Background(), auth2, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "CA test",
		HTMLBody:   "<p>ok</p>",
	}); err != nil {
		t.Fatalf("write both: %v", err)
	}
}

func TestCACertMissingOrUnreadable(t *testing.T) {
	srv := seedFakeServer(t)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.serverTLS.Certificates[0].Certificate[0]})
	caDir := t.TempDir()
	caPath := filepath.Join(caDir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	settings := baseIMAPSettings("direct")
	settings["IMAP_CA_CERT"] = caPath
	encoded, _ := json.Marshal(settings)
	factory := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	rights, _ := conn.Rights(context.Background())
	if !rights.Valid {
		t.Fatal("expected valid rights with a valid CA cert file")
	}
	if err := os.Remove(caPath); err != nil {
		t.Fatal(err)
	}
	rights2, _ := conn.Rights(context.Background())
	if rights2.Valid {
		t.Fatal("expected invalid rights after removing the CA cert file")
	}

	settings2 := baseIMAPSettings("direct")
	settings2["IMAP_CA_CERT"] = filepath.Join(t.TempDir(), "nope.pem")
	encoded2, _ := json.Marshal(settings2)
	factory2 := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))
	_, err2 := factory2(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded2)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	var ce *core.ConnectorError
	if !errors.As(err2, &ce) || ce.Code != core.CodeAuthRequired {
		t.Fatalf("expected auth required on open, got %v", err2)
	}
	if !strings.Contains(ce.Reason, "IMAP_CA_CERT") {
		t.Fatalf("error reason should mention IMAP_CA_CERT: %s", ce.Reason)
	}
	if strings.Contains(ce.Reason, "testIMAPPassword") {
		t.Fatal("error reason must not leak the password")
	}
	if strings.Contains(ce.Reason, caPath) {
		t.Fatal("error reason must not leak the file path")
	}

	settings3 := baseIMAPSettings("direct")
	settings3["IMAP_CA_CERT"] = t.TempDir()
	encoded3, _ := json.Marshal(settings3)
	_, err3 := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded3)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if !errors.As(err3, &ce) || ce.Code != core.CodeAuthRequired {
		t.Fatalf("expected auth required for dir, got %v", err3)
	}
	if !strings.Contains(ce.Reason, "IMAP_CA_CERT") {
		t.Fatalf("error reason should mention IMAP_CA_CERT: %s", ce.Reason)
	}
	if strings.Contains(ce.Reason, "testIMAPPassword") {
		t.Fatal("error reason must not leak the password")
	}
}

func TestCACertEmptyOrNonPEM(t *testing.T) {
	srv := seedFakeServer(t)
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(emptyPath, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	nonPEMPath := filepath.Join(dir, "nonpem.pem")
	if err := os.WriteFile(nonPEMPath, []byte("not a cert"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{emptyPath, nonPEMPath} {
		settings := baseIMAPSettings("direct")
		settings["IMAP_CA_CERT"] = p
		encoded, _ := json.Marshal(settings)
		_, err := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))(connectors.Environment{
			Secrets:    contracttest.Secrets{Name: string(encoded)},
			Clock:      contracttest.Clock{},
			Translator: cutTranslator(t),
		})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
			t.Fatalf("path %s: expected auth required, got %v", p, err)
		}
	}
}

func TestCACertWrongCAHandshakeFails(t *testing.T) {
	srv := seedFakeServer(t)
	wrongCA, _ := makeTestTLSConfig(t, "wrong.example.test")
	wrongPEM2 := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: wrongCA.Certificates[0].Certificate[0]})
	dir := t.TempDir()
	wrongPath := filepath.Join(dir, "wrong.pem")
	if err := os.WriteFile(wrongPath, wrongPEM2, 0600); err != nil {
		t.Fatal(err)
	}

	settings := baseIMAPSettings("direct")
	settings["IMAP_CA_CERT"] = wrongPath
	encoded, _ := json.Marshal(settings)
	conn, err := NewFactory(WithDialer(srv.dial), WithTimeout(3*time.Second))(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_, readErr := conn.ReadMail(context.Background(), "INBOX:10")
	var ce *core.ConnectorError
	if !errors.As(readErr, &ce) || ce.Exit() != core.ExitExternal {
		t.Fatalf("expected external error on bad CA handshake, got %v", readErr)
	}
}
