package core

import (
	"reflect"
	"testing"
)

// TestFrenchReasons holds the answers of `francais.raisons` on the same texts.
func TestFrenchReasons(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"", []string{}},
		{"   ", []string{}},
		{"Nothing to say here", []string{}},
		{"erreur.preflight.introuvable", []string{}},
		{"café", []string{"accent"}},
		{"le chat des voisins", []string{"function words: des, le"}},
		{"le chat", []string{}},
		{"introuvable ici", []string{"words: introuvable"}},
		{"SELECT le, la FROM une table", []string{}},
		{"  update la table des comptes", []string{}},
		{"Selection of des and la", []string{"function words: des, la"}},
		{"use `le la les` and {des du} now", []string{}},
		{"run --avec-les-options now, %s pas", []string{}},
		{"see https://example.com/le/la/les now", []string{}},
		{"l'accord tient", []string{"elision: l'accord"}},
		{"D'ACCORD pour moi, pas de souci", []string{"function words: pas, pour", "elision: d'accord"}},
		{"une_variable des_noms ok now", []string{}},
		{"le2 la3 now here", []string{}},
		{"« quoted »", []string{"accent"}},
		{"ni ici", []string{}},
		{"Aucun message manquant pour le moment", []string{"function words: aucun, le, pour", "words: manquant"}},
		{"don't touch it", []string{}},
		{"c'est ici", []string{"elision: c'est"}},
		{"erreur", []string{}},
		{"erreur lecture", []string{"words: erreur, lecture"}},
		{"qu'elle vienne", []string{"elision: qu'elle"}},
		{"İnconnu ici la", []string{}},
		{"E\u0301tat du compte et du reste", []string{"function words: du, et"}},
		{"on se voit a 10h", []string{}},
	} {
		got := FrenchReasons(c.text)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("FrenchReasons(%q) = %q, want %q", c.text, got, c.want)
		}
		if IsFrench(c.text) != (len(c.want) > 0) {
			t.Errorf("IsFrench(%q) = %v", c.text, IsFrench(c.text))
		}
	}
}
