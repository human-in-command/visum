// The native `proposal decide` write (ported from `cmd_proposition_decider`, `_question_le`, `parole_deja_utilisee`
// and `regler_messages` of `assistant/services_envoi.py`): the facts the approval is checked against, the owner's
// answer with its effects in one transaction (the answer, the proposal decided, the waiting messages settled), and the
// rules that were shown for the proposal.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ErrProposalNotDecidable refuses an answer to a proposal that is no longer open or was never asked to the owner.
var ErrProposalNotDecidable = errors.New("proposal not open for an answer")

// ProposalDecisionFacts is a proposal as an answer reads it: its state, the text proposed, and when the question was
// asked to the owner.
type ProposalDecisionFacts struct {
	ID         int64
	State      string
	Action     string
	Text       *string
	Judgment   *string // the automatic-send judgment, "yes" or "no" in its stored spelling
	QuestionAt string
}

// ProposalDecisionFactsOf reads the proposal an answer is about; ErrProposalNotFound when it is not there.
func (d *DB) ProposalDecisionFactsOf(ctx context.Context, id int64) (ProposalDecisionFacts, error) {
	var facts ProposalDecisionFacts
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM proposition WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrProposalNotFound, id)
		}
		again, err := oneRow(ctx, c, "SELECT MAX(le) AS le FROM historique WHERE table_nom='proposition' AND ligne_id=? "+
			"AND champ='action' AND apres='propose'", id)
		if err != nil {
			return err
		}
		question, err := core.LaterInstant(rowString(row, "cree_le"), rowString(again, "le"))
		if err != nil {
			return fmt.Errorf("read when proposal #%d was asked: %w", id, err)
		}
		facts = ProposalDecisionFacts{ID: id, State: rowString(row, "etat"), Action: rowString(row, "action"),
			Text: textPtr(row, "texte"), Judgment: textPtr(row, "jugement_auto"), QuestionAt: question}
		return nil
	})
	return facts, err
}

// ApprovalUsed says whether an approval already backs an answer, a mail send or another gated write
// (`parole_deja_utilisee`, #742): an approval serves once. The claim this call made for a key with a reach is its own.
func (d *DB) ApprovalUsed(ctx context.Context, approvalID int64) (bool, error) {
	if d.scopedClaims[approvalID] {
		return false, nil
	}
	used := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		claimed, err := approvalClaimedOnConn(ctx, c, approvalID)
		if err != nil || claimed {
			used = claimed
			return err
		}
		answer, err := oneRow(ctx, c, "SELECT id FROM reponse_titulaire WHERE parole_id=? AND proposition_id IS NOT NULL",
			approvalID)
		if err != nil || answer != nil {
			used = answer != nil
			return err
		}
		send, err := oneRow(ctx, c, "SELECT id FROM envoi WHERE parole_id=? AND type='mail' AND simule=0", approvalID)
		used = send != nil
		return err
	})
	return used, err
}

// ProposalDecisionInput is one answer of the owner: what was said, the text it authorizes, the verdict computed from
// the judgment, and the approval that backs it.
type ProposalDecisionInput struct {
	ProposalID int64
	Answer     string
	FinalText  *string
	Remark     *string
	Verdict    string
	ApprovalID int64
	By         string
	Now        string
}

// ProposalDecisionResult is the answer written and the messages it settled.
type ProposalDecisionResult struct {
	AnswerID   int64
	SettledIDs []int64
	Status     string // the status the settled messages got, "" when none was settled
}

// DecideProposal writes the owner's answer in one transaction: the answer, the proposal decided, and, for "no
// follow-up" or "refused", the messages that waited on the proposal. A proposal that is no longer open writes nothing.
func (d *DB) DecideProposal(ctx context.Context, in ProposalDecisionInput) (ProposalDecisionResult, error) {
	var out ProposalDecisionResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM proposition WHERE id=?", in.ProposalID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrProposalNotFound, in.ProposalID)
		}
		if !core.ProposalDecidable(rowString(row, "etat"), rowString(row, "action")) {
			return fmt.Errorf("%w: #%d", ErrProposalNotDecidable, in.ProposalID)
		}
		out.AnswerID, err = d.insertTracedOnConn(ctx, c, "reponse_titulaire", in.By, in.ApprovalID, false,
			Field{Name: "proposition_id", Value: in.ProposalID}, Field{Name: "reponse", Value: in.Answer},
			Field{Name: "texte_final", Value: textPtrValue(in.FinalText)}, Field{Name: "parole_id", Value: in.ApprovalID},
			Field{Name: "verdict", Value: in.Verdict}, Field{Name: "remarque", Value: textPtrValue(in.Remark)})
		if err != nil {
			return err
		}
		if _, err = d.updateTracedOnConn(ctx, c, "proposition", in.ProposalID, in.By, in.ApprovalID,
			Field{Name: "etat", Value: core.ProposalStateDecided}); err != nil {
			return err
		}
		settlement, settles := core.DecisionSettlement(in.Answer)
		if !settles {
			return nil
		}
		out.Status = settlement.Status
		out.SettledIDs, err = d.settleWaitingMessages(ctx, c, row, settlement, in.ProposalID, in.By, in.ApprovalID, in.Now)
		return err
	})
	return out, err
}

// settleWaitingMessages is `regler_messages`: the messages the proposal held as proposed get the status of the
// decision or drop, with its coded reason and optional approval behind it.
func (d *DB) settleWaitingMessages(ctx context.Context, c *sql.Conn, proposal map[string]any,
	settlement core.Settlement, proposalID int64, by string, approvalID int64, now string) ([]int64, error) {
	rows, err := rowMap(ctx, c, "SELECT s.id, s.message_id, s.le, s.raison FROM message_statut s JOIN message m "+
		"ON m.id=s.message_id WHERE m.statut='propose' AND s.statut='propose' AND (m.canal_id=? OR m.id=?) "+
		"ORDER BY s.le, s.id", nullableInt64Arg(intPtr(proposal, "canal_id")), nullableInt64Arg(intPtr(proposal, "message_id")))
	if err != nil {
		return nil, err
	}
	statuses := make([]core.ProposedStatus, 0, len(rows))
	for _, r := range rows {
		statuses = append(statuses, core.ProposedStatus{ID: mustInt(r, "id"), MessageID: mustInt(r, "message_id"),
			Reason: rowString(r, "raison"), At: rowString(r, "le")})
	}
	target := int64(0)
	if id := intPtr(proposal, "message_id"); id != nil {
		target = *id
	}
	ids := core.ProposalMessageIDs(proposalID, target, statuses)
	for _, id := range ids {
		if err := d.AddStateOnConn(ctx, c, "message_statut", id, settlement.Status, by,
			core.SettlementReason(settlement.Code, proposalID), approvalID, now); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// ShownRule is a rule that was shown for a proposal and still applies, as the question after a refusal lists it.
type ShownRule struct {
	ID     int64
	Text   string
	ToSort bool
	EndsAt *string
}

// RulesShownFor lists the rules shown for a proposal that are neither removed nor past their end date at now, oldest
// first (`apres_decision`).
func (d *DB) RulesShownFor(ctx context.Context, proposalID int64, now string) ([]ShownRule, error) {
	out := []ShownRule{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT r.id, r.texte, r.a_trier, r.fin_le, r.retiree_le FROM rule r WHERE r.id IN "+
			"(SELECT DISTINCT rule_id FROM rule_shown WHERE proposition_id=?) ORDER BY r.id", proposalID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			ends := textPtr(r, "fin_le")
			if rowString(r, "retiree_le") != "" || (ends != nil && *ends != "" && *ends <= now) {
				continue
			}
			out = append(out, ShownRule{ID: mustInt(r, "id"), Text: rowString(r, "texte"),
				ToSort: mustInt(r, "a_trier") != 0, EndsAt: ends})
		}
		return nil
	})
	return out, err
}
