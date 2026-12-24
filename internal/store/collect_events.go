// Calendar event SQL ingest and absent-event re-reading (ported from `_enregistrer_evenement`,
// `_ecrire_champs_agenda`, `_ecrit_par_nous`, `relire_absents` and `relire_absents_sans_risque`
// of `assistant/collecte.py`). Event ingest runs inside the caller's open transaction; absent-event
// re-reading reads SQLite read-only and releases the connection BEFORE calling any external source.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// EventIngestCounts summarizes calendar event outcomes in one collection batch.
type EventIngestCounts struct {
	New       int
	Modified  int
	Unchanged int
}

// ingestEvents applies confirmed removals, reread cursors and collected events in the exact order
// of `ecrire_resultat`. Fatal savepoint/context errors abort the entire batch.
func (b *ingestBatch) ingestEvents(ctx context.Context, c *sql.Conn,
	collection core.Collection, res *IngestResult) error {
	if err := b.applyRemovedAndRereadEvents(ctx, c, collection.RemovedEvents, collection.RereadEvents); err != nil {
		return err
	}
	sorted := make([]core.SourceEvent, len(collection.Events))
	copy(sorted, collection.Events)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Start < sorted[j].Start
	})
	for _, ev := range sorted {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %w", errIngestAborted, err)
		}
		if problem := core.ValidateIngestEvent(ev); problem != "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("event skipped: %s", problem))
			res.FailedEvents = appendUniqueString(res.FailedEvents, ev.Ref)
			continue
		}
		var change string
		var tmpWakeups []core.WakeupMessage
		err := b.underSavepoint(ctx, c, "evt", func() error {
			var eerr error
			change, eerr = b.ingestOneEvent(ctx, c, ev, &tmpWakeups)
			return eerr
		})
		if err != nil {
			if isFatalIngestError(ctx, err) {
				return err
			}
			res.Warnings = append(res.Warnings, b.tr.T("msg.collecte.event_skipped",
				core.StringParam("erreur", "store error"),
				core.StringParam("ref", ev.Ref)))
			res.FailedEvents = appendUniqueString(res.FailedEvents, ev.Ref)
			continue
		}
		addEventCount(&res.Events, change)
		res.Messages = append(res.Messages, tmpWakeups...)
	}
	return nil
}

func (b *ingestBatch) applyRemovedAndRereadEvents(ctx context.Context, c *sql.Conn,
	removed []int64, reread []string) error {
	for _, eid := range removed {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %w", errIngestAborted, err)
		}
		if _, err := b.db.updateOnConn(ctx, c, "evenement", eid, "code", 0,
			Field{Name: "annule", Value: int64(1)}); err != nil {
			if errors.Is(err, ErrRowNotFound) {
				continue
			}
			return err
		}
	}
	for _, ref := range reread {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %w", errIngestAborted, err)
		}
		if ref == "" {
			continue
		}
		if err := setCursorOnConn(ctx, c, "agenda", "relu:"+ref, b.now, 0, b.now); err != nil {
			return err
		}
	}
	return nil
}

func addEventCount(dst *EventIngestCounts, change string) {
	switch change {
	case core.EventNew:
		dst.New++
	case core.EventModified:
		dst.Modified++
	default:
		dst.Unchanged++
	}
}

func (b *ingestBatch) ingestOneEvent(ctx context.Context, c *sql.Conn, ev core.SourceEvent,
	wakeups *[]core.WakeupMessage) (string, error) {
	canalAgID, accountID, spaceID, err := b.ensureEventAgendaChannel(ctx, c, ev)
	if err != nil {
		return "", err
	}
	row, err := lookupEventRowOnConn(ctx, c, canalAgID, ev.Ref)
	if err != nil {
		return "", err
	}
	if row != nil && rowString(row, "signature") == ev.Signature {
		return core.EventUnchanged, b.refreshUnchangedEvent(ctx, c, row, ev, canalAgID, accountID, spaceID)
	}
	before, change := eventBeforeAndChange(row, ev)
	pid, err := b.resolveEventOrganizer(ctx, c, ev, row, canalAgID)
	if err != nil {
		return "", err
	}
	if err := b.upsertEventRow(ctx, c, row, ev, pid, canalAgID, accountID, spaceID); err != nil {
		return "", err
	}
	silent, err := b.shouldStaySilentOnEvent(ctx, c, ev, change)
	if err != nil {
		return "", err
	}
	if silent {
		return change, nil
	}
	return change, b.maybeEmitEventMessage(ctx, c, ev, before, change, pid, accountID, wakeups)
}

func (b *ingestBatch) ensureEventAgendaChannel(ctx context.Context, c *sql.Conn,
	ev core.SourceEvent) (int64, *int64, *int64, error) {
	ref := "agenda"
	if ev.AgendaID != "" {
		ref = "agenda:" + ev.AgendaID
	}
	title := ev.AgendaName
	if title == "" {
		title = "Agenda"
	}
	src := &core.SourceChannel{Ref: ref, Type: core.ChannelAgenda, Title: title}
	cid, _, err := b.ensureChannel(ctx, c, ref, src)
	if err != nil {
		return 0, nil, nil, err
	}
	accountID, spaceID := b.accountID, b.spaceID
	if accountID == nil {
		row, err := oneRow(ctx, c, "SELECT compte_id, espace_id FROM canal WHERE id=?", cid)
		if err != nil {
			return 0, nil, nil, err
		}
		if row != nil {
			accountID, spaceID = intPtr(row, "compte_id"), intPtr(row, "espace_id")
		}
	}
	return cid, accountID, spaceID, nil
}

func lookupEventRowOnConn(ctx context.Context, c *sql.Conn, canalID int64, ref string) (map[string]any, error) {
	const cols = "id, signature, signature_agenda, debut, fin, annule, reponse_titulaire, organisateur_id"
	row, err := oneRow(ctx, c,
		"SELECT "+cols+" FROM evenement WHERE canal_id=? AND ref_evenement=?", canalID, ref)
	if err != nil || row != nil {
		return row, err
	}
	return oneRow(ctx, c,
		"SELECT "+cols+" FROM evenement WHERE canal_id IS NULL AND ref_evenement=?", ref)
}

func (b *ingestBatch) refreshUnchangedEvent(ctx context.Context, c *sql.Conn, row map[string]any,
	ev core.SourceEvent, canalAgID int64, accountID, spaceID *int64) error {
	eid := mustInt(row, "id")
	if _, err := c.ExecContext(ctx,
		"UPDATE evenement SET vu_le=?, annule=?, canal_id=?, "+
			"compte_id=COALESCE(?, compte_id), espace_id=COALESCE(?, espace_id) WHERE id=?",
		b.now, boolToInt(ev.Cancelled), canalAgID,
		int64PtrOrNil(accountID), int64PtrOrNil(spaceID), eid); err != nil {
		return fmt.Errorf("refresh unchanged event #%d: %w", eid, err)
	}
	if rowString(row, "signature_agenda") != ev.CalendarSignature {
		return b.writeAgendaFieldsOnConn(ctx, c, eid, ev, canalAgID)
	}
	return nil
}

func eventBeforeAndChange(row map[string]any, ev core.SourceEvent) (*core.EventSnapshot, string) {
	var before *core.EventSnapshot
	if row != nil {
		before = &core.EventSnapshot{
			Start:       rowString(row, "debut"),
			End:         rowString(row, "fin"),
			Cancelled:   rowBool(row, "annule"),
			OwnerAnswer: rowString(row, "reponse_titulaire"),
		}
	} else if ev.Previous != nil {
		cp := *ev.Previous
		before = &cp
	}
	if before != nil {
		return before, core.EventModified
	}
	if ev.Change == core.EventUnchanged {
		return nil, core.EventUnchanged
	}
	return nil, core.EventNew
}

func (b *ingestBatch) resolveEventOrganizer(ctx context.Context, c *sql.Conn, ev core.SourceEvent,
	row map[string]any, canalAgID int64) (*int64, error) {
	pid, _, _, err := b.attachAuthor(ctx, c, authorInput{
		Name: ev.OrganizerName, Mail: ev.OrganizerMail, ChannelID: &canalAgID, Create: false,
	})
	if err != nil {
		return nil, err
	}
	if pid == nil && row != nil && ev.Reread {
		pid = intPtr(row, "organisateur_id")
	}
	return pid, nil
}

func (b *ingestBatch) upsertEventRow(ctx context.Context, c *sql.Conn, row map[string]any,
	ev core.SourceEvent, pid *int64, canalAgID int64, accountID, spaceID *int64) error {
	fields := []Field{
		{Name: "ical_uid", Value: nullString(ev.ICalUID)},
		{Name: "sujet", Value: nullString(ev.Subject)},
		{Name: "debut", Value: nullString(ev.Start)},
		{Name: "fin", Value: nullString(ev.End)},
		{Name: "organisateur_id", Value: int64PtrOrNil(pid)},
		{Name: "organisateur_nom", Value: nullString(ev.OrganizerName)},
		{Name: "en_ligne", Value: boolToInt(ev.Online)},
		{Name: "annule", Value: boolToInt(ev.Cancelled)},
		{Name: "modifie_source_le", Value: nullString(ev.ModifiedAt)},
		{Name: "signature", Value: ev.Signature},
		{Name: "canal_id", Value: canalAgID},
		{Name: "compte_id", Value: int64PtrOrNil(accountID)},
		{Name: "espace_id", Value: int64PtrOrNil(spaceID)},
	}
	var eid int64
	if row != nil {
		eid = mustInt(row, "id")
		if _, err := b.db.updateOnConn(ctx, c, "evenement", eid, "code", 0, fields...); err != nil {
			return err
		}
	} else {
		fields = append(fields, Field{Name: "ref_evenement", Value: ev.Ref})
		var err error
		eid, err = b.db.insertOnConn(ctx, c, "evenement", "code", 0, false, fields...)
		if err != nil {
			return err
		}
		if _, err := linkOnConn(ctx, c, "evenement", eid, b.system, "event_id", ev.Ref, ""); err != nil {
			return err
		}
	}
	if err := b.writeAgendaFieldsOnConn(ctx, c, eid, ev, canalAgID); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, "UPDATE evenement SET vu_le=? WHERE id=?", b.now, eid)
	return err
}

// writeAgendaFieldsOnConn updates calendar-only fields and replaces attendees (`_ecrire_champs_agenda`).
func (b *ingestBatch) writeAgendaFieldsOnConn(ctx context.Context, c *sql.Conn, eid int64,
	ev core.SourceEvent, canalID int64) error {
	if _, err := c.ExecContext(ctx,
		"UPDATE evenement SET reponse_titulaire=?, est_organisateur=?, montre_comme=?, "+
			"toute_journee=?, type_evenement=?, signature_agenda=?, bloc=MAX(bloc, ?), "+
			"agenda_id=?, agenda_nom=? WHERE id=?",
		nullString(ev.OwnerAnswer), boolToInt(ev.OwnerOrganizes), nullString(ev.ShownAs),
		boolToInt(ev.AllDay), nullString(ev.Type), nullString(ev.CalendarSignature),
		boolToInt(core.IsBlockSubject(ev.Subject)), nullString(ev.AgendaID),
		nullString(ev.AgendaName), eid); err != nil {
		return fmt.Errorf("update agenda fields #%d: %w", eid, err)
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM evenement_participant WHERE evenement_id=?", eid); err != nil {
		return fmt.Errorf("clear event attendees #%d: %w", eid, err)
	}
	for _, p := range ev.Attendees {
		ppid, _, _, err := b.attachAuthor(ctx, c, authorInput{
			Name: p.Name, Mail: p.Mail, ChannelID: &canalID, Create: false,
		})
		if err != nil {
			return err
		}
		if _, err := b.db.insertOnConn(ctx, c, "evenement_participant", "code", 0, false,
			Field{Name: "evenement_id", Value: eid},
			Field{Name: "personne_id", Value: int64PtrOrNil(ppid)},
			Field{Name: "nom", Value: nullString(p.Name)},
			Field{Name: "mail", Value: nullString(p.Mail)},
			Field{Name: "reponse", Value: nullString(p.Answer)},
			Field{Name: "role", Value: nullString(p.Role)},
		); err != nil {
			return err
		}
	}
	return nil
}

func (b *ingestBatch) shouldStaySilentOnEvent(ctx context.Context, c *sql.Conn,
	ev core.SourceEvent, change string) (bool, error) {
	if b.initialSections["agenda"] || change == core.EventUnchanged {
		return true, nil
	}
	if ev.OwnerOrganizes || core.IsBlockSubject(ev.Subject) {
		return true, nil
	}
	if ev.End != "" && ev.End < b.now {
		return true, nil
	}
	return writtenByUsOnConn(ctx, c, ev.Ref, b.now)
}

func writtenByUsOnConn(ctx context.Context, c *sql.Conn, ref, nowISO string) (bool, error) {
	row, err := oneRow(ctx, c,
		"SELECT valeur FROM curseur WHERE systeme='agenda' AND compte_id=0 AND cle=?",
		"ecrit:"+ref)
	if err != nil {
		return false, fmt.Errorf("read self-write cursor for %s: %w", ref, err)
	}
	if row == nil {
		return false, nil
	}
	return core.WrittenRecentlyByUs(rowString(row, "valeur"), nowISO, core.EventWrittenByUsMinutes)
}

func (b *ingestBatch) maybeEmitEventMessage(ctx context.Context, c *sql.Conn, ev core.SourceEvent,
	before *core.EventSnapshot, change string, pid, accountID *int64,
	wakeups *[]core.WakeupMessage) error {
	typ := core.EventMessageType(ev.Cancelled, change)
	features, err := b.eventFollowFeatures(ctx, c, core.FollowMessageFeatures{
		AuthorPersonID: pid,
		AuthorMail:     ev.OrganizerMail,
		EventType:      typ,
		ChannelType:    core.ChannelAgenda,
		AccountID:      accountID,
	})
	if err != nil {
		return err
	}
	followRes := core.ResolveFollowRule(b.followRules, features, "")
	movement := core.MeetingChange(before, ev)
	soon := movement != "" && core.MeetingChangeSoon(before, ev, b.now, b.meetingChangeDays)
	outcome := core.MeetingChangeOutcome(movement, soon, followRes.Level, followRes.Rule != nil)
	keyRows, keyCalls, err := b.eventKeyFollows(ctx, c, features, movement, soon)
	if err != nil {
		return err
	}
	// A change the common rules mute is still stored for a key whose rules follow it; the others do not read it.
	if outcome == "" && (!keyCalls || followRes.Level != "mute") {
		return nil
	}
	seriesKey := firstNonEmpty(ev.SeriesRef, ev.ICalUID)
	if seriesKey != "" {
		if b.agendaSeries[seriesKey] {
			return nil
		}
		b.agendaSeries[seriesKey] = true
	}
	idsAgenda := core.EventIdentifiers(ev.ICalUID, ev.Ref)
	eventAt := firstNonEmpty(ev.ModifiedAt, b.now)
	if change != core.EventNew {
		matched, err := b.dedupEventAgainstMails(ctx, c, ev, idsAgenda, eventAt)
		if err != nil || matched {
			return err
		}
	}
	body := b.formatEventBody(ev, before, typ, movement)
	urgency := "aucune"
	var followRuleID *int64
	if outcome == core.EventOutcomeRule || outcome == "" {
		urgency = core.FollowResolutionUrgency(followRes)
		followRuleID = core.FollowRuleIDOfResolution(followRes)
	}
	return b.insertEventMessage(ctx, c, ev, pid, body, urgency, followRuleID, idsAgenda, eventAt, outcome,
		keyRows, wakeups)
}

// eventKeyFollows is what the rules of each key decide for a change of an event, and whether one of them calls for it.
func (b *ingestBatch) eventKeyFollows(ctx context.Context, c *sql.Conn, features core.FollowMessageFeatures,
	movement string, soon bool) ([]keyFollowRow, bool, error) {
	applying := map[int64]core.FollowResolution{}
	for _, set := range b.keyFollows {
		if res := core.ResolveFollowRule(set.rules, features, ""); res.Rule != nil && res.Rule.ID != nil {
			applying[set.keyID] = res
		}
	}
	if len(applying) == 0 { // the calendar conversation is not created for nothing
		return nil, false, nil
	}
	agSrc := &core.SourceChannel{Ref: "agenda", Type: core.ChannelAgenda, Title: "Agenda"}
	channelID, _, err := b.ensureChannel(ctx, c, "agenda", agSrc)
	if err != nil {
		return nil, false, err
	}
	sets, err := b.keysReaching(ctx, c, channelID)
	if err != nil {
		return nil, false, err
	}
	rows, calls := []keyFollowRow{}, false
	for _, set := range sets {
		res, applies := applying[set.keyID]
		if !applies {
			continue
		}
		outcome := core.MeetingChangeOutcome(movement, soon, res.Level, true)
		follows := core.KeyFollow{Urgency: "aucune", Silent: slices.Contains(core.SilentFollowLevels, res.Level),
			Incoming: outcome == core.EventOutcomeWake && b.incomingActive}
		if outcome == core.EventOutcomeRule {
			follows.Urgency = core.FollowResolutionUrgency(res)
		}
		calls = calls || outcome != ""
		rows = append(rows, keyFollowRow{keyID: set.keyID, ruleID: *res.Rule.ID, follows: follows})
	}
	return rows, calls, nil
}

// eventFollowFeatures adds to an event the facts of the calendar conversation its message goes to, when
// it exists already, and of its organizer.
func (b *ingestBatch) eventFollowFeatures(ctx context.Context, c *sql.Conn,
	f core.FollowMessageFeatures) (core.FollowMessageFeatures, error) {
	cid, found, err := b.findChannelIDOnConn(ctx, c, "agenda")
	if err != nil {
		return f, err
	}
	if found {
		f.ChannelID = &cid
	}
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return f, err
	}
	noAttachment := false
	facts, err := reader.message(ctx, c, f, followMessage{ReceivedAt: b.now, HasAttachments: &noAttachment})
	if err != nil {
		return f, err
	}
	return f.WithStoredFacts(facts), nil
}

func (b *ingestBatch) dedupEventAgainstMails(ctx context.Context, c *sql.Conn, ev core.SourceEvent,
	idsAgenda []core.EventIdentifier, eventAt string) (bool, error) {
	extIDs, err := b.extendEventIdentifiers(ctx, c, idsAgenda)
	if err != nil {
		return false, err
	}
	mailCands, err := b.dedupCandidates(ctx, c, "mails")
	if err != nil {
		return false, err
	}
	mailMID, ok := core.MatchEventDedup(extIDs, eventAt, mailCands, core.DefaultEventDedupWindowMinutes)
	if !ok {
		return false, nil
	}
	markBatchPaired(b.meetingMails, mailMID)
	_, err = linkOnConn(ctx, c, "message", mailMID, b.system, "agenda_dedup", ev.Signature, "")
	return true, err
}

func (b *ingestBatch) formatEventBody(ev core.SourceEvent, before *core.EventSnapshot,
	typ, movement string) string {
	subject := ev.Subject
	if subject == "" {
		subject = b.tr.T("msg.collecte.untitled")
	}
	if movement != "" && before != nil {
		oldSpan := core.FormatClearSpan(before.Start, before.End, b.loc)
		newSpan := core.FormatClearSpan(ev.Start, ev.End, b.loc)
		key := "msg.collecte.meeting_cancelled"
		switch {
		case movement == core.EventChangeMoved:
			key = "msg.collecte.meeting_moved"
		case ev.Reread:
			key = "msg.collecte.meeting_gone"
		}
		body := b.tr.T(key,
			core.StringParam("objet", subject),
			core.StringParam("ancienne", oldSpan),
			core.StringParam("nouvelle", newSpan))
		if ev.SeriesRef != "" {
			body += b.tr.T("msg.collecte.meeting_series")
		}
		return body
	}
	verbKey := "msg.collecte.event_new"
	switch typ {
	case core.EventMessageCancelled:
		verbKey = "msg.collecte.event_cancelled"
	case core.EventMessageModified:
		verbKey = "msg.collecte.event_modified"
	}
	return b.tr.T("msg.collecte.event_body",
		core.StringParam("verbe", b.tr.T(verbKey)),
		core.StringParam("objet", subject),
		core.StringParam("debut", formatLocalISOOrRaw(ev.Start, b.loc)),
		core.StringParam("fin", formatLocalISOOrRaw(ev.End, b.loc)))
}

func (b *ingestBatch) insertEventMessage(ctx context.Context, c *sql.Conn, ev core.SourceEvent,
	pid *int64, body, urgency string, followRuleID *int64, idsAgenda []core.EventIdentifier,
	eventAt, outcome string, keyRows []keyFollowRow, wakeups *[]core.WakeupMessage) error {
	if pid != nil && b.sealed[*pid] {
		return nil
	}
	ref := fmt.Sprintf("evt:%s:%s", ev.Ref, ev.Signature)
	existing, err := oneRow(ctx, c, "SELECT id FROM message WHERE ref_message=?", ref)
	if err != nil {
		return err
	}
	if existing != nil {
		ref += ":" + b.now
	}
	agSrc := &core.SourceChannel{Ref: "agenda", Type: core.ChannelAgenda, Title: "Agenda"}
	canalID, canalType, err := b.ensureChannel(ctx, c, "agenda", agSrc)
	if err != nil {
		return err
	}
	mid, err := b.db.insertOnConn(ctx, c, "message", "code", 0, false,
		Field{Name: "canal_id", Value: canalID},
		Field{Name: "ref_message", Value: ref},
		Field{Name: "auteur_personne_id", Value: int64PtrOrNil(pid)},
		Field{Name: "auteur_nom", Value: nullString(ev.OrganizerName)},
		Field{Name: "auteur_mail", Value: nullString(ev.OrganizerMail)},
		Field{Name: "de_titulaire", Value: int64(0)},
		Field{Name: "recu_le", Value: eventAt},
		Field{Name: "objet", Value: nullString(ev.Subject)},
		Field{Name: "corps_texte", Value: body},
		Field{Name: "a_pieces", Value: int64(0)},
		Field{Name: "urgence", Value: urgency},
		Field{Name: "regle_suivi_id", Value: int64PtrOrNil(followRuleID)},
		Field{Name: "statut", Value: "nouveau"},
		Field{Name: "passe_id", Value: int64PtrOrNil(b.passID)},
	)
	if err != nil {
		return err
	}
	if err := b.db.AddStateOnConn(ctx, c, "message_statut", mid, "nouveau", "code",
		"collecte (agenda)", 0, b.now); err != nil {
		return err
	}
	for _, ident := range idsAgenda {
		if _, err := linkOnConn(ctx, c, "message", mid, b.system, ident.Type, ident.Value, ""); err != nil {
			return err
		}
	}
	if err := saveKeyFollows(ctx, c, mid, keyRows); err != nil {
		return err
	}
	b.meetingAgenda = append(b.meetingAgenda, core.EventDedupCandidate{
		MessageID: mid, Identifiers: idsAgenda, ReceivedAt: eventAt,
	})
	*wakeups = append(*wakeups, core.WakeupMessage{
		ID: mid, ChannelID: canalID, ChannelType: canalType, Urgency: urgency,
		ReceivedAt: b.now, Incoming: outcome == core.EventOutcomeWake && b.incomingActive,
	})
	return nil
}

func formatLocalISOOrRaw(iso string, loc *time.Location) string {
	t, err := core.ParseUTC(iso)
	if err != nil {
		return iso
	}
	return core.LocalISO(t, loc)
}

func rowBool(row map[string]any, column string) bool {
	return rowIntValue(row, column) != 0
}
