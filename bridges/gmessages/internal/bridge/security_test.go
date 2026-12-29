package bridge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestValidateLoopbackAddr(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"127.0.0.1:8765", "127.0.0.1:8765"},
		{"127.0.0.2:9000", "127.0.0.2:9000"},
		{"[::1]:8765", "[::1]:8765"},
		{"localhost:8765", "127.0.0.1:8765"},
		{"LOCALHOST:8765", "127.0.0.1:8765"},
		{"127.0.0.1:0", "127.0.0.1:0"},
	}
	for _, tc := range valid {
		got, err := ValidateLoopbackAddr(tc.in)
		if err != nil {
			t.Errorf("ValidateLoopbackAddr(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateLoopbackAddr(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		":8765",
		"0.0.0.0:8765",
		"[::]:8765",
		"192.0.2.1:8765",
		"198.51.100.10:8765",
		"[2001:db8::1]:8765",
		"example.com:8765",
		"127.0.0.1",
		"127.0.0.1:70000",
		"127.0.0.1:-1",
	}
	for _, addr := range invalid {
		if got, err := ValidateLoopbackAddr(addr); err == nil {
			t.Errorf("ValidateLoopbackAddr(%q) succeeded with %q, want error", addr, got)
		}
	}
}

func TestWritePrivateFileAndModeChecks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested-state")
	path := filepath.Join(dir, "session.json")
	if err := WritePrivateFile(path, []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("WritePrivateFile: %v", err)
	}
	if err := CheckPrivateFileMode(path); err != nil {
		t.Fatalf("CheckPrivateFileMode on 0600 file: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat file: %v", err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode = %04o, want 0600", fi.Mode().Perm())
		}
		di, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat dir: %v", err)
		}
		if di.Mode().Perm() != 0o700 {
			t.Errorf("dir mode = %04o, want 0700", di.Mode().Perm())
		}

		loose := filepath.Join(t.TempDir(), "loose.txt")
		if err := os.WriteFile(loose, []byte("secret-value-123456"), 0o644); err != nil {
			t.Fatalf("write loose file: %v", err)
		}
		if err := CheckPrivateFileMode(loose); err == nil {
			t.Errorf("CheckPrivateFileMode accepted 0644 file, want error")
		}

		sharedDir := filepath.Join(t.TempDir(), "existing-shared")
		if err := os.MkdirAll(sharedDir, 0o755); err != nil {
			t.Fatalf("mkdir shared: %v", err)
		}
		if err := os.Chmod(sharedDir, 0o755); err != nil {
			t.Fatalf("chmod shared: %v", err)
		}
		sharedFile := filepath.Join(sharedDir, "secret.json")
		if err := WritePrivateFile(sharedFile, []byte(`{"ok":true}`)); err != nil {
			t.Fatalf("WritePrivateFile in existing dir: %v", err)
		}
		sdi, err := os.Stat(sharedDir)
		if err != nil {
			t.Fatalf("stat shared dir: %v", err)
		}
		if sdi.Mode().Perm() != 0o755 {
			t.Errorf("existing dir mode changed to %04o, want 0755", sdi.Mode().Perm())
		}
		sfi, err := os.Stat(sharedFile)
		if err != nil {
			t.Fatalf("stat shared file: %v", err)
		}
		if sfi.Mode().Perm() != 0o600 {
			t.Errorf("file in existing dir mode = %04o, want 0600", sfi.Mode().Perm())
		}
	}
}

func TestLoadAuthTokenAndVerifyBearer(t *testing.T) {
	if _, err := LoadAuthToken("", ""); err == nil {
		t.Error("expected error when both file and env are empty")
	}
	if _, err := LoadAuthToken("", "short-token"); err == nil {
		t.Error("expected error for token shorter than MinTokenBytes")
	}
	if _, err := LoadAuthToken("", "token with spaces 12345"); err == nil {
		t.Error("expected error for token with whitespace")
	}

	tok := "bridge-test-tok-18"
	got, err := LoadAuthToken("", tok+"\n")
	if err != nil || got != tok {
		t.Fatalf("LoadAuthToken from env = (%q, %v), want (%q, nil)", got, err, tok)
	}

	tokPath := filepath.Join(t.TempDir(), "auth.secret")
	if err := WritePrivateFile(tokPath, []byte(tok+"\n")); err != nil {
		t.Fatalf("WritePrivateFile: %v", err)
	}
	got, err = LoadAuthToken(tokPath, "")
	if err != nil || got != tok {
		t.Fatalf("LoadAuthToken from file = (%q, %v), want (%q, nil)", got, err, tok)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(tokPath, 0o640); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		if _, err := LoadAuthToken(tokPath, ""); err == nil {
			t.Error("LoadAuthToken accepted 0640 token file, want error")
		}
	}

	if !VerifyBearerHeader("Bearer "+tok, tok) {
		t.Error("VerifyBearerHeader rejected valid Bearer token")
	}
	if !VerifyBearerHeader("bearer "+tok, tok) {
		t.Error("VerifyBearerHeader rejected lowercase bearer prefix")
	}
	for _, bad := range []string{"", tok, "Basic " + tok, "Bearer wrong-token-value", "Bearer " + tok + "x"} {
		if VerifyBearerHeader(bad, tok) {
			t.Errorf("VerifyBearerHeader accepted invalid header %q", bad)
		}
	}
}

func TestParseGoogleCookies(t *testing.T) {
	jsonRaw := `{"SID":"s1","HSID":"h1","OSID":"o1","SSID":"ss1","APISID":"a1","SAPISID":"sa1"}`
	m, err := ParseGoogleCookies([]byte(jsonRaw))
	if err != nil {
		t.Fatalf("ParseGoogleCookies JSON: %v", err)
	}
	if len(m) != 6 || m["SAPISID"] != "sa1" {
		t.Fatalf("unexpected cookies map len=%d", len(m))
	}

	headerRaw := "Cookie: SID=s2; HSID=h2; OSID=o2; SSID=ss2; APISID=a2; SAPISID=sa2; EXTRA=e2"
	m, err = ParseGoogleCookies([]byte(headerRaw))
	if err != nil {
		t.Fatalf("ParseGoogleCookies header: %v", err)
	}
	if m["SID"] != "s2" || m["EXTRA"] != "e2" {
		t.Fatalf("unexpected header cookies result")
	}

	canary := "CANARY_SECRET_COOKIE_VAL"
	_, err = ParseGoogleCookies([]byte(`{"SID":"` + canary + `"}`))
	if err == nil {
		t.Fatal("expected missing required cookies error")
	}
	if strings.Contains(err.Error(), canary) {
		t.Error("error message leaked cookie value")
	}
	if _, err := ParseGoogleCookies([]byte("")); err == nil {
		t.Error("expected error on empty cookies")
	}
	if _, err := ParseGoogleCookies([]byte("{bad-json")); err == nil {
		t.Error("expected error on malformed JSON")
	}
}

func TestValidateIdempotencyKeyAndE164(t *testing.T) {
	for _, ok := range []string{"visum-PF-1-abc123", "key:01_a.b-c"} {
		if !ValidateIdempotencyKey(ok) {
			t.Errorf("ValidateIdempotencyKey(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", "has space", "bad/slash", "bad\nline", strings.Repeat("a", 256)} {
		if ValidateIdempotencyKey(bad) {
			t.Errorf("ValidateIdempotencyKey(%q) = true, want false", bad)
		}
	}

	for _, ok := range []string{"+33639980102", "+12025550101", "+447700900123"} {
		if !ValidateE164(ok) {
			t.Errorf("ValidateE164(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", "33639980102", "+033639980102", "+12345", "+33 6 39 98 01 02", "+33639980102abc"} {
		if ValidateE164(bad) {
			t.Errorf("ValidateE164(%q) = true, want false", bad)
		}
	}
}

func TestIsLoopbackHostHeader(t *testing.T) {
	for _, ok := range []string{
		"127.0.0.1:8765",
		"127.0.0.1",
		"127.0.0.2:9000",
		"[::1]:8765",
		"[::1]",
		"localhost:8765",
		"LOCALHOST",
	} {
		if !IsLoopbackHostHeader(ok) {
			t.Errorf("IsLoopbackHostHeader(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{
		"",
		"evil.example:8765",
		"evil.localhost:8765",
		"0.0.0.0:8765",
		"[::]:8765",
		"192.0.2.1:8765",
		"[2001:db8::1]:8765",
		"127.0.0.1:8765/path",
		"user@127.0.0.1:8765",
	} {
		if IsLoopbackHostHeader(bad) {
			t.Errorf("IsLoopbackHostHeader(%q) = true, want false", bad)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

type trackingBody struct {
	io.Reader
	closed bool
}

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

func TestNoRetryWriteTransportAbortsServerErrorOnSend(t *testing.T) {
	settings := NewLibGMHTTPSettings()
	if settings.DialTimeout <= 0 || settings.TLSHandshakeTimeout <= 0 || settings.ResponseHeaderTimeout <= 0 || settings.GlobalTimeout <= 0 {
		t.Fatalf("expected non-zero HTTP timeouts, got %+v", settings)
	}
	for _, client := range []*http.Client{
		settings.Compile(),
		settings.WithGlobalTimeout(30 * time.Minute).Compile(),
	} {
		nr, ok := client.Transport.(*noRetryWriteTransport)
		if !ok {
			t.Fatalf("client.Transport = %T, want *noRetryWriteTransport", client.Transport)
		}
		base, ok := nr.base.(*http.Transport)
		if !ok || base.HTTP2 == nil {
			t.Fatalf("noRetryWriteTransport.base = %T (HTTP2=%v), want *http.Transport with HTTP2", nr.base, base)
		}
		if base.HTTP2.SendPingTimeout != 30*time.Second || base.HTTP2.PingTimeout != 15*time.Second {
			t.Fatalf("HTTP2 = %+v, want SendPingTimeout=30s PingTimeout=15s", base.HTTP2)
		}
	}

	body500 := &trackingBody{Reader: strings.NewReader("server error")}
	tr := &noRetryWriteTransport{
		base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: body500}, nil
		}),
	}

	sendCtx := context.WithValue(context.Background(), noRetryOnSendContextKey{}, struct{}{})
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, "https://example.com/send", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	res, err := tr.RoundTrip(req)
	if res != nil && res.Body != nil {
		defer func() { _ = res.Body.Close() }()
	}
	if !errors.Is(err, ErrUpstreamServerError) || res != nil {
		t.Fatalf("send 503 RoundTrip = (%v, %v), want (nil, ErrUpstreamServerError)", res, err)
	}
	if !body500.closed {
		t.Error("expected response body to be closed on aborted 5xx send")
	}

	bodyRead := &trackingBody{Reader: strings.NewReader("read error")}
	trRead := &noRetryWriteTransport{
		base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: bodyRead}, nil
		}),
	}
	readReq, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.com/list", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resRead, err := trRead.RoundTrip(readReq)
	if resRead != nil && resRead.Body != nil {
		defer func() { _ = resRead.Body.Close() }()
	}
	if err != nil || resRead == nil || resRead.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("read 503 RoundTrip = (%v, %v), want 503 response", resRead, err)
	}

	body400 := &trackingBody{Reader: strings.NewReader("bad request")}
	tr400 := &noRetryWriteTransport{
		base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: body400}, nil
		}),
	}
	res400, err := tr400.RoundTrip(req)
	if res400 != nil && res400.Body != nil {
		defer func() { _ = res400.Body.Close() }()
	}
	if err != nil || res400 == nil || res400.StatusCode != http.StatusBadRequest {
		t.Fatalf("send 400 RoundTrip = (%v, %v), want 400 response", res400, err)
	}
}
