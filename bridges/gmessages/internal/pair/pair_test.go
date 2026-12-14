package pair

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/human-in-command/visum/bridges/gmessages/internal/bridge"
)

func samplePairedAuthData() *libgm.AuthData {
	ad := libgm.NewAuthData()
	ad.Browser = &gmproto.Device{SourceID: "browser-device"}
	ad.Mobile = &gmproto.Device{SourceID: "owner@example.invalid"}
	ad.TachyonAuthToken = []byte("sample-tachyon-token")
	ad.DestRegID = [16]byte{1, 2, 3, 4}
	ad.PairingID = [16]byte{5, 6, 7, 8}
	ad.SetCookies(map[string]string{
		"SID":     "s1",
		"HSID":    "h1",
		"OSID":    "o1",
		"SSID":    "ss1",
		"APISID":  "a1",
		"SAPISID": "sa1",
	})
	return ad
}

func TestReauthOfflineValidationGuards(t *testing.T) {
	ctx := context.Background()
	var out, errBuf bytes.Buffer

	if err := Reauth(ctx, ReauthOptions{CookiesFile: "-", Stdout: &out, Stderr: &errBuf}); err == nil {
		t.Error("expected error when SessionPath is empty")
	}
	if err := Reauth(ctx, ReauthOptions{SessionPath: filepath.Join(t.TempDir(), "s.json"), Stdout: &out, Stderr: &errBuf}); err == nil {
		t.Error("expected error when CookiesFile is empty")
	}
	if err := Reauth(ctx, ReauthOptions{
		SessionPath: filepath.Join(t.TempDir(), "missing.json"),
		CookiesFile: "-",
		Stdin:       strings.NewReader("{}"),
		Stdout:      &out,
		Stderr:      &errBuf,
	}); err == nil {
		t.Error("expected error when session file does not exist")
	}

	// Incomplete / non-paired session must be rejected before reading cookies or touching network.
	incompletePath := filepath.Join(t.TempDir(), "incomplete.json")
	if err := bridge.SaveSession(incompletePath, libgm.NewAuthData()); err != nil {
		t.Fatalf("SaveSession incomplete: %v", err)
	}
	if err := Reauth(ctx, ReauthOptions{
		SessionPath: incompletePath,
		CookiesFile: "-",
		Stdin:       strings.NewReader("{}"),
		Stdout:      &out,
		Stderr:      &errBuf,
	}); err == nil || !strings.Contains(err.Error(), "pair") {
		t.Errorf("incomplete session Reauth error = %v, want guidance to run pair", err)
	}

	// Paired session missing Mobile.SourceID must fail closed (cannot verify account identity).
	noSourceID := samplePairedAuthData()
	noSourceID.Mobile = &gmproto.Device{SourceID: ""}
	noSourcePath := filepath.Join(t.TempDir(), "no-source-id.json")
	if err := bridge.SaveSession(noSourcePath, noSourceID); err != nil {
		t.Fatalf("SaveSession no-source-id: %v", err)
	}
	if err := Reauth(ctx, ReauthOptions{
		SessionPath: noSourcePath,
		CookiesFile: "-",
		Stdin:       strings.NewReader("{}"),
		Stdout:      &out,
		Stderr:      &errBuf,
	}); err == nil || !strings.Contains(err.Error(), "pair") {
		t.Errorf("empty Mobile.SourceID Reauth error = %v, want rejection", err)
	}

	// Valid paired session: reject incomplete cookies without leaking canary value.
	sessPath := filepath.Join(t.TempDir(), "session.json")
	if err := bridge.SaveSession(sessPath, samplePairedAuthData()); err != nil {
		t.Fatalf("SaveSession paired: %v", err)
	}
	canary := "CANARY_REAUTH_COOKIE_SECRET_999"
	err := Reauth(ctx, ReauthOptions{
		SessionPath: sessPath,
		CookiesFile: "-",
		Stdin:       strings.NewReader(`{"SID":"` + canary + `"}`),
		Stdout:      &out,
		Stderr:      &errBuf,
	})
	if err == nil {
		t.Fatal("expected error for incomplete cookies")
	}
	if strings.Contains(err.Error(), canary) {
		t.Errorf("Reauth error leaked cookie secret: %v", err)
	}

	// Reject world-readable cookies file on Unix.
	if runtime.GOOS != "windows" {
		loosePath := filepath.Join(t.TempDir(), "loose-cookies.json")
		if err := os.WriteFile(loosePath, []byte(`{"SID":"s1"}`), 0o644); err != nil {
			t.Fatalf("write loose cookies: %v", err)
		}
		if err := Reauth(ctx, ReauthOptions{
			SessionPath: sessPath,
			CookiesFile: loosePath,
			Stdout:      &out,
			Stderr:      &errBuf,
		}); err == nil {
			t.Error("Reauth accepted 0644 cookies file, want error")
		}
	}
}

func TestVerifyReauthAccountEmail(t *testing.T) {
	if err := verifyReauthAccountEmail("owner@example.invalid", "OWNER@EXAMPLE.INVALID"); err != nil {
		t.Errorf("same account (case-insensitive) failed: %v", err)
	}
	if err := verifyReauthAccountEmail("owner@example.invalid", "other@example.invalid"); err == nil {
		t.Error("different account accepted, want error")
	} else if strings.Contains(err.Error(), "example.invalid") {
		t.Errorf("account mismatch error leaked email address: %v", err)
	}
	if err := verifyReauthAccountEmail("owner@example.invalid", ""); err == nil {
		t.Error("empty actual email accepted, want error")
	}
	if err := verifyReauthAccountEmail("", "owner@example.invalid"); err == nil {
		t.Error("empty expected Mobile.SourceID accepted (fail-open), want error")
	}
	if err := verifyReauthAccountEmail("   ", "owner@example.invalid"); err == nil {
		t.Error("whitespace expected Mobile.SourceID accepted (fail-open), want error")
	}
}
