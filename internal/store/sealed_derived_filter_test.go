// Pure string-level tests for the derived-text sealed SQL conditions (#695, #352). No database.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func hasBalancedParens(sql string) bool {
	depth := 0
	inQuote := false
	for i := 0; i < len(sql); i++ {
		switch sql[i] {
		case '\'':
			inQuote = !inQuote
		case '(':
			if !inQuote {
				depth++
			}
		case ')':
			if !inQuote {
				depth--
				if depth < 0 {
					return false
				}
			}
		}
	}
	return depth == 0 && !inQuote
}

func TestUnsealedDerivedConditions(t *testing.T) {
	cases := []struct {
		name      string
		table     string
		alias     string
		sealedFn  func(string) string
		unsealFn  func(string) string
		needParts func(alias string) []string
	}{
		{
			name: "case", table: "dossier", alias: "xcase",
			sealedFn: sealedCaseCondition, unsealFn: unsealedCaseCondition,
			needParts: func(a string) []string {
				return []string{a + ".id IN (" + sealedOnlyCaseIDsSQL() + ")"}
			},
		},
		{
			name: "proposal", table: "proposition", alias: "xprop",
			sealedFn: sealedProposalCondition, unsealFn: unsealedProposalCondition,
			needParts: func(a string) []string {
				return []string{
					"COALESCE(" + a + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ")",
					"sdm.id=" + a + ".message_id",
					sealedMessageCondition("sdm"),
				}
			},
		},
		{
			name: "preflight", table: "preflight", alias: "xpref",
			sealedFn: sealedPreflightCondition, unsealFn: unsealedPreflightCondition,
			needParts: func(a string) []string {
				return []string{
					"COALESCE(" + a + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ")",
					"sdm.id=" + a + ".message_id",
					sealedMessageCondition("sdm"),
					"json_each(" + a + ".destinataires)",
					"json_extract(sdje.value,'$.personne_id') IN (" + sealedPersonIDsSQL + ")",
				}
			},
		},
		{
			name: "journal", table: "journal", alias: "xjour",
			sealedFn: sealedJournalCondition, unsealFn: unsealedJournalCondition,
			needParts: func(a string) []string {
				return []string{
					"COALESCE(" + a + ".personne_id,0) IN (" + sealedPersonIDsSQL + ")",
					"sdjp.journal_id=" + a + ".id",
					"sdjp.personne_id IN (" + sealedPersonIDsSQL + ")",
					"sdm.id=" + a + ".message_id",
					sealedMessageCondition("sdm"),
					"COALESCE(" + a + ".dossier_id,0) IN (" + sealedOnlyCaseIDsSQL() + ")",
				}
			},
		},
		{
			name: "note", table: "note", alias: "xnote",
			sealedFn: sealedNoteCondition, unsealFn: unsealedNoteCondition,
			needParts: func(a string) []string {
				return []string{
					a + ".objet_table='personne' AND " + a + ".objet_id IN (" + sealedPersonIDsSQL + ")",
					a + ".objet_table='canal' AND " + a + ".objet_id IN (" + sealedChannelIDsSQL() + ")",
					a + ".objet_table='dossier' AND " + a + ".objet_id IN (" + sealedOnlyCaseIDsSQL() + ")",
					a + ".objet_table='message' AND NOT EXISTS",
					"sdm.id=" + a + ".objet_id AND " + unsealedMessageCondition("sdm"),
					a + ".objet_table='piece' AND NOT EXISTS",
					"sdpi.id=" + a + ".objet_id AND " + unsealedMessageCondition("sdm"),
				}
			},
		},
		{
			name: "style", table: "style_titulaire", alias: "xstyle",
			sealedFn: sealedStyleCondition, unsealFn: unsealedStyleCondition,
			needParts: func(a string) []string {
				return []string{
					"COALESCE(" + a + ".personne_id,0) IN (" + sealedPersonIDsSQL + ")",
					"COALESCE(" + a + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ")",
				}
			},
		},
		{
			name: "wakeup", table: "reveil", alias: "xwake",
			sealedFn: sealedWakeupCondition, unsealFn: unsealedWakeupCondition,
			needParts: func(a string) []string {
				return []string{
					a + ".motif IN (" + messageWakeupMotifsSQL + ")",
					"EXISTS (SELECT 1 FROM reveil_message sdrm0 WHERE sdrm0.reveil_id=" + a + ".id)",
					"AND NOT EXISTS (SELECT 1 FROM reveil_message sdrm JOIN message sdm ON sdm.id=sdrm.message_id " +
						"WHERE sdrm.reveil_id=" + a + ".id AND " + unsealedMessageCondition("sdm") + ")",
				}
			},
		},
		{
			name: "send", table: "envoi", alias: "xsend",
			sealedFn: sealedSendCondition, unsealFn: unsealedSendCondition,
			needParts: func(a string) []string {
				return []string{
					"COALESCE(" + a + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ")",
					"sdm.id=" + a + ".message_id",
					sealedMessageCondition("sdm"),
					"sdp.id=" + a + ".proposition_id",
					sealedProposalCondition("sdp"),
				}
			},
		},
		{
			name: "channel", table: "canal", alias: "xchan",
			sealedFn: sealedChannelCondition, unsealFn: unsealedChannelCondition,
			needParts: func(a string) []string {
				return []string{a + ".id IN (" + sealedChannelIDsSQL() + ")"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sealed := tc.sealedFn(tc.alias)
			unsealed := tc.unsealFn(tc.alias)
			if unsealed != "NOT "+sealed {
				t.Fatalf("unsealed is not NOT sealed: %s", unsealed)
			}
			if !strings.HasPrefix(sealed, "(") || !strings.HasSuffix(sealed, ")") {
				t.Errorf("sealed condition lacks outer parens: %s", sealed)
			}
			if !hasBalancedParens(unsealed) {
				t.Errorf("unbalanced parentheses or quotes: %s", unsealed)
			}
			if strings.ContainsAny(unsealed, "?%") {
				t.Errorf("condition holds a parameter or format verb: %s", unsealed)
			}
			if !strings.Contains(unsealed, sealedPersonIDsSQL) {
				t.Errorf("condition does not reference sealedPersonIDsSQL: %s", unsealed)
			}
			for _, part := range tc.needParts(tc.alias) {
				if !strings.Contains(unsealed, part) {
					t.Errorf("condition lacks %q: %s", part, unsealed)
				}
			}

			// Verify alias substitution is applied everywhere and never collides with inner aliases.
			asTable := tc.unsealFn(tc.table)
			if strings.ReplaceAll(unsealed, tc.alias+".", tc.table+".") != asTable {
				t.Errorf("alias %q not uniformly applied compared to %q", tc.alias, tc.table)
			}

			// Verify no scelle_le check exists outside sealed_filter.go fragments.
			stripped := strings.ReplaceAll(unsealed, sealedChannelIDsSQL(), "")
			stripped = strings.ReplaceAll(stripped, sealedPersonIDsSQL, "")
			for _, row := range []string{tc.alias, "sdp"} { // a send also carries its proposal's condition
				stripped = strings.ReplaceAll(stripped, sealClosesDraftSQL(row+".cree_le"), "")
			}
			if strings.Contains(stripped, "scelle_le") {
				t.Errorf("condition redefines scelle_le outside sealed_filter.go: %s", stripped)
			}
		})
	}
}

func TestSealedOnlyCaseIDsSQL(t *testing.T) {
	got := sealedOnlyCaseIDsSQL()
	if !hasBalancedParens(got) {
		t.Errorf("unbalanced parentheses or quotes: %s", got)
	}
	if strings.ContainsAny(got, "?%") {
		t.Errorf("fragment holds a parameter or format verb: %s", got)
	}
	for _, part := range []string{
		sealedPersonIDsSQL,
		sealedMessageCondition("sdm"),
		unsealedMessageCondition("sdmu"),
		"dossier_personne",
		"COALESCE(sdp.est_titulaire,0)=0",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("sealedOnlyCaseIDsSQL lacks %q: %s", part, got)
		}
	}
	stripped := strings.ReplaceAll(got, sealedChannelIDsSQL(), "")
	stripped = strings.ReplaceAll(stripped, sealedPersonIDsSQL, "")
	if strings.Contains(stripped, "scelle_le") {
		t.Errorf("sealedOnlyCaseIDsSQL redefines scelle_le: %s", stripped)
	}
}

func TestWakeupMotifsExcludeNonMessageWakeups(t *testing.T) {
	if strings.Contains(messageWakeupMotifsSQL, "'"+core.WakeupCheckpoint+"'") {
		t.Errorf("messageWakeupMotifsSQL must exclude checkpoint motif")
	}
	if strings.Contains(messageWakeupMotifsSQL, "'"+core.WakeupHealth+"'") {
		t.Errorf("messageWakeupMotifsSQL must exclude health motif")
	}
	for _, motif := range []string{
		core.WakeupOwner, core.WakeupAutoChannel, core.WakeupUrgent,
		core.WakeupIncoming, core.WakeupTopicToScope, "relance",
	} {
		if !strings.Contains(messageWakeupMotifsSQL, "'"+motif+"'") {
			t.Errorf("messageWakeupMotifsSQL missing %q", motif)
		}
	}
}
