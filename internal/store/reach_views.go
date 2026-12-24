// The cut of a client key's reach on the depot's connection (#721). SetReach keeps the resolved reach on the depot;
// every taking of the connection (readConn, tx) then makes sure the TEMP tables of the reach, the TEMP views that
// shadow the conversation tables, and a TEMP copy of each view of the schema stand on it, before the first statement
// of the caller runs. The views are checked at
// each taking, so a connection the pool recycled is cut again before use, never read uncut. The store prepares no
// statement ahead (every query is compiled at its call), and SQLite recompiles any statement after a schema change,
// the TEMP schema included. Without a reach none of this runs.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The TEMP tables holding the resolved ids of a reach, and the conditions the views are made of. Each view reads its
// table under the alias `t`; a child row is kept by a correlated EXISTS on its parent's primary key, never by a list
// of every message in reach, so a query of one row stays one index lookup. Each test of a column against a set of
// ids carries a unary `+`: SQLite must not drive an index from the set (one probe per conversation in reach, rows
// fetched out of order) where the query it cuts scans the table in order, which made the cut four times slower.
const (
	reachSpaceTable   = "visum_reach_espace"
	reachAccountTable = "visum_reach_compte"
	reachChannelTable = "visum_reach_canal"
	reachEventTable   = "visum_reach_evenement"
	reachKeyTable     = "visum_reach_key"
	// the sealed persons and their addresses, whom no list of participants shows to a key with a reach
	reachSealedTable        = "visum_reach_scelle"
	reachSealedAddressTable = "visum_reach_scelle_adresse"
	reachSealedChannelTable = "visum_reach_scelle_canal"
	// the proposals and pre-flights whose stored text may name a sealed person
	reachNamedProposalTable  = "visum_reach_scelle_proposition"
	reachNamedPreflightTable = "visum_reach_scelle_prevol"
	reachSealedMemberTable   = "visum_reach_scelle_membre"

	reachChannels = "(SELECT id FROM temp." + reachChannelTable + ")"
	reachEvents   = "(SELECT id FROM temp." + reachEventTable + ")"
	reachAccounts = "(SELECT id FROM temp." + reachAccountTable + ")"
)

// messageInReach keeps a row whose message column names a message of a conversation in reach.
func messageInReach(column string) string {
	return "EXISTS (SELECT 1 FROM main.message m WHERE m.id=" + column + " AND +m.canal_id IN " + reachChannels + ")"
}

// proposalInReach keeps a row whose proposal column names a proposal of a conversation in reach.
func proposalInReach(column string) string {
	return "EXISTS (SELECT 1 FROM main.proposition p WHERE p.id=" + column + " AND " + channelUnsealed("p.canal_id") +
		" AND " + unnamed("p.id", reachNamedProposalTable) + " AND (+p.canal_id IN " + reachChannels + " OR (p.canal_id IS NULL AND " + messageInReach("p.message_id") + ")))"
}

// participantUnsealed keeps a participant row that names no sealed person, by card or by address.
func participantUnsealed(card string) string {
	return "(" + card + " IS NULL OR +" + card + " NOT IN (SELECT id FROM temp." + reachSealedTable + "))"
}

// addressUnsealed keeps a row whose address is not one of a sealed person.
func addressUnsealed(column string) string {
	return "COALESCE(lower(" + column + "),'') NOT IN (SELECT adresse FROM temp." + reachSealedAddressTable + ")"
}

// channelUnsealed keeps a row whose conversation is not a sealed one: the owner's text to a person sealed for reading
// is not for a key with a reach.
func channelUnsealed(column string) string {
	return "COALESCE(" + column + ",0) NOT IN (SELECT id FROM temp." + reachSealedChannelTable + ")"
}

// unnamed keeps a row that is not in one of the tables of rows naming a sealed person.
func unnamed(column, table string) string {
	return "+" + column + " NOT IN (SELECT id FROM temp." + table + ")"
}

// reachViews are the tables a reach shadows, each with the condition that keeps a row of `t`: every table that carries
// a conversation, a message, an event, an account or a space. The memory of the owner (people, topics, cases,
// mandates) is not partitioned by space and is not cut here (#771, Q1), but for the people, whom every command meets
// only inside the reach, and for the cases and styles of the commands over that memory (reach_memory.go, #799).
//
// The other tables that point at a conversation, a message, an account or a space stay unshadowed, each for a reason
// checked against the reach-aware commands (the command table of cmd/visum):
//   - sujet_espace: the spaces of a topic (visum#929), read by cutTopicsOnConn to decide which topics the reach
//     names; `topic list` shows their names through the cut `espace`.
//   - curseur: read by them only for installation-wide cursors (previous checkpoint, last learning maintenance,
//     first creation date) and, in `state`, the section names of the configured notes chat; nothing of a
//     conversation.
//   - wake_pace: read by `welcome` and `to-handle --checkpoint` (PaceList), whose pace listing is dropped under a
//     reach (reach_reads.go): a pace is an owner rule on rhythm, and its team or topic target is free text.
//   - historique: read by them only by the id of a row already read through the cut (`suite` of a message in reach, `abandon` of a
//     proposal in reach, `lecture` counted for the reading groups in reach) or for the learning review, dropped under
//     a reach; it also takes every journal line a write makes, so a view would break the bookkeeping of the reads.
//   - follow_rule: applied to the messages and groups in reach (triage, onboarding, wake-up context), a rule on a
//     conversation out of reach never matching one in reach; its listing in `welcome` is dropped under a reach.
//   - follow_condition: the conditions of the follow rules, read with them. `to-handle --why` words the rules that
//     apply to a message in reach; the names of conversations, accounts and spaces come from the cut tables, so one
//     out of reach shows as its id only.
//   - mail_mark: read by `message mark` and `message show` only for a message already read through the cut; its
//     counts in `welcome` and `state` join `message`.
//   - mail_list: the identifiers of mailing lists, read only from the typed fields of a mail in reach.
//   - regle_mode: applied to resolve the mode of a message or conversation in reach (`message show`, `context
//     message`, `wakeup show`); the mandates and their mode lines in `welcome` and `state` are dropped under a reach.
//   - rule_shown: read by `proposal decide` for the rules already shown for a proposal of the calling key, in a
//     conversation in reach, and by the learning review, dropped under a reach.
//   - style_titulaire: read by `preflight open` and `proposal propose` (not reach-aware); `welcome` counts the
//     styles to validate, dropped under a reach.
//   - message_fts: external-content FTS5 over `main.message`, so it reads around the view. Its `snippet()` is read
//     only joined to `message` (`message search`, `mail search`); under a reach the candidates, bm25 order and word
//     counts of `search` join it to `message` too (messageFTS). The stored vectors (`embedding`,
//     `embedding_passage`) are cut the same way (reachEmbeddingExclusionSQL).
//   - client_key_checkpoint: the checkpoint cursor of each subscribed key (visum#912), read and moved by id for the
//     caller; dates and checkpoint names only.
//   - wake_subscription, client_key_wake: who is woken for what (visum#433), read only to tell the wake-ups of the
//     caller from the others; `client-key list`, which shows them, is not reach-aware.
//   - message_key_follow: what the follow rules of a key decided for a message it reaches (visum#961), read by the
//     passes and written by them, never listed.
//
// The rules, their targets and the notes are cut besides these (reach_rules.go, #910). The other rule tables
// (follow_rule, follow_condition, regle_mode, rule_shown, style_titulaire) stay unshadowed: no command in reach lists
// them whole.
var reachViews = []reachView{
	{"espace", "+t.id IN (SELECT id FROM temp." + reachSpaceTable + ")"},
	{"compte", "+t.id IN " + reachAccounts},
	{"canal", "+t.id IN " + reachChannels},
	{"canal_membre", "+t.canal_id IN " + reachChannels + " AND " + participantUnsealed("t.personne_id") + " AND " +
		addressUnsealed("t.mail")},
	{"message", "+t.canal_id IN " + reachChannels},
	{"message_destinataire", messageInReach("t.message_id") + " AND " + participantUnsealed("t.personne_id") +
		" AND " + addressUnsealed("t.mail")},
	{"message_reaction", messageInReach("t.message_id") + " AND " + participantUnsealed("t.personne_id")},
	{"message_statut", messageInReach("t.message_id")},
	{"message_mail", messageInReach("t.message_id")},
	{"message_claim", messageInReach("t.message_id")},
	{"piece", messageInReach("t.message_id")},
	{"piece_fichier", "EXISTS (SELECT 1 FROM main.piece pc WHERE pc.id=t.piece_id AND " +
		messageInReach("pc.message_id") + ")"},
	{"evenement", "+t.id IN " + reachEvents},
	{"evenement_participant", "+t.evenement_id IN " + reachEvents + " AND " + participantUnsealed("t.personne_id") +
		" AND " + addressUnsealed("t.mail")},
	{"agenda_lien", "+t.bloc_evenement_id IN " + reachEvents + " AND +t.invitation_evenement_id IN " + reachEvents},
	{"reunion_decision", "+t.evenement_id IN " + reachEvents},
	{"reveil_message", messageInReach("t.message_id")},
	// a key also reads its own checkpoint wake-ups, which hold no message (visum#912)
	{"reveil", "EXISTS (SELECT 1 FROM main.reveil_message rm WHERE rm.reveil_id=t.id AND " +
		messageInReach("rm.message_id") + ") OR (+t.motif='point' AND +t.client_key_id IN (SELECT id FROM temp." +
		reachKeyTable + ") AND NOT EXISTS (SELECT 1 FROM main.reveil_message rm WHERE rm.reveil_id=t.id))"},
	{"proposition", channelUnsealed("t.canal_id") + " AND " + unnamed("t.id", reachNamedProposalTable) +
		" AND (+t.canal_id IN " + reachChannels +
		" OR (t.canal_id IS NULL AND " + messageInReach("t.message_id") + "))"},
	{"reponse_titulaire", proposalInReach("t.proposition_id")},
	{"preflight", "+t.canal_id IN " + reachChannels + " AND " + channelUnsealed("t.canal_id") + " AND " +
		unnamed("t.id", reachNamedPreflightTable)},
	{"envoi", "+t.canal_id IN " + reachChannels + " OR (t.canal_id IS NULL AND (+t.evenement_id IN " + reachEvents +
		" OR " + messageInReach("t.message_id") + "))"},
	{"passe", "+t.compte_id IN " + reachAccounts},
	{"collection_gap", "+t.account_id IN " + reachAccounts},
	{"collection_gap_wakeup", messageInReach("t.message_id")},
	// a log entry about a message follows that message, and one without a message its case; one about neither is the
	// owner's own
	{"journal", messageInReach("t.message_id") +
		" OR (t.message_id IS NULL AND +t.dossier_id IN (SELECT dossier_id FROM temp.message WHERE dossier_id IS NOT NULL))"},
	{"journal_personne", "+t.journal_id IN (SELECT id FROM temp.journal)"},
}

// ReachShadowedTables lists the tables a reach shadows, in order, for the tests and the reference.
func ReachShadowedTables() []string {
	out := make([]string, len(reachViews))
	for i, v := range reachViews {
		out[i] = v.table
	}
	return out
}

// reachInstallStatements are the statements that cut one connection to a reach: the TEMP tables of ids, filled,
// then one TEMP view per shadowed table, each reading `main` explicitly. Pure.
func reachInstallStatements(r *core.Reach) []string {
	stmts := []string{}
	for _, set := range []struct {
		table string
		ids   map[int64]bool
	}{
		{reachSpaceTable, r.Spaces}, {reachAccountTable, r.Accounts},
		{reachChannelTable, r.Channels}, {reachEventTable, r.Events},
	} {
		stmts = append(stmts, "CREATE TEMP TABLE "+set.table+" (id INTEGER PRIMARY KEY)")
		stmts = append(stmts, idInserts(set.table, core.SortedIDs(set.ids))...)
	}
	stmts = append(stmts, "CREATE TEMP TABLE "+reachKeyTable+" (id INTEGER PRIMARY KEY)")
	if r.KeyID != 0 {
		stmts = append(stmts, idInserts(reachKeyTable, []int64{r.KeyID})...)
	}
	stmts = append(stmts, sealedTableStatements()...)
	stmts = append(stmts,
		"CREATE TEMP TABLE "+reachSealedChannelTable+" (id INTEGER PRIMARY KEY)",
		"INSERT OR IGNORE INTO temp."+reachSealedChannelTable+" (id) "+sealedChannelIDsSQL(),
		"CREATE TEMP TABLE "+reachNamedProposalTable+" (id INTEGER PRIMARY KEY)",
		"INSERT INTO temp."+reachNamedProposalTable+" (id) "+hiddenProposalsSQL(),
		"CREATE TEMP TABLE "+reachNamedPreflightTable+" (id INTEGER PRIMARY KEY)",
		"INSERT INTO temp."+reachNamedPreflightTable+" (id) "+hiddenPreflightsSQL())
	for _, v := range reachViews {
		stmts = append(stmts, v.create())
	}
	return stmts
}

// idInserts fills a TEMP table of ids, 500 to a statement. The ids are integers the store read: no user text.
func idInserts(table string, ids []int64) []string {
	var out []string
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		values := make([]string, 0, end-start)
		for _, id := range ids[start:end] {
			values = append(values, fmt.Sprintf("(%d)", id))
		}
		out = append(out, "INSERT INTO temp."+table+" (id) VALUES "+strings.Join(values, ","))
	}
	return out
}

// reachDropStatements remove whatever part of a cut stands on a connection, before it is installed again.
func reachDropStatements() []string {
	views := installedReachViews(true)
	stmts := make([]string, 0, len(views)+6)
	for _, v := range views {
		stmts = append(stmts, "DROP VIEW IF EXISTS temp."+v.table)
	}
	for _, t := range []string{reachSpaceTable, reachAccountTable, reachChannelTable, reachEventTable, reachPersonTable,
		reachCaseTable, reachRuleTable, reachTargetTable, reachElementTable, reachKeyTable, reachSubjectTable,
		reachSealedTable, reachSealedAddressTable, reachSealedChannelTable, reachNamedProposalTable,
		reachNamedPreflightTable, reachSealedMemberTable, reachMergedTable} {
		stmts = append(stmts, "DROP TABLE IF EXISTS temp."+t)
	}
	return stmts
}

// SetReach cuts every later read of this depot to a key's resolved reach, installing the cut on the connection at
// once so a failure surfaces at the gate. memory cuts the cases and styles too (reach_memory.go). A nil reach changes
// nothing: open mode, a key without a reach.
func (d *DB) SetReach(ctx context.Context, r *core.Reach, memory bool) error {
	if r == nil {
		return nil
	}
	d.reach, d.reachMemory = r, memory
	return d.readConn(ctx, func(*sql.Conn) error { return nil })
}

// Reach is the reach this depot is cut to, nil when unrestricted.
func (d *DB) Reach() *core.Reach { return d.reach }

// reachMarkerTable is created last by an installation: a connection without it is cut again from scratch.
const reachMarkerTable = "visum_reach_installed"

// ensureReachOnConn makes sure the cut of the depot's reach stands on a connection just taken: every view in place,
// or the whole cut installed again. Nothing without a reach.
func (d *DB) ensureReachOnConn(ctx context.Context, c *sql.Conn) error {
	if d.reach == nil {
		return nil
	}
	expected := installedReachViews(d.reachMemory)
	names := make([]string, len(expected))
	for i, v := range expected {
		names[i] = v.table
	}
	var views, marker int
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM temp.sqlite_master WHERE type='view' AND name IN ("+
		quotedNames(names)+")").Scan(&views); err != nil {
		return fmt.Errorf("check the reach of the call: %w", err)
	}
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM temp.sqlite_master WHERE type='table' AND name=?",
		reachMarkerTable).Scan(&marker); err != nil {
		return fmt.Errorf("check the reach of the call: %w", err)
	}
	if views == len(expected) && marker == 1 {
		return nil
	}
	return d.installReachOnConn(ctx, c)
}

// installReachOnConn drops whatever part of a cut stands on the connection and installs it whole: the TEMP tables
// of ids, the TEMP views over the tables, then a TEMP copy of every view of the schema. A view of `main` reads the
// tables of `main` whatever TEMP object shadows them; its TEMP copy, holding the same text, reads the shadowing
// views instead. The marker table comes last.
func (d *DB) installReachOnConn(ctx context.Context, c *sql.Conn) error {
	mainViews, err := rowMap(ctx, c, "SELECT name, sql FROM main.sqlite_master WHERE type='view' ORDER BY name")
	if err != nil {
		return fmt.Errorf("read the views of the schema: %w", err)
	}
	stmts := reachDropStatements()
	for _, v := range mainViews {
		stmts = append(stmts, "DROP VIEW IF EXISTS temp."+rowString(v, "name"))
	}
	stmts = append(stmts, "DROP TABLE IF EXISTS temp."+reachMarkerTable)
	stmts = append(stmts, reachStatements(d.reach, d.reachMemory)...)
	for _, v := range mainViews {
		copied, ok := tempViewCopy(rowString(v, "sql"))
		if !ok {
			return fmt.Errorf("cut the call to its reach: the view %s cannot be copied", rowString(v, "name"))
		}
		stmts = append(stmts, copied)
	}
	for _, stmt := range stmts {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("cut the call to its reach: %s: %w", firstLine(stmt), err)
		}
	}
	if err := d.cutTopicsOnConn(ctx, c); err != nil {
		return err
	}
	if err := d.cutRulesOnConn(ctx, c); err != nil {
		return err
	}
	if err := d.cutElementsOnConn(ctx, c); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, "CREATE TEMP TABLE "+reachMarkerTable+" (id INTEGER PRIMARY KEY)"); err != nil {
		return fmt.Errorf("mark the reach of the call: %w", err)
	}
	return nil
}

// tempViewCopy turns the stored text of a view of `main` into the same view created TEMP. Pure.
func tempViewCopy(stored string) (string, bool) {
	text := strings.TrimSpace(stored)
	const prefix = "CREATE VIEW "
	if len(text) < len(prefix) || !strings.EqualFold(text[:len(prefix)], prefix) {
		return "", false
	}
	return "CREATE TEMP VIEW " + text[len(prefix):], true
}

// quotedNames is names as a SQL list of string literals; the names are the constant table names above.
func quotedNames(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "'" + name + "'"
	}
	return strings.Join(quoted, ",")
}

// writeTarget is the table a write names. Without a reach, the table itself, as before. Under a reach, the shadowed
// table would refuse the write (a view), so the write names `main.<table>`: only for a row the caller has just read
// through the cut (the update helpers read the row first), or a row whose parent requireInReachOnConn checked.
func (d *DB) writeTarget(table string) string {
	if d.reach == nil {
		return table
	}
	return "main." + table
}

// requireInReachOnConn checks, under a reach, that a row is visible through the cut before a write touches it or
// adds a child to it: a row outside the reach answers ErrRowNotFound, as a missing one. Nothing without a reach.
func (d *DB) requireInReachOnConn(ctx context.Context, c *sql.Conn, table string, id int64) error {
	if d.reach == nil {
		return nil
	}
	if err := checkIdentifier(table); err != nil {
		return err
	}
	row, err := oneRow(ctx, c, "SELECT id FROM "+table+" WHERE id=?", id)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("%w: %s #%d", ErrRowNotFound, table, id)
	}
	return nil
}

// reachLink is one parent a new row hangs from under a reach: the column that names it, its table, and whether the
// column may stay empty.
type reachLink struct {
	column, parent string
	optional       bool
}

// reachConversationLinks are the parents of a row written in a conversation: the conversation, required, and the
// message or the event it is about when it names one.
var reachConversationLinks = []reachLink{{"canal_id", "canal", false}, {"message_id", "message", true},
	{"evenement_id", "evenement", true}}

// reachInsertParents are the shadowed tables a key with a reach may add rows to (#721, #794), each with the parents
// the new row hangs from: an attachment listed or moved at the source hangs from its message, a written copy from
// its attachment, a send, a pre-flight and a proposal from their conversation, the conversation of a new mail or of
// an agenda from its account. The writes over the owner's memory (#799) add an alias or an identity to its person; a new
// case hangs from no row, its message being checked by requireCaseSource and CaseOpen. An insert into any other shadowed
// table under a reach meets the view and fails.
var reachInsertParents = map[string][]reachLink{
	"piece":         {{"message_id", "message", false}},
	"piece_fichier": {{"piece_id", "piece", false}},
	"envoi":         reachConversationLinks,
	"preflight":     reachConversationLinks,
	"proposition":   reachConversationLinks[:2],
	// the owner's answer a key records on its own proposal (#909)
	"reponse_titulaire": {{"proposition_id", "proposition", false}},
	"canal":             {{"compte_id", "compte", false}},
	"fait_personne":     {{"personne_id", "personne", false}},
	"confiance":         {{"personne_id", "personne", false}},
	"personne_sujet":    {{"personne_id", "personne", false}},
	"personne_alias":    {{"personne_id", "personne", false}},
	"identite":          {{"personne_id", "personne", false}},
	"dossier":           {},
	// a note hangs from no one column: NoteAdd finds its object through the cut before it writes
	"note": {},
	// what is left to do on a message (#956): `message qualify --todo`, the only log entry such a key writes
	"journal": {{"message_id", "message", false}, {"dossier_id", "dossier", true}},
	// the members of a conversation a first message created
	"canal_membre": {{"canal_id", "canal", false}},
}

// reachParent is one row a new row hangs from.
type reachParent struct {
	table string
	id    int64
}

// reachParentsOf names the parents an insert into a table of reachInsertParents must find inside the reach: a
// required one that is null or absent, or a value that is not an id, refuses the insert. Pure.
func reachParentsOf(table string, values []Field) ([]reachParent, error) {
	out := []reachParent{}
	for _, link := range reachInsertParents[table] {
		var value any
		for _, f := range values {
			if f.Name == link.column {
				value = f.Value
			}
		}
		if value == nil {
			if link.optional {
				continue
			}
			return nil, fmt.Errorf("insert into %s: no %s", table, link.column)
		}
		id, isInt := value.(int64)
		if !isInt {
			return nil, fmt.Errorf("insert into %s: the %s is not an id", table, link.column)
		}
		out = append(out, reachParent{link.parent, id})
	}
	return out, nil
}

// reachInsertTargetOnConn is the table an insert names: the table itself without a reach; under a reach, for a table
// of reachInsertParents, `main.<table>` once every parent the new row names is checked inside the reach.
func (d *DB) reachInsertTargetOnConn(ctx context.Context, c *sql.Conn, table string, values []Field) (string, error) {
	if _, ok := reachInsertParents[table]; d.reach == nil || !ok {
		return table, nil
	}
	parents, err := reachParentsOf(table, values)
	if err != nil {
		return "", errors.Join(core.WriteTargetFound(d.reach, false), err)
	}
	for _, p := range parents {
		if err := d.requireInReachOnConn(ctx, c, p.table, p.id); err != nil {
			return "", errors.Join(core.WriteTargetFound(d.reach, false), err)
		}
	}
	return "main." + table, nil
}

// reachAdmitConversationOnConn brings a conversation this call just created, under an account of the reach, into the
// cut: the rows that hang from it are written in the same call.
func (d *DB) reachAdmitConversationOnConn(ctx context.Context, c *sql.Conn, id int64) error {
	if d.reach == nil {
		return nil
	}
	if d.reach.Channels == nil {
		d.reach.Channels = map[int64]bool{}
	}
	d.reach.Channels[id] = true
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO temp."+reachChannelTable+" (id) VALUES (?)", id); err != nil {
		return fmt.Errorf("bring the new conversation #%d into the reach: %w", id, err)
	}
	return nil
}
