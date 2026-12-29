//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

type TrialTableAction int

const (
	TrialTableKept TrialTableAction = iota + 1
	TrialTableEmptied
	TrialTableScrubbed
)

var trialTables = map[TrialTableAction][]string{
	TrialTableKept: {
		"agenda_lien", "canal", "canal_garde", "canal_membre", "client_key_reach", "collection_gap",
		"collection_gap_wakeup", "compte", "confiance", "decision", "depot", "depot_agent", "depot_poste",
		"dossier", "dossier_etat", "dossier_personne", "element_origine", "embedding", "embedding_etat",
		"embedding_objet", "embedding_passage", "envoi", "espace", "evenement", "evenement_participant",
		"fait_personne", "follow_condition", "follow_rule", "fusion_personne", "groupe", "groupe_membre",
		"identite", "journal", "journal_personne", "lecon", "lien", "mail_list", "mandat", "mandat_etat",
		"message", "message_cjk_dirty", "message_cjk_fts", "message_cjk_fts_config", "message_cjk_fts_content",
		"message_cjk_fts_data", "message_cjk_fts_docsize", "message_cjk_fts_idx", "message_destinataire", "message_fts",
		"message_fts_config", "message_fts_data", "message_fts_docsize", "message_fts_idx", "message_mail",
		"message_reaction", "message_statut", "note",
		"parole", "parole_usage", "personne", "personne_alias", "personne_distincte", "personne_sujet", "piece",
		"preflight", "proposition", "qualification_differee", "regle_mode", "regle_urgence", "relation",
		"reponse_titulaire", "reunion_decision", "reveil_message", "rule", "rule_shown", "rule_target",
		"signal_apprentissage", "style_titulaire", "sujet", "sujet_depot", "sujet_espace", "wake_pace",
	},
	TrialTableEmptied: {
		"client_key_checkpoint", "client_key_wake", "message_claim", "message_key_follow", "piece_fichier",
		"secret", "wake_subscription",
	},
	TrialTableScrubbed: {
		"client_key", "curseur", "historique", "mail_mark", "passe", "reglage", "reveil",
	},
}

var TrialCursorSystems = []string{"accueil_revue", "agenda", "apprentissage", "assistant", HistorySystem, "reactions"}

func TrialActionOf(table string) (TrialTableAction, bool) {
	for action, tables := range trialTables {
		if slices.Contains(tables, table) {
			return action, true
		}
	}
	return 0, false
}

func TrialTables(action TrialTableAction) []string {
	return slices.Clone(trialTables[action])
}

func UnclassifiedTrialTables(tables []string) []string {
	out := []string{}
	for _, table := range tables {
		if _, known := TrialActionOf(table); !known && !strings.HasPrefix(table, "sqlite_") {
			out = append(out, table)
		}
	}
	sort.Strings(out)
	return out
}

func TrialCopyName(t time.Time) string {
	return "visum-trial-" + t.UTC().Format("20060102-1504") + ".db"
}

func FreeTrialCopyName(t time.Time, taken func(name string) bool) string {
	name := TrialCopyName(t)
	for n := 2; taken(name); n++ {
		if n > backupsPerMinute {
			return ""
		}
		name = fmt.Sprintf("%s_%02d.db", strings.TrimSuffix(TrialCopyName(t), ".db"), n)
	}
	return name
}
