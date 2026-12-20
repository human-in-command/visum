// Absent-event re-reading before a collection write transaction (ported from `relire_absents` and
// `relire_absents_sans_risque` of `assistant/collecte.py`, visum#167). Reads SQLite strictly
// read-only and releases the connection BEFORE calling any external calendar reader.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// RereadAbsentOptions configures absent-event re-reading before a collection write transaction.
type RereadAbsentOptions struct {
	System         string
	AccountID      *int64
	Now            string
	Calendars      string
	CalendarFilter bool
	Translator     *core.Translator
}

// RereadAbsentEvents reads upcoming stored meetings missing from a complete calendar window
// (`relire_absents`, visum#167) and re-reads them by id through reader. It NEVER mutates SQLite and
// NEVER holds a database connection while calling reader.ReadEvent. When collection.CalendarRead is
// nil (partial read), it does nothing so events are never cancelled on a truncated reading.
func (d *DB) RereadAbsentEvents(ctx context.Context, reader core.ConnectorCalendarRead,
	collection *core.Collection, opts RereadAbsentOptions) error {
	if collection == nil || collection.CalendarRead == nil || reader == nil {
		return nil
	}
	now := opts.Now
	if now == "" {
		now = d.nowISO()
	}
	known, rereadCursors, err := d.loadAbsentRereadState(ctx, opts.System, opts.AccountID, now)
	if err != nil {
		return err
	}
	readRefs := make(map[string]bool, len(collection.Events))
	for _, ev := range collection.Events {
		readRefs[ev.Ref] = true
	}
	missing := core.AbsentEvents(known, readRefs, *collection.CalendarRead, now)
	if len(missing) == 0 {
		return nil
	}
	moved := core.MovedSeries(missing, known, collection.Events, now)
	for _, match := range moved {
		collection.Events[match.NewIndex].Previous = &core.EventSnapshot{
			Start: match.Missing.Start, End: match.Missing.End,
			Cancelled: match.Missing.Cancelled, OwnerAnswer: match.Missing.OwnerAnswer,
		}
	}
	for _, row := range missing {
		if _, ok := moved[row.ICalUID]; ok {
			collection.RemovedEvents = append(collection.RemovedEvents, row.ID)
		}
	}
	toRead := selectEventsToReread(missing, moved, rereadCursors, now)
	return rereadMissingFromSource(ctx, reader, collection, toRead, opts)
}

// RereadAbsentEventsSafe wraps RereadAbsentEvents so any failure becomes a content-free warning
// and leaves collection restored to its pre-reread state (`relire_absents_sans_risque`).
func (d *DB) RereadAbsentEventsSafe(ctx context.Context, reader core.ConnectorCalendarRead,
	collection *core.Collection, opts RereadAbsentOptions) {
	if collection == nil {
		return
	}
	origEvents := make([]core.SourceEvent, len(collection.Events))
	copy(origEvents, collection.Events)
	if err := d.RereadAbsentEvents(ctx, reader, collection, opts); err != nil {
		for i := range origEvents {
			origEvents[i].Previous = nil
		}
		collection.Events = origEvents
		collection.RemovedEvents = nil
		collection.RereadEvents = nil
		tr := ruleTranslator(opts.Translator)
		collection.Warnings = append(collection.Warnings,
			tr.T("msg.collecte.meeting_reread_failed",
				core.StringParam("erreur", safeRereadErrorLabel(err))))
	}
}

func (d *DB) loadAbsentRereadState(ctx context.Context, system string, accountID *int64,
	now string) ([]core.StoredEventForAbsence, map[string]string, error) {
	var known []core.StoredEventForAbsence
	cursors := map[string]string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT e.id, e.ref_evenement, e.ical_uid, e.sujet, e.debut, e.fin, e.vu_le, "+
				"e.signature, e.annule, e.est_organisateur, e.bloc, e.reponse_titulaire, "+
				"e.organisateur_nom, e.agenda_id, e.agenda_nom "+
				"FROM evenement e JOIN canal c ON c.id=e.canal_id "+
				"WHERE c.systeme=? AND e.fin>? AND (? IS NULL OR e.compte_id=?)",
			system, now, int64PtrOrNil(accountID), int64PtrOrNil(accountID))
		if err != nil {
			return err
		}
		known = make([]core.StoredEventForAbsence, 0, len(rows))
		for _, r := range rows {
			known = append(known, core.StoredEventForAbsence{
				ID: mustInt(r, "id"), Ref: rowString(r, "ref_evenement"),
				ICalUID: rowString(r, "ical_uid"), Subject: rowString(r, "sujet"),
				Start: rowString(r, "debut"), End: rowString(r, "fin"),
				SeenAt: rowString(r, "vu_le"), Signature: rowString(r, "signature"),
				Cancelled: rowBool(r, "annule"), OwnerOrganizes: rowBool(r, "est_organisateur"),
				Block: rowBool(r, "bloc"), OwnerAnswer: rowString(r, "reponse_titulaire"),
				OrganizerName: rowString(r, "organisateur_nom"),
				AgendaID:      rowString(r, "agenda_id"), AgendaName: rowString(r, "agenda_nom"),
			})
		}
		cRows, err := rowMap(ctx, c,
			"SELECT cle, valeur FROM curseur WHERE systeme='agenda' AND compte_id=0 AND cle LIKE 'relu:%'")
		if err != nil {
			return err
		}
		for _, r := range cRows {
			cursors[rowString(r, "cle")] = rowString(r, "valeur")
		}
		return nil
	})
	return known, cursors, err
}

func selectEventsToReread(missing []core.StoredEventForAbsence, moved map[string]core.MovedSeriesMatch,
	rereadCursors map[string]string, now string) []core.StoredEventForAbsence {
	nowTime, err := core.ParseUTC(now)
	limit := ""
	if err == nil {
		limit = core.ToUTCISO(nowTime.Add(-time.Duration(core.EventRereadIntervalHours) * time.Hour))
	}
	out := make([]core.StoredEventForAbsence, 0, min(len(missing), core.EventRereadsPerPass))
	for _, row := range missing {
		if _, isMoved := moved[row.ICalUID]; isMoved {
			continue
		}
		if rereadCursors["relu:"+row.Ref] >= limit && limit != "" {
			continue
		}
		out = append(out, row)
		if len(out) >= core.EventRereadsPerPass {
			break
		}
	}
	return out
}

func rereadMissingFromSource(ctx context.Context, reader core.ConnectorCalendarRead,
	collection *core.Collection, toRead []core.StoredEventForAbsence, opts RereadAbsentOptions) error {
	calendars := ""
	if opts.CalendarFilter {
		calendars = opts.Calendars
		if strings.TrimSpace(calendars) == "" {
			calendars = "*"
		}
	}
	tr := ruleTranslator(opts.Translator)
	for _, row := range toRead {
		found, err := reader.ReadEvent(ctx, row.Ref, calendars)
		if err != nil {
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || (ce.Status != 404 && ce.Status != 410) {
				collection.Warnings = append(collection.Warnings,
					tr.T("msg.collecte.meeting_reread_failed",
						core.StringParam("erreur", safeRereadErrorLabel(err))))
				break
			}
			found = nil
		}
		collection.RereadEvents = append(collection.RereadEvents, row.Ref)
		if len(found) == 0 {
			collection.RemovedEvents = append(collection.RemovedEvents, row.ID)
			continue
		}
		ev := mergeRereadEvent(found[0], row)
		if ev.Cancelled || ev.Signature != row.Signature {
			collection.Events = append(collection.Events, ev)
		}
	}
	return nil
}

func mergeRereadEvent(ev core.SourceEvent, stored core.StoredEventForAbsence) core.SourceEvent {
	ev.Ref = stored.Ref
	ev.Change = core.EventModified
	ev.Reread = true
	ev.Start = firstNonEmpty(ev.Start, stored.Start)
	ev.End = firstNonEmpty(ev.End, stored.End)
	ev.Subject = firstNonEmpty(ev.Subject, stored.Subject)
	ev.ICalUID = firstNonEmpty(ev.ICalUID, stored.ICalUID)
	ev.OrganizerName = firstNonEmpty(ev.OrganizerName, stored.OrganizerName)
	ev.AgendaID = firstNonEmpty(ev.AgendaID, stored.AgendaID)
	ev.AgendaName = firstNonEmpty(ev.AgendaName, stored.AgendaName)
	return ev
}

func safeRereadErrorLabel(err error) string {
	var ce *core.ConnectorError
	if errors.As(err, &ce) && ce.Code != "" {
		return ce.Code
	}
	if errors.Is(err, context.Canceled) {
		return "context_canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "context_deadline_exceeded"
	}
	return "reread_error"
}
