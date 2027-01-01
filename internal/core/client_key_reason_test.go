package core

import (
	"errors"
	"testing"
)

func TestLocalizeKeyRefusal(t *testing.T) {
	en, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := NewTranslator(LangFrench)
	if err != nil {
		t.Fatal(err)
	}
	reason := func(err error) string {
		var refused *AppError
		if !errors.As(err, &refused) {
			t.Fatalf("not an AppError: %v", err)
		}
		return refused.Reason
	}
	hash := HashClientKey("vk_right")
	cases := map[string]func() error{
		"missing": func() error { return VerifyClientKey("", "", "") },
		"wrong":   func() error { return VerifyClientKey("vk_wrong", hash, "") },
		"unknown": func() error { return VerifyClientKey("vk_unknown", "", "") },
		"revoked": func() error { return VerifyClientKey("vk_right", hash, "2027-01-01T00:00:00Z") },
	}
	for name, refuse := range cases {
		plain := reason(refuse())
		if got := reason(LocalizeKeyRefusal(refuse(), nil)); got != plain {
			t.Errorf("%s without a translator: got %q, want %q", name, got, plain)
		}
		if got := reason(LocalizeKeyRefusal(refuse(), en)); got != plain {
			t.Errorf("%s in English: got %q, want %q", name, got, plain)
		}
		if got := reason(LocalizeKeyRefusal(refuse(), fr)); got == plain {
			t.Errorf("%s in French: still %q", name, got)
		}
	}
	invalid := reason(LocalizeKeyRefusal(cases["wrong"](), fr))
	for _, name := range []string{"unknown", "revoked"} {
		if got := reason(LocalizeKeyRefusal(cases[name](), fr)); got != invalid {
			t.Errorf("%s answers %q, a wrong key %q", name, got, invalid)
		}
	}
	if got := reason(BrakeRefusal(BrakeFacts{KeyRevoked: true}, fr)); got != invalid {
		t.Errorf("a key revoked before the send answers %q, want %q", got, invalid)
	}
}
