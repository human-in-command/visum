// The urgency lines of `brief` (`_urgences`): what cannot wait in the day view — sends of unknown fate, sources no
// longer read, approvals not sent, wake-ups, mandates, late answers and unanswered invitations.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// briefUrgencies is `_urgences` (the parts the ported store reads answer).
func (d *DB) briefUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) ([]string, *DeferredQualification, error) {
	lines := []string{}
	sinceRow := ""
	if now, err := core.ParseUTC(nowISO); err == nil {
		sinceRow = core.ToUTCISO(now.AddDate(0, 0, -briefCollectionDays))
	}
	for _, part := range []func() ([]string, error){
		func() ([]string, error) { return briefUncertainSends(ctx, c, sinceRow, scope) },
		func() ([]string, error) { return d.briefSourceWarnings(ctx, c, sinceRow) },
		func() ([]string, error) { return briefUnsentApprovals(ctx, c, sinceRow, scope) },
		func() ([]string, error) { return d.briefOwnerWaits(ctx, c) },
	} {
		found, err := part()
		if err != nil {
			return nil, nil, err
		}
		lines = append(lines, found...)
	}
	deferred, err := deferredQualifications(ctx, c, tr)
	if err != nil {
		return nil, nil, err
	}
	if deferred != nil {
		lines = append(lines, fmt.Sprintf("%d qualification(s) put off on sent messages, still to do",
			len(deferred.Contacts)+len(deferred.Subjects)))
	}
	for _, part := range []func() ([]string, error){
		func() ([]string, error) { return briefUnreportedSends(ctx, c) },
		func() ([]string, error) { return briefLateUrgencies(ctx, c, nowISO, loc, scope) },
		func() ([]string, error) { return briefInvitationUrgencies(ctx, c, nowISO, loc, tr, scope) },
	} {
		found, err := part()
		if err != nil {
			return nil, nil, err
		}
		lines = append(lines, found...)
	}
	return lines, deferred, nil
}

// briefUncertainSendsSQL is the sends of unknown fate, sealed send records hidden (#695). Pure SQL text.
func briefUncertainSendsSQL() string {
	return "SELECT e.id, e.canal_id, c.titre AS canal FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id " +
		"WHERE e.simule=0 AND e.ref_message IS NULL AND e.http IS NULL AND e.le>? AND " +
		unsealedSendCondition("e") + " ORDER BY e.id"
}

// briefUncertainSends names the sends nobody knows the fate of.
func briefUncertainSends(ctx context.Context, c *sql.Conn, sinceRow string, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	uncertainRows, err := rowMap(ctx, c, briefUncertainSendsSQL(), sinceRow)
	if err != nil {
		return nil, err
	}
	for _, row := range scopedRows(uncertainRows, "canal_id", scope) {
		where := rowString(row, "canal")
		if where == "" {
			where = "-"
		}
		lines = append(lines, fmt.Sprintf("send %d (%s): nobody knows whether it left; look in the conversation, then `visum delivery resolve %d`",
			mustInt(row, "id"), where, mustInt(row, "id")))
	}
	return lines, nil
}

// briefSourceWarnings names the sources no longer read and the suspension of automatic sends.
func (d *DB) briefSourceWarnings(ctx context.Context, c *sql.Conn, sinceRow string) ([]string, error) {
	lines := []string{}
	connectorRows, err := rowMap(ctx, c,
		"SELECT DISTINCT connecteur FROM passe WHERE mode<>'a_sec' AND debut>?", sinceRow) //nolint:misspell // stored pass mode, shared with Python
	if err != nil {
		return nil, err
	}
	for _, connectorRow := range connectorRows {
		connector := rowString(connectorRow, "connecteur")
		passRows, err := rowMap(ctx, c,
			"SELECT erreurs FROM passe WHERE connecteur IS ? AND mode<>'a_sec' ORDER BY id DESC LIMIT ?",
			connector, core.ViewFailingPasses)
		if err != nil {
			return nil, err
		}
		errTexts := make([]string, 0, len(passRows))
		for _, pass := range passRows {
			errTexts = append(errTexts, rowString(pass, "erreurs"))
		}
		if core.IsSourceFailing(errTexts, briefWarningPrefix) {
			lines = append(lines, fmt.Sprintf("%s is not being read any more: what follows may be out of date", connector))
		}
	}
	if suspended, err := d.autoSuspendedOnConn(ctx, c); err != nil {
		return nil, err
	} else if suspended {
		lines = append(lines, "automatic sends are suspended")
	}
	return lines, nil
}

// briefUnsentApprovalsSQL is the approved proposals not sent, sealed proposals hidden (#695). Pure SQL text.
func briefUnsentApprovalsSQL() string {
	return `
		SELECT p.id, p.canal_id, p.destinataires, c.titre FROM proposition p
		JOIN reponse_titulaire r ON r.id=(SELECT MAX(id) FROM reponse_titulaire WHERE proposition_id=p.id)
		LEFT JOIN canal c ON c.id=p.canal_id
		WHERE p.etat='decidee' AND r.reponse IN ('valide_tel_quel','corrige') AND r.cree_le>?
		  AND NOT EXISTS (SELECT 1 FROM envoi e WHERE e.simule=0
						  AND (e.proposition_id=p.id OR (e.canal_id=p.canal_id AND e.le>=r.cree_le)))
		  AND NOT EXISTS (SELECT 1 FROM message m WHERE m.canal_id=p.canal_id AND m.recu_le>=r.cree_le
						  AND m.emetteur IN ('titulaire','assistant','assistant_presume'))
		  AND ` + unsealedProposalCondition("p") + ` ORDER BY p.id`
}

// briefUnsentApprovals names the proposals approved and not sent.
func briefUnsentApprovals(ctx context.Context, c *sql.Conn, sinceRow string, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	approvedRows, err := rowMap(ctx, c, briefUnsentApprovalsSQL(), sinceRow)
	if err != nil {
		return nil, err
	}
	for _, row := range scopedRows(approvedRows, "canal_id", scope) {
		where := rowString(row, "destinataires")
		if where == "" {
			where = rowString(row, "titre")
		}
		if where == "" {
			where = "-"
		}
		lines = append(lines, fmt.Sprintf("proposal %d (%s): approved, not sent", mustInt(row, "id"), where))
	}
	return lines, nil
}

// briefOwnerWaitWakeupsSQL counts the wake-ups not seen, sealed wake-ups hidden from the count (#695).
// Pure SQL text.
func briefOwnerWaitWakeupsSQL() string {
	return "SELECT COUNT(*) AS n, MAX(id) AS last_id FROM reveil WHERE suite IS NULL AND pris_en_compte_le IS NULL " +
		"AND COALESCE(detail,'')<>'ombre' AND " + unsealedWakeupCondition("reveil") //nolint:misspell // stored wakeup shadow mark, shared with Python
}

// briefOwnerWaits names the wake-ups not seen and the mandates waiting for the owner.
func (d *DB) briefOwnerWaits(ctx context.Context, c *sql.Conn) ([]string, error) {
	lines := []string{}
	wakeupRow, err := oneRow(ctx, c, briefOwnerWaitWakeupsSQL()+" AND "+d.wakeupView.waiting("reveil"))
	if err != nil {
		return nil, err
	}
	if wakeupRow != nil {
		if n, _ := mapInt(wakeupRow, "n"); n > 0 {
			last, _ := mapInt(wakeupRow, "last_id")
			lines = append(lines, fmt.Sprintf("%d wake-up(s) not seen, the last: `visum wakeup show %d`", n, last))
		}
	}
	mandateRows, err := rowMap(ctx, c, "SELECT id, titre, client_key_id FROM mandat WHERE etat='propose' ORDER BY id")
	if err != nil {
		return nil, err
	}
	for _, row := range d.seenMandates(mandateRows) {
		lines = append(lines, fmt.Sprintf("mandate %d waits for the owner: %s", mustInt(row, "id"), rowString(row, "titre")))
	}
	return lines, nil
}

// briefUnreportedSendsSQL counts the automatic sends still to report, sealed send records hidden from the
// count (#695). Pure SQL text.
func briefUnreportedSendsSQL() string {
	return `
		SELECT COUNT(*) AS n FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
		WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND ` +
		unsealedSendCondition("e") + ` AND NOT EXISTS
		  (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu')`
}

// briefUnreportedSends counts the automatic sends still to report.
func briefUnreportedSends(ctx context.Context, c *sql.Conn) ([]string, error) {
	lines := []string{}
	unreportedRow, err := oneRow(ctx, c, briefUnreportedSendsSQL())
	if err != nil {
		return nil, err
	}
	if unreportedRow != nil {
		if n, _ := mapInt(unreportedRow, "n"); n > 0 {
			lines = append(lines, fmt.Sprintf("%d automatic send(s) to report to the owner", n))
		}
	}
	return lines, nil
}

// briefLateUrgencies names the late answers.
func briefLateUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	late, err := briefLateReplies(ctx, c, nowISO, loc, scope)
	if err != nil {
		return nil, err
	}
	for _, item := range late[:min(core.ViewShortList, len(late))] {
		lines = append(lines, fmt.Sprintf("message %d, the answer is late: %s", item.id, item.title))
	}
	if len(late) > core.ViewShortList {
		lines = append(lines, fmt.Sprintf("and %d more late answers", len(late)-core.ViewShortList))
	}
	return lines, nil
}

// briefInvitationUrgencies names the invitations without an answer.
func briefInvitationUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	_, farEnd, err := core.DaysWindow(nowISO, 3650, 0, loc)
	if err != nil {
		return nil, err
	}
	events, err := agendaEventsQuery(ctx, c, nowISO, farEnd, nowISO, false, loc)
	if err != nil {
		return nil, err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	invitations := []core.AgendaEvent{}
	for _, ev := range agendaPendingEvents(scopedEvents(events, scope)) {
		decision := core.CurrentAgendaDecision(ev, decisions)
		if decision != nil && containsString(core.AgendaDecisionsWithoutReply, decision.Decision) {
			continue
		}
		invitations = append(invitations, ev)
	}
	for _, ev := range invitations[:min(core.ViewShortList, len(invitations))] {
		subject := "-"
		if ev.Subject != nil && *ev.Subject != "" {
			subject = *ev.Subject
		}
		local := ""
		if ev.StartISO != "" {
			if parsed, perr := core.ParseUTC(ev.StartISO); perr == nil {
				local = briefShortLocal(core.LocalISO(parsed, loc))
			}
		}
		lines = append(lines, tr.T("msg.services_vues.invitation", core.StringParam("sujet", subject), core.StringParam("le", local), core.IntParam("id", ev.ID)))
	}
	if len(invitations) > core.ViewShortList {
		lines = append(lines, fmt.Sprintf("and %d more invitations without an answer", len(invitations)-core.ViewShortList))
	}
	return lines, nil
}
