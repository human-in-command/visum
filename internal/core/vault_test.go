package core

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func testTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	return tr
}

func TestVaultListsAndAppKeys(t *testing.T) {
	if !IsKnownVaultProvider("m365") || !IsKnownVaultProvider("slack") || IsKnownVaultProvider("bogus") {
		t.Fatal("IsKnownVaultProvider mismatch")
	}
	if !IsKnownVaultNature("jeton") || !IsKnownVaultNature("app") || IsKnownVaultNature("password") {
		t.Fatal("IsKnownVaultNature mismatch")
	}
	if !IsBuiltInConnector("demo") || !IsBuiltInConnector("sms_gateway") || IsBuiltInConnector("bogus") {
		t.Fatal("IsBuiltInConnector mismatch")
	}
	keys := AllowedAppKeys("m365")
	if len(keys) != 2 || keys[0] != "TENANT_ID" || keys[1] != "CLIENT_ID" {
		t.Fatalf("m365 keys: %v", keys)
	}
	keys[0] = "MUTATED"
	if AllowedAppKeys("m365")[0] != "TENANT_ID" {
		t.Fatal("AllowedAppKeys must return a defensive copy")
	}
	if AllowedAppKeys("demo") != nil {
		t.Fatal("demo has no storable app keys")
	}
	imapKeys := AllowedAppKeys("imap")
	if !containsString(imapKeys, "IMAP_CA_CERT") || !containsString(imapKeys, "SMTP_CA_CERT") {
		t.Fatalf("imap keys missing CA cert keys: %v", imapKeys)
	}
}

func TestValidateAppSettings(t *testing.T) {
	tr := testTranslator(t)

	vals, err := ValidateAppSettings("m365", "# comment\ntenant_id = 't-secret'\nCLIENT_ID=\"c-secret\"\n", tr)
	if err != nil {
		t.Fatalf("valid m365 settings failed: %v", err)
	}
	if vals["TENANT_ID"] != "t-secret" || vals["CLIENT_ID"] != "c-secret" {
		t.Fatalf("parsed values: %v", vals)
	}

	// Refusals never leak a secret value.
	for _, tc := range []struct {
		name     string
		provider string
		input    string
		wantSub  string
		forbid   string
	}{
		{name: "demo has no settings", provider: "demo", input: "TENANT_ID=x", wantSub: "no settings"},
		{name: "unknown provider", provider: "bogus", input: "TENANT_ID=x", wantSub: "no settings"},
		{name: "empty text", provider: "m365", input: "\n# only comment\n", wantSub: "no KEY=VALUE"},
		{name: "unknown key never leaks value", provider: "m365",
			input: "TENANT_ID=ok\nCLIENT_SECRET=TOP-SECRET-VALUE\n", wantSub: "CLIENT_SECRET", forbid: "TOP-SECRET-VALUE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateAppSettings(tc.provider, tc.input, tr)
			if err == nil {
				t.Fatal("expected refusal")
			}
			var appErr *AppError
			if !errors.As(err, &appErr) || appErr.Code != "usage" {
				t.Fatalf("expected usage AppError, got %T (%v)", err, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q missing %q", err.Error(), tc.wantSub)
			}
			if tc.forbid != "" && strings.Contains(err.Error(), tc.forbid) {
				t.Fatalf("error %q leaked secret %q", err.Error(), tc.forbid)
			}
		})
	}
}

func TestReadSettingsLines(t *testing.T) {
	got, err := ReadSettingsLines(strings.NewReader("TENANT_ID=t\nCLIENT_ID=c\n"), false, "Prompt", nil, nil)
	if err != nil || got != "TENANT_ID=t\nCLIENT_ID=c\n" {
		t.Fatalf("non-TTY: got %q err=%v", got, err)
	}

	// Values are never echoed to stderr.
	var stderr bytes.Buffer
	inputs := []string{"TENANT_ID=t-secret", "CLIENT_ID=c-secret", ""}
	idx := 0
	got, err = ReadSettingsLines(nil, true, "Type KEY=VALUE lines:", &stderr, func() (string, error) {
		line := inputs[idx]
		idx++
		return line, nil
	})
	if err != nil || got != "TENANT_ID=t-secret\nCLIENT_ID=c-secret" {
		t.Fatalf("TTY: got %q err=%v", got, err)
	}
	if stderr.String() != "Type KEY=VALUE lines:\n" {
		t.Fatalf("stderr: %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "t-secret") {
		t.Fatal("stderr leaked secret")
	}

	stderr.Reset()
	idx = 0
	eofInputs := []string{"TENANT_ID=t"}
	got, err = ReadSettingsLines(nil, true, "Prompt", &stderr, func() (string, error) {
		if idx < len(eofInputs) {
			s := eofInputs[idx]
			idx++
			return s, io.EOF
		}
		return "", io.EOF
	})
	if err != nil || got != "TENANT_ID=t" {
		t.Fatalf("TTY EOF: got %q err=%v", got, err)
	}
}

func TestResolveConnectionTarget(t *testing.T) {
	tr := testTranslator(t)
	iniText := `
[space.pro]
category = work
active = 1

[space.perso]
category = personal
active = 1

[account.work_m365]
space = pro
provider = m365
active = 1

[account.gmail_one]
space = perso
provider = gmail
folder = ~/gmail-one
active = 1

[account.gmail_two]
space = perso
provider = gmail
folder = ~/gmail-two
active = 1
`
	conf, err := ParseINI([]byte(iniText))
	if err != nil {
		t.Fatalf("ParseINI: %v", err)
	}
	StoredValues(conf)

	target, err := ResolveConnectionTarget(conf, AccountFilter{}, tr)
	if err != nil || target.Provider != "m365" || target.Account == nil || target.Account.Slug != "work_m365" || target.HasFilter {
		t.Fatalf("default: %+v err=%v", target, err)
	}

	target, err = ResolveConnectionTarget(conf, AccountFilter{Account: "gmail_two"}, tr)
	if err != nil || target.Provider != "gmail" || VaultAccountSlug(target.Account) != "gmail_two" || !target.HasFilter {
		t.Fatalf("explicit account: %+v err=%v", target, err)
	}
	if VaultAccountSlug(&Compte{Provider: "m365", Slug: "x", CredFolder: "/tmp/x"}) != "" {
		t.Fatal("VaultAccountSlug only applies to gmail")
	}

	_, err = ResolveConnectionTarget(conf, AccountFilter{Connector: "gmail"}, tr)
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != "reference_ambigue" {
		t.Fatalf("expected reference_ambigue, got %v", err)
	}

	_, err = ResolveConnectionTarget(conf, AccountFilter{Space: "unknown"}, tr)
	if !errors.As(err, &appErr) || appErr.Code != "introuvable" || !strings.Contains(appErr.Reason, "visum space list") {
		t.Fatalf("expected introuvable pointing to visum space list, got %v", err)
	}

	_, err = ResolveConnectionTarget(conf, AccountFilter{Space: "pro", Tool: "gcal"}, tr)
	if !errors.As(err, &appErr) || appErr.Code != "introuvable" || strings.Contains(appErr.Reason, "visum space list") {
		t.Fatalf("expected no_active_account_matches for known space, got %v", err)
	}

	target, err = ResolveConnectionTarget(conf, AccountFilter{Connector: "bogus"}, tr)
	if err != nil || target.Provider != "bogus" || target.Account != nil || !target.HasFilter {
		t.Fatalf("unknown connector: %+v err=%v", target, err)
	}
}

func TestLegacyCredentialFiles(t *testing.T) {
	conf, err := ParseINI([]byte(`
[account.g1]
provider = gmail
folder = ~/creds/g1
`))
	if err != nil {
		t.Fatalf("ParseINI: %v", err)
	}
	files := LegacyCredentialFiles(SystemLinux, map[string]string{"VISUM_IMAP_ENV": "/custom/imap.env"}, "/home/u", conf,
		func(p string) string { return strings.Replace(p, "~", "/home/u", 1) })
	if len(files) != 7 {
		t.Fatalf("expected 7 entries, got %d: %+v", len(files), files)
	}
	if files[0].Path != "/home/u/.config/m365/app.env" ||
		files[1].Path != "/home/u/.config/m365/token.json" ||
		files[2].Path != "/home/u/.config/assistant/gmail/app.env" ||
		files[3].Path != "/home/u/.config/assistant/gmail/token.json" ||
		files[4].Path != "/custom/imap.env" || !files[4].Upper ||
		files[5].Account != "g1" || files[5].Path != "/home/u/creds/g1/app.env" ||
		files[6].Account != "g1" || files[6].Path != "/home/u/creds/g1/token.json" {
		t.Fatalf("unexpected legacy files: %+v", files)
	}
}

func TestValidateAppSettingsSendMode(t *testing.T) {
	tr := testTranslator(t)

	for input, stored := range map[string]string{
		"SEND_MODE=draft":     "brouillon", //nolint:misspell // stored setting value
		"send_mode= Draft ":   "brouillon", //nolint:misspell // stored setting value
		"SEND_MODE=DIRECT":    "direct",
		"SEND_MODE=":          "",
		"SEND_MODE=\"draft\"": "brouillon", //nolint:misspell // stored setting value
	} {
		values, err := ValidateAppSettings("gmail", input, tr)
		if err != nil {
			t.Fatalf("%q refused: %v", input, err)
		}
		if got, present := values["ENVOI"]; !present || got != stored || len(values) != 1 {
			t.Fatalf("%q stored as %v, want ENVOI=%q", input, values, stored)
		}
	}

	for _, tc := range []struct {
		provider, input string
		want            []string
		forbid          string
	}{
		{"gmail", "ENVOI=direct", []string{"ENVOI", "SEND_MODE"}, ""},
		{"gmail", "envoi=", []string{"ENVOI", "SEND_MODE"}, ""},
		{"gmail", "SEND_MODE=brouillon", []string{"SEND_MODE", "draft", "direct"}, "brouillon"}, //nolint:misspell // refused old value
		{"gmail", "SEND_MODE=TOP-SECRET", []string{"SEND_MODE", "draft", "direct"}, "TOP-SECRET"},
		{"gmail", "BOGUS=x", []string{"BOGUS", "SEND_MODE"}, "ENVOI"},
		{"m365", "SEND_MODE=direct", []string{"SEND_MODE", "TENANT_ID"}, ""},
	} {
		values, err := ValidateAppSettings(tc.provider, tc.input, tr)
		var appErr *AppError
		if values != nil || !errors.As(err, &appErr) || appErr.Code != "usage" {
			t.Fatalf("%q: expected a usage refusal and nothing to store, got %v %v", tc.input, values, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%q: refusal %q misses %q", tc.input, err.Error(), want)
			}
		}
		if tc.forbid != "" && strings.Contains(err.Error(), tc.forbid) {
			t.Fatalf("%q: refusal %q contains %q", tc.input, err.Error(), tc.forbid)
		}
	}
}
