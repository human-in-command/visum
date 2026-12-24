// What the store reads for the client key of a call (#797): the mode lines and the mandates it acts under, by the pure
// rules of core.KeyCaller. Every reader of the send matrix and every reader of a mandate by its id goes through here,
// so that no command weighs the mandate of another key. These are guards: they read `main` (reach_guards.go).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// mandateKeyColumn is the key a mandate names, as the reads of the mode lines call it.
const mandateKeyColumn = "mandat_client_key_id"

const (
	guardModeLinesSQL = "SELECT v.*, COALESCE(m.engagement, 0) AS mandat_engagement, " +
		"m.client_key_id AS mandat_client_key_id FROM main.v_matrice v LEFT JOIN main.mandat m ON m.id=v.mandat_id " +
		"WHERE v.mandat_id IS NULL OR m.expire_le IS NULL OR m.expire_le>? ORDER BY v.id"
	guardMandateSQL = "SELECT m.*, p.statut_verif AS parole_statut, p.source AS parole_source FROM main.mandat m " +
		"LEFT JOIN main.parole p ON p.id=m.parole_id WHERE m.id=?"
)

// CallerKeyID is the client key that makes the call, 0 for none.
func (d *DB) CallerKeyID() int64 { return d.keyCaller.ID }

// modeRulesOnConn reads the mode lines that count for the caller, the mandates due at now left out.
func (d *DB) modeRulesOnConn(ctx context.Context, c *sql.Conn, now string) ([]core.SendRule, error) {
	rules, err := everyModeRuleOnConn(ctx, c, now)
	if err != nil {
		return nil, err
	}
	hidden, err := d.hiddenTopicsOnConn(ctx, c)
	return core.HideTopicRules(core.ScopeSendRules(rules, d.keyCaller), hidden), err
}

// collectionModeRulesOnConn reads the mode lines the collection looks at, whatever the key that collects.
func collectionModeRulesOnConn(ctx context.Context, c *sql.Conn, now string) ([]core.SendRule, error) {
	rules, err := everyModeRuleOnConn(ctx, c, now)
	if err != nil {
		return nil, err
	}
	return core.CollectionSendRules(rules), nil
}

// everyModeRuleOnConn reads every active mode line, of every key: for the readers of this file only.
func everyModeRuleOnConn(ctx context.Context, c *sql.Conn, now string) ([]core.SendRule, error) {
	rows, err := rowMap(ctx, c, guardModeLinesSQL, now)
	if err != nil {
		return nil, err
	}
	rules := make([]core.SendRule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, sendRuleFromRow(row))
	}
	return rules, nil
}

// modeLinesOnConn is modeRulesOnConn with the stored rows.
func (d *DB) modeLinesOnConn(ctx context.Context, c *sql.Conn, now string) ([]map[string]any, error) {
	rows, err := rowMap(ctx, c, guardModeLinesSQL, now)
	if err != nil {
		return nil, err
	}
	return d.heldModeLines(rows), nil
}

// heldModeLines keeps the rows of mode lines that count for the caller. A row gives id, envoi, mandat_id and
// mandateKeyColumn.
func (d *DB) heldModeLines(rows []map[string]any) []map[string]any {
	rules := make([]core.SendRule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, sendRuleFromRow(row))
	}
	kept := map[int64]bool{}
	for _, rule := range core.ScopeSendRules(rules, d.keyCaller) {
		kept[rule.ID] = true
	}
	return slices.DeleteFunc(slices.Clone(rows), func(row map[string]any) bool { return !kept[mustInt(row, "id")] })
}

// heldMandates keeps the rows of `mandat` the caller acts under.
func (d *DB) heldMandates(rows []map[string]any) []map[string]any {
	scope := d.keyCaller
	return slices.DeleteFunc(slices.Clone(rows), func(row map[string]any) bool { return !scope.HoldsMandate(intPtr(row, creatorKeyColumn)) })
}

// seenMandates keeps the rows of `mandat` a listing shows the caller.
func (d *DB) seenMandates(rows []map[string]any) []map[string]any {
	scope := d.keyCaller
	return slices.DeleteFunc(slices.Clone(rows), func(row map[string]any) bool { return !scope.SeesMandate(intPtr(row, creatorKeyColumn)) })
}

// mandateSightOnConn says of a mandate number whether a listing shows it to the caller.
func (d *DB) mandateSightOnConn(ctx context.Context, c *sql.Conn) (func(int64) bool, error) {
	if d.keyCaller.Unrestricted() {
		return func(int64) bool { return true }, nil
	}
	rows, err := rowMap(ctx, c, "SELECT id, client_key_id FROM main.mandat")
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	for _, row := range d.seenMandates(rows) {
		seen[mustInt(row, "id")] = true
	}
	return func(id int64) bool { return seen[id] }, nil
}

// ownDeliveries keeps the sends the caller reads and marks as reported: its own, every one to who governs. A send
// under a mandate the caller does not see loses the mandate. The rows given are not changed.
func (d *DB) ownDeliveries(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		var creator int64
		if id := intPtr(row, creatorKeyColumn); id != nil {
			creator = *id
		}
		if !core.MayUseRow(creator, d.keyCaller) {
			continue
		}
		if !d.keyCaller.SeesMandate(intPtr(row, mandateKeyColumn)) {
			row = maps.Clone(row)
			row["mandat_id"], row["mandat"], row["supervision"] = nil, nil, nil
		}
		out = append(out, row)
	}
	return out
}

// seenGroupUsages keeps the mode lines of a group the card shows the caller: those under no mandate, and those of the
// mandates it sees.
func (d *DB) seenGroupUsages(rows []map[string]any) []map[string]any {
	scope := d.keyCaller
	return slices.DeleteFunc(slices.Clone(rows), func(row map[string]any) bool {
		return intPtr(row, "mandat_id") != nil && !scope.SeesMandate(intPtr(row, mandateKeyColumn))
	})
}

// mandateOnConn reads one mandate with the check of its approval, nil when it is not there or when the caller does
// not act under it: a mandate named by a stored row is weighed again for the key that uses it.
func (d *DB) mandateOnConn(ctx context.Context, c *sql.Conn, id int64) (map[string]any, error) {
	row, err := oneRow(ctx, c, guardMandateSQL, id)
	if err != nil || row == nil || !d.keyCaller.HoldsMandate(intPtr(row, creatorKeyColumn)) {
		return nil, err
	}
	return row, nil
}

// mandateEvidenceFrom is a row of mandateOnConn as the automatic way checks it, nil for none.
func mandateEvidenceFrom(row map[string]any) *core.MandateEvidence {
	if row == nil {
		return nil
	}
	return &core.MandateEvidence{State: rowString(row, "etat"), ExpiresAt: rowString(row, "expire_le"),
		ApprovalID: intPtr(row, "parole_id"), ApprovalStatus: rowString(row, "parole_statut"),
		ApprovalSource: rowString(row, "parole_source")}
}

// commitmentMandateOnConn says whether the mandate a mode names is active, allows commitments, and serves the caller.
func (d *DB) commitmentMandateOnConn(ctx context.Context, c *sql.Conn, id *int64) (bool, error) {
	if id == nil {
		return false, nil
	}
	row, err := d.mandateOnConn(ctx, c, *id)
	if err != nil || row == nil {
		return false, err
	}
	return rowString(row, "etat") == core.MandateStateActive && mustInt(row, "engagement") != 0, nil
}

// proposedMandates reads the mandates in the proposed state, those the caller may see.
func (d *DB) proposedMandates(ctx context.Context, c *sql.Conn) ([]ProposedMandate, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM mandat WHERE etat='propose' ORDER BY id")
	if err != nil {
		return nil, err
	}
	out := make([]ProposedMandate, 0, len(rows))
	for _, row := range d.seenMandates(rows) {
		out = append(out, ProposedMandate{
			ID: mustInt(row, "id"), Title: textPtr(row, "titre"), Origin: textPtr(row, "origine"),
			Justification: textPtr(row, "justification"), ProposedLocal: rowString(row, "cree_le"),
		})
	}
	return out, nil
}

// cutProposalMandates takes out of a proposal card what names a mandate the caller does not see: its number in the
// judgment reason and on a send, and the rule it holds. ruleMandate gives the mandate of each rule that has one.
func cutProposalMandates(card *ProposalShowResult, sees func(int64) bool, ruleMandate map[int64]int64) {
	rule := func(id *int64) *int64 {
		if id == nil {
			return nil
		}
		if mandate, held := ruleMandate[*id]; held && !sees(mandate) {
			return nil
		}
		return id
	}
	card.Proposal.RuleID = rule(card.Proposal.RuleID)
	if card.Proposal.JudgmentReason != nil {
		cut := core.WithoutUnseenMandateNumbers(*card.Proposal.JudgmentReason, sees)
		card.Proposal.JudgmentReason = &cut
	}
	for i := range card.Sends {
		send := &card.Sends[i]
		send.RuleID = rule(send.RuleID)
		if send.MandateID != nil && !sees(*send.MandateID) {
			send.MandateID = nil
		}
	}
}

// cutProposalOnConn applies cutProposalMandates for the caller; who governs reads the card as stored.
func (d *DB) cutProposalOnConn(ctx context.Context, c *sql.Conn, card *ProposalShowResult) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	sees, err := d.mandateSightOnConn(ctx, c)
	if err != nil {
		return err
	}
	rows, err := rowMap(ctx, c, "SELECT id, mandat_id FROM main.regle_mode WHERE mandat_id IS NOT NULL")
	if err != nil {
		return err
	}
	ruleMandate := map[int64]int64{}
	for _, row := range rows {
		ruleMandate[mustInt(row, "id")] = mustInt(row, "mandat_id")
	}
	cutProposalMandates(card, sees, ruleMandate)
	if err := d.cutHiddenRulesOnConn(ctx, c, card); err != nil {
		return err
	}
	return nil
}
