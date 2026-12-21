// Pure tests of the client keys: generation, hashing, and verification against the stored hash.

package core

import (
	"errors"
	"strings"
	"testing"
)

func TestGenerateClientKeyMakesDistinctKeys(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		plain, prefix, hash, err := GenerateClientKey()
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if !strings.HasPrefix(plain, "vk_") {
			t.Errorf("key %q does not start with vk_", plain)
		}
		// 32 bytes base64url without padding are 43 characters, after the prefix
		if got := len(plain) - len("vk_"); got != 43 {
			t.Errorf("key body: %d characters, want 43", got)
		}
		if strings.ContainsAny(plain[len("vk_"):], "+/=") {
			t.Errorf("key %q is not base64url without padding", plain)
		}
		if prefix != plain[len("vk_"):len("vk_")+8] {
			t.Errorf("prefix %q is not the start of the key", prefix)
		}
		if hash != HashClientKey(plain) {
			t.Errorf("hash %q is not the hash of the key", hash)
		}
		if seen[plain] {
			t.Errorf("key %q was generated twice", plain)
		}
		seen[plain] = true
	}
}

func TestHashClientKeyMatchesSHA256(t *testing.T) {
	if got := HashClientKey("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("hash of abc: got %s", got)
	}
	if got := HashClientKey("vk_fixed-test-key"); got != "f5c521444b98bfdfe8ab88b23f4220799a0b1974ec7bcd4c2ec1fca44c4de679" {
		t.Errorf("hash of the fixed key: got %s", got)
	}
	if got := HashClientKey(""); got != HashClientKey("") || got == "" {
		t.Errorf("hash of the empty key: got %s", got)
	}
}

func TestVerifyClientKey(t *testing.T) {
	plain, _, hash, err := GenerateClientKey()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if err := VerifyClientKey(plain, hash, ""); err != nil {
		t.Errorf("verify a fresh key: %v", err)
	}
	codeOf := func(err error) string {
		t.Helper()
		var failure *AppError
		if !errors.As(err, &failure) {
			t.Fatalf("not an AppError: %v", err)
		}
		return failure.Code
	}
	if got := codeOf(VerifyClientKey("", hash, "")); got != "client_key_required" {
		t.Errorf("an empty key: got %q, want client_key_required", got)
	}
	for _, c := range []struct {
		name                 string
		plain, hash, revoked string
	}{
		{"a wrong key", "vk_another-key", hash, ""},
		{"a wrong hash", plain, HashClientKey("vk_other"), ""},
		{"an empty hash", plain, "", ""},
		{"a revoked key", plain, hash, "2026-12-14T09:00:00Z"},
	} {
		if got := codeOf(VerifyClientKey(c.plain, c.hash, c.revoked)); got != "client_key_invalid" {
			t.Errorf("%s: got %q, want client_key_invalid", c.name, got)
		}
	}
}

func TestAuditActor(t *testing.T) {
	for _, c := range []struct {
		name                     string
		base, label, prefix, uid string
		want                     string
	}{
		{"plain, the open-mode default", "assistant", "", "", "", "assistant"},
		{"key only", "assistant", "laptop-agent", "Ab3dEf6h", "", "assistant [key:laptop-agent/Ab3dEf6h]"},
		{"peer uid only", "assistant", "", "", "1001", "assistant [uid:1001]"},
		{"key and peer uid", "code", "ci-runner", "Zy9wXv8u", "1002",
			"code [key:ci-runner/Zy9wXv8u uid:1002]"},
	} {
		if got := AuditActor(c.base, c.label, c.prefix, c.uid); got != c.want {
			t.Errorf("%s: AuditActor(%q, %q, %q, %q) = %q, want %q",
				c.name, c.base, c.label, c.prefix, c.uid, got, c.want)
		}
	}
	// The tag never carries the key itself nor its hash.
	plain, _, hash, err := GenerateClientKey()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	tagged := AuditActor("assistant", "label", KeyPrefix(plain), "1001")
	if strings.Contains(tagged, plain) || strings.Contains(tagged, hash) {
		t.Errorf("the tag carries the key or its hash: %q", tagged)
	}
}
