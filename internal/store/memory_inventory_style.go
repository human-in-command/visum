// The presentation and style reads of the inventory (ported from
// `services_inventaire._presentation`, `services_inventaire._meilleur_style` and
// `services_canal_membres`): what proves the owner was approached about a
// contact, and which style validation applies to them. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// ownerAddresses reads the owner's addresses known to the base
// (`services_canal_membres.adresses_titulaire_en_base`): mail identities of the owner card,
// and the author addresses of messages the owner sent.
func ownerAddresses(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	addresses := map[string]bool{}
	rows, err := rowMap(ctx, c,
		"SELECT i.valeur FROM identite i JOIN personne p ON p.id=i.personne_id WHERE p.est_titulaire=1 AND i.type='mail' AND i.valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if value, ok := mapText(row, "valeur"); ok {
			addresses[strings.ToLower(value)] = true
		}
	}
	rows, err = rowMap(ctx, c, "SELECT DISTINCT auteur_mail FROM message WHERE emetteur='titulaire' AND auteur_mail IS NOT NULL")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if value, ok := mapText(row, "auteur_mail"); ok {
			addresses[strings.ToLower(value)] = true
		}
	}
	return addresses, nil
}

// freeMembersByChannel counts, per one-to-one channel, the unattached members besides the
// owner (`services_canal_membres.membres_libres_par_canal`).
func freeMembersByChannel(ctx context.Context, c *sql.Conn, addresses map[string]bool) (map[int64]int, error) {
	rows, err := rowMap(ctx, c,
		"SELECT cm.canal_id, cm.mail FROM canal_membre cm JOIN canal c ON c.id=cm.canal_id "+
			"WHERE c.type='chat_1a1' AND cm.personne_id IS NULL AND cm.parti_le IS NULL")
	if err != nil {
		return nil, err
	}
	out := map[int64]int{}
	for _, row := range rows {
		canalID, _ := mapInt(row, "canal_id")
		mail := ""
		if value, ok := mapText(row, "mail"); ok {
			mail = strings.ToLower(value)
		}
		if !addresses[mail] {
			out[canalID]++
		}
	}
	return out, nil
}

// presentationReasons reads what proves the owner was approached about a person
// (`services_inventaire._presentation`): independent read-only sets, reasoned in English.
func presentationReasons(ctx context.Context, c *sql.Conn) (map[int64][]string, error) {
	reasons := map[int64][]string{}
	addSet := func(query, reason string) error {
		rows, err := rowMap(ctx, c, query)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if pid, ok := mapInt(row, "personne_id"); ok && pid != 0 {
				reasons[pid] = append(reasons[pid], reason)
			}
		}
		return nil
	}
	steps := []struct {
		query  string
		reason string
	}{
		{"SELECT t.personne_id AS personne_id FROM rule_target t JOIN rule r ON r.id=t.rule_id WHERE r.source='dit_titulaire'", "rule"},
		{"SELECT personne_id FROM style_titulaire WHERE statut='valide'", "validated style"},
		{"SELECT personne_id FROM confiance WHERE source='dit_titulaire' OR parole_id IS NOT NULL", "trust stated by the owner"},
		{"SELECT personne_id FROM v_registre WHERE reponse IS NOT NULL", "owner's answer to a proposal"},
	}
	for _, step := range steps {
		if err := addSet(step.query, step.reason); err != nil {
			return nil, err
		}
	}
	for _, table := range []struct {
		query string
		table string
	}{
		{"SELECT personne_id FROM fait_personne WHERE parole_id IS NOT NULL", "fait_personne"},
		{"SELECT personne_id FROM personne_alias WHERE parole_id IS NOT NULL", "personne_alias"},
		{"SELECT de_personne_id AS personne_id FROM relation WHERE parole_id IS NOT NULL", "relation"},
		{"SELECT vers_personne_id AS personne_id FROM relation WHERE parole_id IS NOT NULL", "relation"},
	} {
		if err := addSet(table.query, fmt.Sprintf("owner's approval (%s)", table.table)); err != nil {
			return nil, err
		}
	}
	for pid := range reasons {
		seen := map[string]bool{}
		unique := []string{}
		for _, reason := range reasons[pid] {
			if !seen[reason] {
				seen[reason] = true
				unique = append(unique, reason)
			}
		}
		sort.Strings(unique)
		reasons[pid] = unique
	}
	return reasons, nil
}

// styleRow is one current style row as the inventory reads it.
type styleRow struct {
	id             int64
	personID       int64
	hasPerson      bool
	groupID        int64
	hasGroup       bool
	channelType    string
	hasChannelType bool
	channelID      int64
	hasChannel     bool
	topicID        int64
	hasTopic       bool
	status         string
	informative    bool
}

// styleInformative says whether a style row carries any field worth taking (the enumerations
// past « inconnu », a text field, or examples).
func styleInformative(row map[string]any) bool {
	for _, key := range []string{"tutoiement", "registre", "longueur", "emojis"} {
		v := rowString(row, key)
		if v != "" && v != "inconnu" {
			return true
		}
	}
	for _, key := range []string{"ouverture", "cloture", "langue", "notes"} {
		if strings.TrimSpace(rowString(row, key)) != "" {
			return true
		}
	}
	examples := rowString(row, "exemples")
	return strings.TrimSpace(examples) != "" && examples != "[]"
}

// inventoryStyleValidation is the best style validation of a contact
// (`services_inventaire._meilleur_style`): the applicable validation for the person alone,
// then for each channel type they appear in; own when a contributing validated row targets
// this person or one of their groups. The Python original resolves the full style through
// `services_style.resoudre_pour`; the inventory needs only the validation, so the matching
// rule is applied here without merging fields — a row counts as contributing when it carries
// an informative field.
func inventoryStyleValidation(rows []styleRow, personID int64, groupIDs map[int64]bool, channelTypes []string) (string, bool) {
	order := map[string]int{"aucun": 0, "non_validee": 1, "valide": 2}
	best := "aucun"
	own := false
	contexts := append([]string{""}, channelTypes...)
	for _, ctxType := range contexts {
		validation := "aucun"
		for _, row := range rows {
			if row.status == "refuse" {
				continue
			}
			if row.hasPerson && row.personID != personID {
				continue
			}
			if row.hasGroup && !groupIDs[row.groupID] {
				continue
			}
			if row.hasChannel || row.hasTopic {
				continue
			}
			if row.hasChannelType && row.channelType != ctxType {
				continue
			}
			if row.status == "valide" {
				validation = "valide"
				if (row.hasPerson || row.hasGroup) && row.informative {
					own = true
				}
			} else if row.status == "propose" && validation != "valide" {
				validation = "non_validee"
			}
		}
		if order[validation] > order[best] {
			best = validation
		}
	}
	return best, own
}

// labelMap reads {id: text} for a two-column query.
func labelMap(ctx context.Context, c *sql.Conn, query string) (map[int64]string, error) {
	rows, err := rowMap(ctx, c, query)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, row := range rows {
		if id, ok := mapInt(row, "id"); ok {
			out[id] = rowString(row, secondTextKey(row))
		}
	}
	return out, nil
}

func secondTextKey(row map[string]any) string {
	for _, key := range []string{"libelle", "titre"} {
		if _, ok := row[key]; ok {
			return key
		}
	}
	return "libelle"
}

// multiLabelMap reads {owner id: [labels]} for a query naming the owner and label columns.
func multiLabelMap(ctx context.Context, c *sql.Conn, query, ownerKey, labelKey string) (map[int64][]string, error) {
	rows, err := rowMap(ctx, c, query)
	if err != nil {
		return nil, err
	}
	out := map[int64][]string{}
	for _, row := range rows {
		if pid, ok := mapInt(row, ownerKey); ok {
			out[pid] = append(out[pid], rowString(row, labelKey))
		}
	}
	return out, nil
}
