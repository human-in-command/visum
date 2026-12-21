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
	if !IsKnownVaultProvider("m365") || IsKnownVaultProvider("slack") {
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

	// Negative tests: unknown provider, empty input, unknown key (never leak secret value).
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
	// Non-TTY reads the full stream.
	got, err := ReadSettingsLines(strings.NewReader("TENANT_ID=t\nCLIENT_ID=c\n"), false, "Prompt", nil, nil)
	if err != nil || got != "TENANT_ID=t\nCLIENT_ID=c\n" {
		t.Fatalf("non-TTY: got %q err=%v", got, err)
	}

	// TTY writes prompt once to stderr and stops on blank line without echoing values.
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

	// TTY handles EOF cleanly.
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
[espace.pro]
categorie = pro
actif = 1

[espace.perso]
categorie = perso
actif = 1

[compte.work_m365]
espace = pro
provider = m365
actif = 1

[compte.gmail_one]
espace = perso
provider = gmail
dossier = ~/gmail-one
actif = 1

[compte.gmail_two]
espace = perso
provider = gmail
dossier = ~/gmail-two
actif = 1
`
	conf, err := ParseINI([]byte(iniText))
	if err != nil {
		t.Fatalf("ParseINI: %v", err)
	}

	// Default chooses first active account.
	target, err := ResolveConnectionTarget(conf, AccountFilter{}, tr)
	if err != nil || target.Provider != "m365" || target.Account == nil || target.Account.Slug != "work_m365" || target.HasFilter {
		t.Fatalf("default: %+v err=%v", target, err)
	}

	// Explicit account selects gmail_two and sets VaultAccountSlug.
	target, err = ResolveConnectionTarget(conf, AccountFilter{Account: "gmail_two"}, tr)
	if err != nil || target.Provider != "gmail" || VaultAccountSlug(target.Account) != "gmail_two" || !target.HasFilter {
		t.Fatalf("explicit account: %+v err=%v", target, err)
	}
	if VaultAccountSlug(&Compte{Provider: "m365", Slug: "x", CredFolder: "/tmp/x"}) != "" {
		t.Fatal("VaultAccountSlug only applies to gmail")
	}

	// Ambiguous connector with two gmail accounts fails with reference_ambigue.
	_, err = ResolveConnectionTarget(conf, AccountFilter{Connector: "gmail"}, tr)
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != "reference_ambigue" {
		t.Fatalf("expected reference_ambigue, got %v", err)
	}

	// Filter with an unknown space fails with introuvable pointing to `visum space list`.
	_, err = ResolveConnectionTarget(conf, AccountFilter{Space: "unknown"}, tr)
	if !errors.As(err, &appErr) || appErr.Code != "introuvable" || !strings.Contains(appErr.Reason, "visum space list") {
		t.Fatalf("expected introuvable pointing to visum space list, got %v", err)
	}

	// Filter with a known space and an unmatched tool keeps no_active_account_matches.
	_, err = ResolveConnectionTarget(conf, AccountFilter{Space: "pro", Tool: "gcal"}, tr)
	if !errors.As(err, &appErr) || appErr.Code != "introuvable" || strings.Contains(appErr.Reason, "visum space list") {
		t.Fatalf("expected no_active_account_matches for known space, got %v", err)
	}

	// Unknown connector passes through as explicit provider name without account.
	target, err = ResolveConnectionTarget(conf, AccountFilter{Connector: "bogus"}, tr)
	if err != nil || target.Provider != "bogus" || target.Account != nil || !target.HasFilter {
		t.Fatalf("unknown connector: %+v err=%v", target, err)
	}
}

func TestLegacyCredentialFiles(t *testing.T) {
	conf, err := ParseINI([]byte(`
[compte.g1]
provider = gmail
dossier = ~/creds/g1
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
