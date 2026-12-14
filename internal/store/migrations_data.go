// The migrations that move data: legacy cursors (26), urgency rules to follow rules (30), link systems (31), the end
// of the word rules (32), the account of an identity (34), decisions and lessons to rules (37). Each reads its rows,
// lets a pure function of migration_plans*.go decide, and writes what it decided, the way the Python migration does.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// migrate26LegacyCursors deletes the legacy cursor rows an active account row superseded.
func migrate26LegacyCursors(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	var rows []cursorRow
	err := eachRow(ctx, c, "SELECT id, systeme, cle, compte_id FROM curseur", func(scan scanFunc) error {
		var r cursorRow
		if err := scan(&r.id, &r.system, &r.key, &r.account); err != nil {
			return err
		}
		rows = append(rows, r)
		return nil
	})
	if err != nil {
		return err
	}
	active := map[int64]bool{}
	if err := eachRow(ctx, c, "SELECT id FROM compte WHERE actif = 1", func(scan scanFunc) error {
		var id int64
		err := scan(&id)
		active[id] = true
		return err
	}); err != nil {
		return err
	}
	for _, id := range supersededCursors(rows, active) {
		if _, err := c.ExecContext(ctx, "DELETE FROM curseur WHERE id = ? AND compte_id = 0", id); err != nil {
			return fmt.Errorf("delete legacy cursor %d: %w", id, err)
		}
	}
	return nil
}

// migrate30FollowRules copies the urgency rules into follow_rule, once, and makes regle_urgence read-only.
func migrate30FollowRules(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	if err := execAll(ctx, c, sqlFollowRule,
		"CREATE INDEX IF NOT EXISTS follow_rule_actives ON follow_rule (valide_au, axe)"); err != nil {
		return err
	}
	copied := map[string]bool{}
	if err := eachRow(ctx, c, "SELECT regle_urgence_id FROM follow_rule", func(scan scanFunc) error {
		var id any
		err := scan(&id)
		copied[valueKey(id)] = true
		return err
	}); err != nil {
		return err
	}
	var rules []followRule
	err := eachRow(ctx, c, "SELECT id, cree_le, type, personne_id, motif, effet, parole_id, valide_du, valide_au "+
		"FROM regle_urgence ORDER BY id", func(scan scanFunc) error {
		var u urgencyRow
		if err := scan(&u.id, &u.createdAt, &u.kind, &u.personID, &u.pattern, &u.effect, &u.approvalID,
			&u.validFrom, &u.validTo); err != nil {
			return err
		}
		f, err := followRuleFromUrgency(u)
		if err == nil && !copied[valueKey(f.urgencyID)] {
			rules = append(rules, f)
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, f := range rules {
		if _, err := c.ExecContext(ctx, "INSERT INTO follow_rule (axe, cible, personne_id, niveau, parole_id, "+
			"valide_du, valide_au, regle_urgence_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)", f.axis, f.target, f.personID,
			f.level, f.approvalID, f.validFrom, f.validTo, f.urgencyID); err != nil {
			return fmt.Errorf("copy urgency rule %d: %w", f.urgencyID, err)
		}
	}
	return readOnlyTriggers(ctx, c, "regle_urgence", "regle_urgence is read-only since visum#26: use follow_rule")
}

// migrate31LinkSystems renames the legacy link systems and drops the exact duplicates the renames make.
func migrate31LinkSystems(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	var rows []linkRow
	err := eachRow(ctx, c, "SELECT id, objet_table, objet_id, systeme, type, valeur, libelle FROM lien ORDER BY id",
		func(scan scanFunc) error {
			var r linkRow
			var label sql.NullString
			if err := scan(&r.id, &r.objectTable, &r.objectID, &r.system, &r.kind, &r.value, &label); err != nil {
				return err
			}
			if label.Valid {
				r.label = &label.String
			}
			rows = append(rows, r)
			return nil
		})
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, name := range fixedLinkSystems {
		known[name] = true
	}
	for name := range env.linkSystems {
		known[name] = true
	}
	renames, duplicates := linkMigrationPlan(rows, known)
	for _, id := range duplicates {
		if _, err := c.ExecContext(ctx, "DELETE FROM lien WHERE id = ?", id); err != nil {
			return fmt.Errorf("delete duplicate link %d: %w", id, err)
		}
	}
	olds := make([]string, 0, len(renames))
	for old := range renames {
		olds = append(olds, old)
	}
	sort.Strings(olds)
	for _, old := range olds {
		if _, err := c.ExecContext(ctx, "UPDATE lien SET systeme = ? WHERE systeme = ?", renames[old], old); err != nil {
			return fmt.Errorf("rename link system %q: %w", old, err)
		}
	}
	return nil
}

// migrate32EndKeywordRules closes the word rules still in force, never deletes them, and records it in historique.
func migrate32EndKeywordRules(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if _, err := c.ExecContext(ctx, "INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, le) "+
		"SELECT 'follow_rule', id, 'valide_au', NULL, ?, 'code', ? FROM follow_rule "+
		"WHERE axe='keyword' AND valide_au IS NULL", env.now, env.now); err != nil {
		return fmt.Errorf("record the end of the word rules: %w", err)
	}
	if _, err := c.ExecContext(ctx, "UPDATE follow_rule SET valide_au=? WHERE axe='keyword' AND valide_au IS NULL",
		env.now); err != nil {
		return fmt.Errorf("end the word rules: %w", err)
	}
	return nil
}

// chatTypes are schema.TYPES_CHAT: the channel types where a person is known by an account id.
var chatTypes = []string{"chat_1a1", "chat_groupe", "canal_equipe"}

// migrate34IdentityAccounts adds identite.compte_id, canal_membre.ref_compte and personne_distincte, then gives each
// current identity with no account the one system and account its messages name, recording the change.
func migrate34IdentityAccounts(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := addColumn("identite", "compte_id",
		"ALTER TABLE identite ADD COLUMN compte_id INTEGER REFERENCES compte(id)")(ctx, c, env); err != nil {
		return err
	}
	if err := addColumn("canal_membre", "ref_compte",
		"ALTER TABLE canal_membre ADD COLUMN ref_compte TEXT")(ctx, c, env); err != nil {
		return err
	}
	if err := createOnce("personne_distincte", sqlPersonDistinct)(ctx, c, env); err != nil {
		return err
	}
	var sightings []sighting
	collect := func(query string, key func(any) string) error {
		return eachRow(ctx, c, query, func(scan scanFunc) error {
			var s sighting
			var seen any
			if err := scan(&seen, &s.system, &s.account); err != nil {
				return err
			}
			s.key = key(seen)
			sightings = append(sightings, s)
			return nil
		})
	}
	for _, src := range [][3]string{{"message", "auteur_mail", "t.canal_id"}, {"canal_membre", "mail", "t.canal_id"},
		{"message_destinataire", "mail", "(SELECT m.canal_id FROM message m WHERE m.id=t.message_id)"}} {
		if err := collect(fmt.Sprintf("SELECT DISTINCT t.%s, c.systeme, c.compte_id FROM %s t JOIN canal c ON c.id=%s "+
			"WHERE t.%s IS NOT NULL", src[1], src[0], src[2], src[1]), mailKey); err != nil {
			return err
		}
	}
	for _, src := range [][2]string{{"message", "auteur_personne_id"}, {"canal_membre", "personne_id"}} {
		if err := collect(fmt.Sprintf("SELECT DISTINCT t.%s, c.systeme, c.compte_id FROM %s t JOIN canal c ON "+
			"c.id=t.canal_id WHERE t.%s IS NOT NULL AND c.type IN ('%s')", src[1], src[0], src[1],
			strings.Join(chatTypes, "','")), chatPersonKey); err != nil {
			return err
		}
	}
	var identities []identityRow
	before := map[int64]string{} // identity with no account yet -> its system
	err := eachRow(ctx, c, "SELECT id, personne_id, type, valeur, systeme, compte_id FROM identite "+
		"WHERE valide_au IS NULL", func(scan scanFunc) error {
		var r identityRow
		var system string
		var account any
		if err := scan(&r.id, &r.personID, &r.kind, &r.value, &system, &account); err != nil {
			return err
		}
		identities = append(identities, r)
		if account == nil {
			before[r.id] = system
		}
		return nil
	})
	if err != nil {
		return err
	}
	found := accountsOfIdentities(identities, sightings)
	ids := make([]int64, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		oldSystem, ok := before[id]
		if !ok {
			continue
		}
		origin := found[id]
		if _, err := c.ExecContext(ctx, "UPDATE identite SET systeme=?, compte_id=?, espace_id=COALESCE(espace_id, "+
			"(SELECT espace_id FROM compte WHERE id=?)) WHERE id=?", origin.system, origin.account, origin.account,
			id); err != nil {
			return fmt.Errorf("set the account of identity %d: %w", id, err)
		}
		changes := [][3]any{{"systeme", oldSystem, origin.system}, {"compte_id", nil, origin.account}}
		for _, ch := range changes {
			if valueKey(ch[1]) == valueKey(ch[2]) {
				continue
			}
			if _, err := c.ExecContext(ctx, "INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, "+
				"le) VALUES ('identite', ?, ?, ?, ?, 'code', ?)", id, ch[0], ch[1], ch[2], env.now); err != nil {
				return fmt.Errorf("record the account of identity %d: %w", id, err)
			}
		}
	}
	return nil
}
