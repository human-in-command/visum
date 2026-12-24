// The guards of the writes under a client key's reach (#794). What a command targets and shows is read through the
// cut; every guard reads `main`, so the cut never makes it count less: the cap, the single use of an approval, the
// answered message, the duplicate or uncertain delivery, the members. Its refusal then names nothing the reach does
// not hold. The queries are listed here, by name, for the pure test that checks each of them.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	guardAnsweredSendSQL = "SELECT * FROM main.envoi WHERE message_id=? AND simule=0 AND type='message' " +
		"ORDER BY id DESC LIMIT 1"
	guardAnsweredStatusSQL    = "SELECT statut FROM main.message WHERE id=?"
	guardReservedProposalSQL  = "SELECT * FROM main.envoi WHERE proposition_id=? AND simule=0 ORDER BY id DESC LIMIT 1"
	guardUncertainReactionSQL = "SELECT id FROM main.envoi WHERE message_id=? AND type='reaction' AND simule=0 " +
		"AND ref_message IS NULL AND http IS NULL ORDER BY id DESC LIMIT 1"
	guardUncertainCalendarSQL = "SELECT id, operation FROM main.envoi WHERE type='agenda' AND simule=0 AND " +
		"http IS NULL AND (cle_agenda=? OR evenement_id IS ?) ORDER BY id DESC LIMIT 1"
	guardUncertainMailSQL = "SELECT id FROM main.envoi WHERE type='mail' AND simule=0 AND http IS NULL AND " +
		"cle_mail=? ORDER BY id DESC LIMIT 1"
	guardSentMailSQL = "SELECT id FROM main.envoi WHERE type='mail' AND simule=0 AND http IS NOT NULL AND " +
		"cle_mail=? ORDER BY id DESC LIMIT 1"
	guardUncertainFirstSQL = "SELECT id, le FROM main.envoi WHERE canal_id=? AND type='message' AND simule=0 "
	guardAnsweredAfterSQL  = "SELECT 1 AS n FROM main.message WHERE canal_id=? AND recu_le>? AND " +
		"(de_titulaire=1 OR emetteur IN ('titulaire','assistant','assistant_presume')) " +
		"UNION ALL SELECT 1 FROM main.envoi WHERE canal_id=? AND type='message' AND simule=0 AND le>? LIMIT 1"
	guardAddressHolderSQL = "SELECT i.personne_id FROM main.identite i JOIN main.personne pe ON pe.id=i.personne_id " +
		"WHERE i.type='mail' AND lower(i.valeur)=? AND i.valide_au IS NULL AND pe.archive_le IS NULL ORDER BY i.id LIMIT 1"
	guardSendMembersSQL = "SELECT mail FROM main.canal_membre WHERE canal_id=? AND attendu=1 AND mail IS NOT NULL"
	guardKnownNoMailSQL = "SELECT nom, ref_compte FROM main.canal_membre WHERE canal_id=? AND mail IS NULL "
	guardApprovalSQL    = "SELECT id FROM main.envoi WHERE parole_id=? AND type='mail' AND simule=0"
	// a cited approval counts every send it backs, whatever its type
	guardScopedApprovalSQL = "SELECT id FROM main.envoi WHERE parole_id=? AND simule=0"
	guardOfTheAgentSQL     = "SELECT 1 AS x FROM main.envoi WHERE ref_message=?"
	guardNotesByRefSQL     = "SELECT * FROM main.message WHERE ref_message=?"
	guardNotesByIDSQL      = "SELECT * FROM main.message WHERE id=?"
	guardNotesChannelSQL   = "SELECT type FROM main.canal WHERE id=?"
	guardAutoSendsSQL      = "SELECT e.le, COALESCE(e.client_key_id,0) FROM main.envoi e LEFT JOIN main.canal c ON c.id=e.canal_id " +
		"WHERE e.mode='auto' AND e.simule=0 AND COALESCE(c.type,'')<>'notes' AND e.le>? ORDER BY e.le ASC"
	guardKeyCapsSQL = "SELECT auto_cap_hourly, auto_cap_daily FROM main.client_key WHERE id=?"
)

// reachGuardQueries names every guard query, for the pure test.
var reachGuardQueries = map[string]string{
	"auto send cap":            guardAutoSendsSQL,
	"auto send cap of a key":   guardKeyCapsSQL,
	"kill switch":              guardKillSwitchSQL,
	"kill switch of a key":     guardKeySwitchSQL,
	"mode lines":               guardModeLinesSQL,
	"mandate used":             guardMandateSQL,
	"messages of a wake-up":    guardWakeupMessagesSQL,
	"woken messages":           guardWokenMessagesSQL,
	"groups of a person":       guardPersonGroupsSQL,
	"answered message: send":   guardAnsweredSendSQL,
	"answered message: status": guardAnsweredStatusSQL,
	"reserved proposal":        guardReservedProposalSQL,
	"approval used: send":      guardApprovalSQL,
	"approval used: any send":  guardScopedApprovalSQL,
	"approval of the agent":    guardOfTheAgentSQL,
	"uncertain mail":           guardUncertainMailSQL,
	"sent mail":                guardSentMailSQL,
	"uncertain reaction":       guardUncertainReactionSQL,
	"uncertain calendar write": guardUncertainCalendarSQL,
	"uncertain first message":  guardUncertainFirstSQL,
	"answered after":           guardAnsweredAfterSQL,
	"member guard":             guardSendMembersSQL,
	"address holder":           guardAddressHolderSQL,
	"approval message by ref":  guardNotesByRefSQL,
	"approval message by id":   guardNotesByIDSQL,
	"approval conversation":    guardNotesChannelSQL,
	"members without a mail":   guardKnownNoMailSQL,
	"case held out of reach":   caseOutsideReachSQL,
	"phone held out of reach":  phoneOutsideReachSQL,
}

// holdAddressOnConn keeps, under a reach, the holder of an address the cut shows as nobody's: the call reads the
// address as an unknown one, and the owner's rules on its holder still hold (interlocutorsHeldOnConn).
func (d *DB) holdAddressOnConn(ctx context.Context, c *sql.Conn, address string) error {
	if d.reach == nil {
		return nil
	}
	row, err := oneRow(ctx, c, guardAddressHolderSQL, address)
	if err != nil || row == nil {
		return err
	}
	if id := mustInt(row, "personne_id"); !slices.Contains(d.unseenHolders, id) {
		d.unseenHolders = append(d.unseenHolders, id)
	}
	return nil
}

// interlocutorsHeldOnConn are the contacts of a send with the unseen holders of its addresses, nil when there is none.
func (d *DB) interlocutorsHeldOnConn(ctx context.Context, c *sql.Conn, ids []int64) ([]core.SendInterlocutor, error) {
	if len(d.unseenHolders) == 0 {
		return nil, nil
	}
	return interlocutorsOf(ctx, c, append(slices.Clone(ids), d.unseenHolders...))
}

// sendShownOnConn says whether the reach shows a send, so that a refusal may name it. Always without a reach.
func (d *DB) sendShownOnConn(ctx context.Context, c *sql.Conn, id int64) (bool, error) {
	if d.reach == nil {
		return true, nil
	}
	row, err := oneRow(ctx, c, "SELECT id FROM envoi WHERE id=?", id)
	return row != nil, err
}

// reservedSendOnConn is a stored send as a refusal names it, unnamed when the reach does not show it.
func (d *DB) reservedSendOnConn(ctx context.Context, c *sql.Conn, row map[string]any) (core.ReservedSend, error) {
	existing := reservedSend(row)
	shown, err := d.sendShownOnConn(ctx, c, mustInt(row, "id"))
	if err != nil || shown {
		return existing, err
	}
	return core.ReservedSend{ID: "?", Delivered: existing.Delivered}, nil
}

// checkAutoSendCapReached is checkAutoSendCapOnConn, its refusal stripped of every figure under a reach.
func (d *DB) checkAutoSendCapReached(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location,
	tr *core.Translator) error {
	err := d.checkAutoSendCapOnConn(ctx, c, nowISO, loc, tr)
	var refusals *core.RefusalsError
	if d.reach == nil || !errors.As(err, &refusals) {
		return err
	}
	return core.NewRefusals(core.ScopedCapRefusals(refusals.Refusals, tr)...)
}

// scopedApprovalOnConn weighs the notes message a key with a reach cites, reading it and its uses in `main`: the
// message and its check, or the one refusal (core.VerifyScopedApproval). Nothing is written.
func (d *DB) scopedApprovalOnConn(ctx context.Context, c *sql.Conn, notesID, now string,
	tr *core.Translator) (map[string]any, core.ApprovalCheck, error) {
	message, err := notesMessageOnConn(ctx, c, notesID)
	if err != nil {
		return nil, core.ApprovalCheck{}, err
	}
	msg, err := notesMessageForCheckOnConn(ctx, c, message)
	if err != nil {
		return nil, core.ApprovalCheck{}, err
	}
	used := false
	if message != nil {
		if used, err = d.messageApprovalSpentOnConn(ctx, c, mustInt(message, "id")); err != nil {
			return nil, core.ApprovalCheck{}, err
		}
	}
	check, err := core.VerifyScopedApproval(msg, used, now, tr)
	return message, check, err
}

// messageApprovalSpentOnConn says whether any approval recorded on a message already backs a write of the whole
// database, this call's own claims apart.
func (d *DB) messageApprovalSpentOnConn(ctx context.Context, c *sql.Conn, messageID int64) (bool, error) {
	rows, err := rowMap(ctx, c, "SELECT id FROM parole WHERE canal_fil=0 AND canal_msg=?", messageID)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		id := mustInt(row, "id")
		used, err := d.approvalSpentOnConn(ctx, c, id)
		if err != nil || used {
			return used, err
		}
	}
	return false, nil
}

// approvalSpentOnConn is messageApprovalSpentOnConn for one stored approval. A send of uncertain outcome counts: its
// line stays, where a send that proved nothing left is removed with its reservation.
func (d *DB) approvalSpentOnConn(ctx context.Context, c *sql.Conn, approvalID int64) (bool, error) {
	if d.callClaims[approvalID] {
		return false, nil
	}
	used, err := approvalUsedOnConn(ctx, c, approvalID)
	if err != nil || used {
		return used, err
	}
	send, err := oneRow(ctx, c, guardScopedApprovalSQL, approvalID)
	return send != nil, err
}

// claimApprovalOnConn spends a verified approval at the instant it is accepted, in the same transaction: it is used
// once, whatever the write. The claim is this call's own, dropped when the command fails.
func (d *DB) claimApprovalOnConn(ctx context.Context, c *sql.Conn, approvalID int64, now string) error {
	if d.callClaims[approvalID] {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT INTO parole_usage (parole_id, commande, le) VALUES (?,?,?)",
		approvalID, "cited approval", now); err != nil {
		return err
	}
	if d.callClaims == nil {
		d.callClaims = map[int64]bool{}
	}
	d.callClaims[approvalID] = true
	return nil
}

// CallClaims lists the approvals this call claimed.
func (d *DB) CallClaims() []int64 { return core.SortedIDs(d.callClaims) }

// ReachShows says whether the reach shows a row of a shadowed table: always without a reach.
func (d *DB) ReachShows(ctx context.Context, table string, id int64) (bool, error) {
	if d.reach == nil {
		return true, nil
	}
	if err := checkIdentifier(table); err != nil {
		return false, err
	}
	shown := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id FROM "+table+" WHERE id=?", id)
		shown = row != nil
		return err
	})
	return shown, err
}
