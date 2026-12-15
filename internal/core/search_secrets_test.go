// Unit tests of the secret masking (ported from the masking cases of tests/test_lot_n16.py): labeled
// values, bearer values, recognized tokens, connection strings, long runs, identifiers, and the ordinary
// words that stay. Token-shaped fixtures are built by concatenation so no line of this file reads as a
// credential.

package core

import (
	"strings"
	"testing"
)

func TestMaskSecretsLabelledValues(t *testing.T) {
	labels := []string{"mot de passe", "Mot de passe", "password", "passwd", "pwd", "mdp", "MDP", "pass", "token", "secret", "api key", "api_key", "apikey", "clé API", "cle api"} //nolint:misspell // label words of the cases, shared with Python
	for _, label := range labels {
		for _, sep := range []string{" : ", ": ", "=", " = "} {
			value := "Tr0ub4" + "dor&3"
			got := MaskSecrets(label + sep + value + " merci")
			want := label + sep + SecretMask + " merci"
			if got != want {
				t.Errorf("label %q sep %q: got %q want %q", label, sep, got, want)
			}
		}
	}
	cases := map[string]string{
		"le mot de passe est Sup3rSecret":                 "le mot de passe est " + SecretMask, //nolint:misspell // cases shared with Python
		"password is: abc123":                             "password is: " + SecretMask,
		"mdp Abc12345":                                    "mdp " + SecretMask,
		"Mot de passe temporaire : T3mp!":                 "Mot de passe temporaire : " + SecretMask, //nolint:misspell // cases shared with Python
		"mdp : 'abc123'.":                                 "mdp : '" + SecretMask + "'.",
		"Le mot de passe (Abc123) ok":                     "Le mot de passe (" + SecretMask + ") ok", //nolint:misspell // cases shared with Python
		"**mdp** : zzz":                                   "**mdp** : " + SecretMask,
		"identifiant : jkervadec mot de passe : Abc123!x": "identifiant : jkervadec mot de passe : " + SecretMask, //nolint:misspell // cases shared with Python
	}
	for given, want := range cases {
		if got := MaskSecrets(given); got != want {
			t.Errorf("mask %q: got %q want %q", given, got, want)
		}
	}
}

func TestMaskSecretsUnicodeSpaces(t *testing.T) {
	// A no-break space before the colon and a paragraph separator between the label and its value are
	// whitespace for the patterns, as Python reads them.
	if got := MaskSecrets("mot de passe\u00a0: abc12345 merci"); got != "mot de passe\u00a0: "+SecretMask+" merci" { //nolint:misspell // case shared with Python
		t.Errorf("no-break space: got %q", got)
	}
	got := MaskSecrets("password:\u2029abc12345 then open the page")
	if strings.Contains(got, "abc12345") || !strings.Contains(got, "open the page") {
		t.Errorf("separator value: got %q", got)
	}
}

func TestMaskSecretsAlreadyMaskedAndIdempotent(t *testing.T) {
	if got := MaskSecrets("mdp : " + SecretMask); got != "mdp : "+SecretMask {
		t.Errorf("already masked changed: %q", got)
	}
	text := "identifiant : jkervadec mot de passe : Abc123!x" //nolint:misspell // case shared with Python
	once := MaskSecrets(text)
	if twice := MaskSecrets(once); twice != once {
		t.Errorf("not idempotent: once %q twice %q", once, twice)
	}
}

func TestMaskSecretsIdentifiers(t *testing.T) {
	cases := map[string]string{
		"login: bob / Zz9!kQ2w":               "login: bob / " + SecretMask,
		"identifiant : jkervadec / Pass1234!": "identifiant : jkervadec / " + SecretMask, //nolint:misspell // cases shared with Python
		"user: bob, merci":                    "user: bob, merci",
		"login: bob / merci":                  "login: bob / merci",
		"je vais venir aux ateliers":          "je vais venir aux ateliers",
	}
	for given, want := range cases {
		if got := MaskSecrets(given); got != want {
			t.Errorf("mask %q: got %q want %q", given, got, want)
		}
	}
}

func TestMaskSecretsOrdinaryWordsStay(t *testing.T) {
	for _, text := range []string{
		"le mot de passe de la box change", //nolint:misspell // cases shared with Python
		"pass the salt",
		"mot de passe est le même",             //nolint:misspell // cases shared with Python
		"sans mot de passe",                    //nolint:misspell // case shared with Python
		"on se retrouve demain pour le comité", //nolint:misspell // case shared with Python
		"", "Réunion famille dimanche",         //nolint:misspell // cases shared with Python
	} {
		if got := MaskSecrets(text); got != text {
			t.Errorf("ordinary text changed: %q -> %q", text, got)
		}
	}
	// An assumed false positive: a label followed by an ordinary word without a separator is masked.
	if got := MaskSecrets("secret professionnel"); !strings.Contains(got, SecretMask) { //nolint:misspell // case shared with Python
		t.Errorf("labeled value not masked: %q", got)
	}
}

func TestMaskSecretsBearerAndTokens(t *testing.T) {
	cases := map[string]string{
		"Authorization: Bearer abcdefghij1234": "Authorization: Bearer " + SecretMask,
		"bearer abcdefghij1234":                "bearer " + SecretMask,
	}
	for given, want := range cases {
		if got := MaskSecrets(given); got != want {
			t.Errorf("mask %q: got %q want %q", given, got, want)
		}
	}
	jwt := "eyJ" + "hbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdef-ghi"
	jwtShort := "eyJ" + "hbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0"
	sk := "sk-" + "abcdefghijklmnopqrstuvwx"
	gh := "gh" + "p_abcdefghijklmnopqrstuvwxyz0123"
	aws := "AK" + "IAABCDEFGHIJKLMNOP"
	tokens := []string{jwt, jwtShort, sk, gh, aws,
		"xoxb-1234567890-abcdefghij", "xoxa-1234567890-abcdefghij", "xoxp-1234567890-abcdefghij"}
	for _, token := range tokens {
		given := "voici " + token + " fin"
		want := "voici " + SecretMask + " fin"
		if got := MaskSecrets(given); got != want {
			t.Errorf("token %q: got %q want %q", token, got, want)
		}
	}
}

func TestMaskSecretsLongRuns(t *testing.T) {
	hexRun := strings.Repeat("a3f9c2b1", 4) + "d7e8f9a0b1c2d"
	mixedRun := "Abcdef0123456789ABCDEFghijkl0123456789ab"
	cases := map[string]string{
		"clé " + hexRun + " ok":                              "clé " + SecretMask + " ok", //nolint:misspell // case shared with Python
		"x " + mixedRun + " y":                               "x " + SecretMask + " y",
		"court a3f9c2b1d4e5f607 ok":                          "court a3f9c2b1d4e5f607 ok",
		"slug reunion-comite-pilotage-budget-annuel-2026 ok": "slug reunion-comite-pilotage-budget-annuel-2026 ok",
	}
	for given, want := range cases {
		if got := MaskSecrets(given); got != want {
			t.Errorf("mask %q: got %q want %q", given, got, want)
		}
	}
}

func TestMaskSecretsAddressesAndPathsStay(t *testing.T) {
	hexRun := strings.Repeat("Abcdef0123456789ABCDEF0123456789", 1)
	for _, text := range []string{
		"voir https://sp.exemple.com/files/" + hexRun + "abcdef ok",
		"/home/u/" + hexRun + "abcdef.pdf",
		"https://x.fr/" + strings.Repeat("a3f9c2b1d4e5f60718293a4b5c6d7e8f9a0b1c2d", 1),
	} {
		if got := MaskSecrets(text); got != text {
			t.Errorf("address changed: %q -> %q", text, got)
		}
	}
}

func TestMaskSecretsConnectionStrings(t *testing.T) {
	cases := map[string]string{
		"postgres://admin:Hunter22@db.exemple.com:5432/x": "postgres://admin:" + SecretMask + "@db.exemple.com:5432/x",
		"https://u:pw@h/p":                "https://u:" + SecretMask + "@h/p",
		"https://exemple.com:8080/chemin": "https://exemple.com:8080/chemin",
	}
	for given, want := range cases {
		if got := MaskSecrets(given); got != want {
			t.Errorf("mask %q: got %q want %q", given, got, want)
		}
	}
}

func TestMaskSecretsSeveralInOneText(t *testing.T) {
	value := "Zz9!k" + "Q2w"
	text := "login: bob / " + value + " et token: abcdef puis mdp=zzz"
	got := MaskSecrets(text)
	for _, leak := range []string{value, "abcdef", "zzz"} {
		if strings.Contains(got, leak) {
			t.Errorf("secret %q leaks in %q", leak, got)
		}
	}
	if !strings.Contains(got, "login: bob") {
		t.Errorf("identifier lost in %q", got)
	}
}
