//nolint:misspell // the internal scope vocabulary shared with Python is French, byte for byte
package main

import (
	"testing"
)

func TestConvertScopeToken(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"person:3", "personne:3"},
		{"case:1", "dossier:1"},
		{"topic:2", "sujet:2"},
		{"channel:4", "canal:4"},
		{"attachment:12", "piece:12"},
		{"message:5", "message:5"},
		{"person:x", "personne:x"},
		{"person:3:x", "personne:3:x"},
		{"nope:1", "nope:1"},
		{"person", "person"},
		{"person:0", "personne:0"},
	}
	for _, c := range cases {
		converted, err := convertScopeToken(c.input)
		if err != nil {
			t.Fatalf("%q: unexpected refusal: %v", c.input, err)
		}
		if converted != c.want {
			t.Errorf("%q: got %q, want %q", c.input, converted, c.want)
		}
	}
}

func TestConvertScopeTokenInternalWord(t *testing.T) {
	cases := []struct {
		input  string
		valeur string
		choix  string
	}{
		{"personne:3", "personne", "person"},
		{"dossier:1", "dossier", "case"},
		{"sujet:2", "sujet", "topic"},
		{"canal:4", "canal", "channel"},
		{"piece:12", "piece", "attachment"},
	}
	for _, c := range cases {
		_, err := convertScopeToken(c.input)
		if err == nil {
			t.Fatalf("%q: an internal scope word must be refused", c.input)
		}
		want := "invalid value '" + c.valeur + "' (choose from: " + c.choix + ")"
		if err.Error() != want {
			t.Errorf("%q: refusal %q, want %q", c.input, err.Error(), want)
		}
	}
}

func TestConvertPairsStyleFields(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"address_form=formal_address", "tutoiement=vous"},
		{"register=formal", "registre=formel"},
		{"length=medium", "longueur=moyenne"},
		{"trust=medium", "confiance=moyenne"},
		{"address_form=formal_address;register=formal;notes=Keep me", "tutoiement=vous;registre=formel;notes=Keep me"},
	}
	for _, c := range cases {
		converted, err := convertPairs(c.input)
		if err != nil {
			t.Fatalf("%q: unexpected refusal: %v", c.input, err)
		}
		if converted != c.want {
			t.Errorf("%q: got %q, want %q", c.input, converted, c.want)
		}
	}
	if _, err := convertPairs("tutoiement=vous"); err == nil {
		t.Fatal("legacy French key tutoiement must be refused")
	}
}

func TestConvertPairsMandateLineKeys(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"person=alice;send=proposal;mark=marked", "personne=alice;envoi=proposition;marque=marquee"},
		{"channel-type=one_on_one_chat;send=auto;mark=ninja;marked-text=Bot", "canal-type=chat_1a1;envoi=auto;marque=ninja;texte-marque=Bot"},
		{"channel=1;group=team;topic=budget;send=never", "canal=1;groupe=team;sujet=budget;envoi=jamais"},
	}
	for _, c := range cases {
		converted, err := convertPairs(c.input)
		if err != nil {
			t.Fatalf("%q: unexpected refusal: %v", c.input, err)
		}
		if converted != c.want {
			t.Errorf("%q: got %q, want %q", c.input, converted, c.want)
		}
	}
	for _, legacy := range []string{
		"personne=alice",
		"envoi=auto",
		"canal=1",
		"marque=marked",
		"canal-type=notes",
		"texte-marque=Bot",
		"groupe=team",
		"sujet=budget",
	} {
		if _, err := convertPairs(legacy); err == nil {
			t.Errorf("legacy French key %q must be refused", legacy)
		}
	}
}
