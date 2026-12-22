// The presentation, style and member reads of the inventory (ported from
// `services_inventaire._presentation`, `services_inventaire._meilleur_style` and
// `services_canal_membres`): the rows that prove the owner was approached about a contact, the
// style rows and groups, and the unattached members of the one-to-one chats. Strictly
// read-only; the decisions on them are the pure core (`core/memory_inventory_style.go`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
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

// readUnattachedMembers reads the current members of the one-to-one chats attached to no
// person (`services_canal_membres.membres_libres_par_canal`), for core.CountFreeMembers.
func readUnattachedMembers(ctx context.Context, c *sql.Conn) ([]core.UnattachedMember, error) {
	rows, err := rowMap(ctx, c,
		"SELECT cm.canal_id, cm.mail FROM canal_membre cm JOIN canal c ON c.id=cm.canal_id "+
			"WHERE c.type='chat_1a1' AND cm.personne_id IS NULL AND cm.parti_le IS NULL")
	if err != nil {
		return nil, err
	}
	out := make([]core.UnattachedMember, 0, len(rows))
	for _, row := range rows {
		canalID, _ := mapInt(row, "canal_id")
		out = append(out, core.UnattachedMember{ChannelID: canalID, Mail: rowString(row, "mail")})
	}
	return out, nil
}

// presentationReasons reads what proves the owner was approached about a person
// (`services_inventaire._presentation`): independent read-only sets, reasoned in English,
// deduplicated and sorted by core.NormalizePresentationReasons.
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
	return core.NormalizePresentationReasons(reasons), nil
}

// readInventoryStyles reads the current owner style rows not refused, as the inventory's style
// validation reads them.
func readInventoryStyles(ctx context.Context, c *sql.Conn) ([]core.InventoryStyleRow, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, personne_id, groupe_id, canal_type, canal_id, sujet_id, statut, tutoiement, registre, longueur, emojis, ouverture, cloture, langue, notes, exemples "+
			"FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse'")
	if err != nil {
		return nil, err
	}
	styles := make([]core.InventoryStyleRow, 0, len(rows))
	for _, row := range rows {
		style := core.InventoryStyleRow{
			Status:       rowString(row, "statut"),
			Enumerations: rowStrings(row, "tutoiement", "registre", "longueur", "emojis"),
			Texts:        rowStrings(row, "ouverture", "cloture", "langue", "notes"),
			Examples:     rowString(row, "exemples"),
		}
		style.PersonID, style.HasPerson = mapInt(row, "personne_id")
		style.GroupID, style.HasGroup = mapInt(row, "groupe_id")
		style.ChannelType, style.HasChannelType = mapText(row, "canal_type")
		style.ChannelID, style.HasChannel = mapInt(row, "canal_id")
		style.TopicID, style.HasTopic = mapInt(row, "sujet_id")
		styles = append(styles, style)
	}
	return styles, nil
}

// rowStrings reads several text columns of a row map, "" for a NULL one.
func rowStrings(row map[string]any, keys ...string) []string {
	out := make([]string, len(keys))
	for i, key := range keys {
		out[i] = rowString(row, key)
	}
	return out
}

// readGroupsOf reads the current groups of each person.
func readGroupsOf(ctx context.Context, c *sql.Conn) (map[int64]map[int64]bool, error) {
	rows, err := rowMap(ctx, c, "SELECT personne_id, groupe_id FROM groupe_membre WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	groupsOf := map[int64]map[int64]bool{}
	for _, row := range rows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			if groupsOf[pid] == nil {
				groupsOf[pid] = map[int64]bool{}
			}
			if gid, ok := mapInt(row, "groupe_id"); ok {
				groupsOf[pid][gid] = true
			}
		}
	}
	return groupsOf, nil
}

// idListMap reads {key id: [value ids]} for a query naming the two integer columns, in the order
// the base answers them; a row with either column NULL is skipped.
func idListMap(ctx context.Context, c *sql.Conn, query, keyCol, valueCol string) (map[int64][]int64, error) {
	rows, err := rowMap(ctx, c, query)
	if err != nil {
		return nil, err
	}
	out := map[int64][]int64{}
	for _, row := range rows {
		if key, ok := mapInt(row, keyCol); ok {
			if value, ok := mapInt(row, valueCol); ok {
				out[key] = append(out[key], value)
			}
		}
	}
	return out, nil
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
