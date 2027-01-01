package core

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

var formerSettings = map[string]string{
	"general":      "fuseau langue marque_defaut default_country_code access_mode",
	"connecteur":   "module",
	"connecteurs":  "actifs",
	"bridge":       "cmd channel owner_channel owner_author timeout_s",
	"approval":     "verify",
	"checkpoints":  "times days weekly_report weekly_review",
	"case":         "waiting_owner_days",
	"notification": "commande_reveil delai_s plafond_heure mode detach",
	"collecte": "heure_debut heure_fin jours_ouvres_seulement top_mails jours_agenda jours_canaux_equipe " + //nolint:misspell // former French names
		"canaux_equipe_intervalle_min conversation_secondes conversation_minutes reactions_par_passe " +
		"reactions_intervalle_min reactions_jours chats_notes",
	"recherche":     "actif runtime modeles modele threads nice lot pause_ms budget_passe_s timeout_s",
	"preflight":     "qualification_a_chaud collection_freshness_min",
	"apprentissage": "intervalle_jours fenetre_jours plafond cooldown_jours",
	"mail":          "jamais_ecrire extensions_interdites",
	"gmail":         "agendas",
	"base":          "chemin",
	"routage":       "routeur repli commande commande_projets delai_s dossiers poste_principal",
	"welcome":       "extra_file",
	"espace": "nom categorie actif heure_debut heure_fin jours_ouvres_seulement qualification_a_chaud " +
		"chats_notes",
	"compte": "espace provider identifiant envoi_mode actif dossier agendas chats_notes heure_debut heure_fin " +
		"jours_ouvres_seulement qualification_a_chaud mail calendar chat",
}

func newSectionName(former string) string {
	for _, s := range SectionRenames {
		if s.Old == former {
			return s.New
		}
	}
	return former
}

func TestEveryFormerSettingHasExactlyOneEnglishName(t *testing.T) {
	want := map[string][]string{}
	for section, keys := range knownSettings() {
		for key := range keys {
			want[section] = append(want[section], key)
		}
	}
	for section, keys := range dynamicSections {
		want[section] = append(want[section], keys...)
	}
	got := map[string][]string{}
	for section, list := range formerSettings {
		for _, key := range strings.Fields(list) {
			renamed, times := key, 0
			for _, k := range KeyRenames {
				if k.Section == section && k.Old == key {
					renamed, times = k.New, times+1
				}
			}
			if times > 1 {
				t.Errorf("[%s] %s is renamed %d times", section, key, times)
			}
			name := newSectionName(section)
			if slices.Contains(got[name], renamed) {
				t.Errorf("[%s] %s: two former names give it", name, renamed)
			}
			got[name] = append(got[name], renamed)
		}
	}
	for _, m := range []map[string][]string{got, want} {
		for _, keys := range m {
			sort.Strings(keys)
		}
	}
	for section, keys := range want {
		if !slices.Equal(got[section], keys) {
			t.Errorf("[%s]: the table gives %v, the loader knows %v", section, got[section], keys)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the table gives %d sections, the loader knows %d", len(got), len(want))
	}
	for _, k := range KeyRenames {
		if !slices.Contains(strings.Fields(formerSettings[k.Section]), k.Old) {
			t.Errorf("[%s] %s is renamed but was never known", k.Section, k.Old)
		}
	}
}

const frenchFile = "# kept\r\n[general]\r\nfuseau = Europe/Paris\r\nmarque_defaut : marquee\r\n\r\n" +
	"; kept too\r\n[espace.acme]\r\n  # indented\r\nCategorie= Pro\r\nactif = non\r\n" +
	"[compte.acme-mail]\r\nespace = acme\r\nenvoi_mode = brouillon\r\ncheckpoint_times = 9:00\r\n" +
	"[routage]\r\nrouteur = commande\r\ncommande = tool\r\n    --actif = non\r\nunknown_key = x\r\n" +
	"[other]\r\nactif = non\r\n"

const englishFile = "# kept\r\n[general]\r\ntimezone = Europe/Paris\r\ndefault_mark : marked\r\n\r\n" +
	"; kept too\r\n[space.acme]\r\n  # indented\r\ncategory= work\r\nactive = no\r\n" +
	"[account.acme-mail]\r\nspace = acme\r\nsend_mode = draft\r\ncheckpoint_times = 9:00\r\n" +
	"[routing]\r\nrouter = command\r\ncommand = tool\r\n    --actif = non\r\nunknown_key = x\r\n" +
	"[other]\r\nactif = non\r\n"

func TestPlanConfigMigrationRewritesNamesOnly(t *testing.T) {
	m, err := PlanConfigMigration([]byte(frenchFile))
	if err != nil || len(m.Conflicts) > 0 {
		t.Fatalf("plan: %v %v", err, m.Conflicts)
	}
	if string(m.Output) != englishFile {
		t.Errorf("rewrite:\n%q\nwant\n%q", m.Output, englishFile)
	}
	again, err := PlanConfigMigration(m.Output)
	if err != nil || again.Pending() || string(again.Output) != englishFile {
		t.Errorf("a second pass must change nothing: %v %v", err, again.Changes)
	}
}

func TestPlanConfigMigrationRefusesBothNames(t *testing.T) {
	for _, file := range []string{
		"[general]\nlangue = fr\nlanguage = en\n",
		"[notification]\ndelai_s = 3\ntimeout_s = 4\n",
		"[collecte]\nheure_debut = 8\n[collect]\nheure_fin = 20\n", //nolint:misspell // former French names
		"[space.acme]\nname = A\n[espace.acme]\nnom = B\n",
	} {
		m, err := PlanConfigMigration([]byte(file))
		if err != nil {
			t.Fatalf("%q: %v", file, err)
		}
		if len(m.Conflicts) == 0 || m.Output != nil || !m.Pending() {
			t.Errorf("%q must be refused: %+v", file, m)
		}
	}
}

func TestPlanConfigMigrationRefusesAFrenchValueUnderAnEnglishName(t *testing.T) {
	for _, file := range []string{
		"[account.a]\nsend_mode = brouillon\n", "[space.a]\nactive = non\n", "[space.a]\ncategory = perso\n",
		"[search]\nactive = NON\n", "[general]\ndefault_mark = marquee\n",
	} {
		m, err := PlanConfigMigration([]byte(file))
		if err != nil || len(m.Changes) != 1 || m.Changes[0].Kind != ConfigValueChange {
			t.Errorf("%q: %v %+v", file, err, m.Changes)
		}
	}
}

func TestStoredValuesKeepsTheWordsOfTheDatabase(t *testing.T) {
	f, err := ParseINI([]byte("[general]\ndefault_mark = Marked\n[space.a]\ncategory = personal\nactive = no\n" +
		"[account.b]\nsend_mode = draft\n[routing]\nrouter = command\nfallback = base\n"))
	if err != nil {
		t.Fatal(err)
	}
	StoredValues(f)
	for _, c := range [][3]string{
		{"general", KeyDefaultMark, "marquee"}, {"space.a", KeyCategory, "perso"}, {"space.a", KeyActive, "no"},
		{"account.b", KeySendMode, "brouillon"}, {"routing", KeyRouter, "commande"}, {"routing", KeyFallback, "base"},
	} {
		if got := f.Opt(c[0], c[1]); got != c[2] {
			t.Errorf("[%s] %s = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
