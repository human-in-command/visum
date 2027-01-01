package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
)

func withFakeSettingsInput(t *testing.T, input string) {
	t.Helper()
	prev := readSettingsInput
	readSettingsInput = func(_ string, _ io.Writer) (string, error) {
		return input, nil
	}
	t.Cleanup(func() { readSettingsInput = prev })
}

func TestConnectionSettingsRefusals(t *testing.T) {
	settingEnv(t)

	withFakeSettingsInput(t, "CLIENT_SECRET=SECRET-VALUE\n")
	stdout, _, code := call(t, "--json", "connection", "--settings")
	if code != exitUsage {
		t.Fatalf("unknown key: exit %d, stdout %s", code, stdout)
	}
	if strings.Contains(stdout, "SECRET-VALUE") {
		t.Fatalf("error leaked secret value: %s", stdout)
	}

	withFakeSettingsInput(t, "# only comment\n")
	stdout, _, code = call(t, "--json", "connection", "--settings")
	if code != exitUsage {
		t.Fatalf("empty input: exit %d, stdout %s", code, stdout)
	}

	withFakeSettingsInput(t, "TENANT_ID=x\n")
	stdout, _, code = call(t, "--json", "connection", "--settings", "--connector", "demo")
	if code != exitUsage {
		t.Fatalf("demo connector settings: exit %d, stdout %s", code, stdout)
	}
}

type fakeM365RoundTripper struct {
	answers []struct {
		status int
		body   string
	}
	calls int
}

func (f *fakeM365RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if f.calls >= len(f.answers) {
		return nil, errors.New("unexpected request")
	}
	ans := f.answers[f.calls]
	f.calls++
	return &http.Response{
		StatusCode: ans.status,
		Body:       io.NopCloser(strings.NewReader(ans.body)),
		Request:    req,
	}, nil
}

type fakeM365SignInClock struct{ now time.Time }

func (c *fakeM365SignInClock) Now() time.Time { return c.now }

func TestConnectionM365SignInStoresTokenWithoutLeakingSecrets(t *testing.T) {
	_, dbPath := settingEnv(t)
	withFakeSettingsInput(t, "TENANT_ID=TENANT-SECRET\nCLIENT_ID=CLIENT-SECRET\n")
	if _, _, code := call(t, "--json", "connection", "--settings", "--connector", "m365"); code != 0 {
		t.Fatal("failed to seed m365 app settings")
	}

	transport := &fakeM365RoundTripper{
		answers: []struct {
			status int
			body   string
		}{
			{http.StatusOK, `{"device_code":"DEV-SECRET","user_code":"ABCD-1234","verification_uri":"https://microsoft.com/devicelogin","expires_in":900,"interval":5}`},
			{http.StatusBadRequest, `{"error":"authorization_pending","error_codes":[70016]}`},
			{http.StatusOK, `{"access_token":"TOK-SECRET","refresh_token":"REF-SECRET","expires_in":3600,"scope":"https://graph.microsoft.com/Mail.Read offline_access"}`},
		},
	}
	clock := &fakeM365SignInClock{now: time.Now().UTC()}
	prev := m365SignInEnvironment
	m365SignInEnvironment = func(native nativeRead) connectors.Environment {
		return connectors.Environment{
			Config:     native.conf,
			Clock:      clock,
			Translator: native.rt.tr,
			Transport:  transport,
			Sleep: func(_ context.Context, pause time.Duration) error {
				clock.now = clock.now.Add(pause)
				return nil
			},
		}
	}
	t.Cleanup(func() { m365SignInEnvironment = prev })

	stdout, stderr, code := call(t, "--json", "connection", "--connector", "m365")
	if code != 0 {
		t.Fatalf("m365 sign-in: exit %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "https://microsoft.com/devicelogin") || !strings.Contains(stderr, "ABCD-1234") {
		t.Fatalf("stderr must show verification url and user code, got %q", stderr)
	}
	for _, secret := range []string{"DEV-SECRET", "TOK-SECRET", "REF-SECRET", "TENANT-SECRET", "CLIENT-SECRET"} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("leaked %s in stdout/stderr", secret)
		}
	}
	doc := decodeEnvelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["connected"] != true || data["stored_in"] != dbPath {
		t.Fatalf("unexpected data: %+v", data)
	}
	if _, hasSend := data["send"]; hasSend {
		t.Fatalf("m365 connection answer must not carry send, got %+v", data)
	}
	rights, _ := data["rights"].(map[string]any)
	if rights["valid"] != true || rights["error"] != nil {
		t.Fatalf("unexpected rights: %+v", rights)
	}
	if _, hasCal := rights["calendar_enabled"]; hasCal {
		t.Fatalf("m365 rights must not carry calendar_enabled: %+v", rights)
	}
}
