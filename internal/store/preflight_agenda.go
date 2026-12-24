// SQLite helpers for opening a calendar pre-flight (`preflight open --action agenda`, ported from
// `_chercher_en_base`, `adresses_titulaire`, `canal_agenda`, `presents`, `presents_reunion`, and
// `analyse_action` database reads of `assistant/services_agenda.py`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// AgendaAnalysisStoreData holds every local SQLite fact needed by `analyse_action` and `preparer_ouverture`.
type AgendaAnalysisStoreData struct {
	Decisions         []core.AgendaDecision
	Attendees         []core.AgendaAttendee
	Shown             []core.AgendaAttendee // the attendees an answer names
	AllEvents         []core.AgendaEvent
	LinkedPairs       [][2]int64
	LinkedBlock       *core.LinkedEvent
	LinkedInvitations []core.LinkedEvent
	OwnerPersonIDs    []int64
}

// FindAgendaEventByRef looks up an event by database ID, `ref_evenement`, or unique `ical_uid` (`_chercher_en_base`).
// Returns (nil, nil) when absent, or a translated AppError (`reference_ambigue`) when an `ical_uid` matches multiple
// occurrences.
func (d *DB) FindAgendaEventByRef(ctx context.Context, ref string, tr *core.Translator) (*core.AgendaEvent, error) {
	ref = strings.TrimSpace(ref)
	var out *core.AgendaEvent
	err := d.readConn(ctx, func(c *sql.Conn) error {
		if isDigits(ref) {
			id, _ := strconv.ParseInt(ref, 10, 64)
			row, err := oneRow(ctx, c, "SELECT * FROM evenement WHERE id=?", id)
			if err != nil {
				return err
			}
			if row != nil {
				ev := eventOfRow(row)
				out = &ev
				return nil
			}
		}
		row, err := oneRow(ctx, c, "SELECT * FROM evenement WHERE ref_evenement=?", ref)
		if err != nil {
			return err
		}
		if row != nil {
			ev := eventOfRow(row)
			out = &ev
			return nil
		}
		rows, err := rowMap(ctx, c, "SELECT * FROM evenement WHERE ical_uid=? ORDER BY debut", ref)
		if err != nil {
			return err
		}
		if len(rows) == 1 {
			ev := eventOfRow(rows[0])
			out = &ev
			return nil
		}
		if len(rows) > 1 {
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = strconv.FormatInt(mustInt(r, "id"), 10)
			}
			uid := ref
			if runes := []rune(uid); len(runes) > 20 {
				uid = string(runes[:20])
			}
			return &core.AppError{
				Code: "reference_ambigue",
				Reason: tr.T("msg.services_agenda.ical_uid_ambiguous",
					core.StringParam("uid", uid),
					core.IntParam("n", int64(len(rows))),
					core.StringParam("ids", strings.Join(ids, ", "))),
			}
		}
		return nil
	})
	return out, err
}

// AgendaOwnerAddresses returns the sorted union of the `adresses_titulaire` setting and active mail identities of
// owner persons (`services_agenda.adresses_titulaire`).
func (d *DB) AgendaOwnerAddresses(ctx context.Context) ([]string, error) {
	seen := map[string]bool{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		raw, ok, err := agendaSettingOnConn(ctx, c, "adresses_titulaire")
		if err != nil {
			return err
		}
		if ok {
			for _, part := range strings.Split(strings.ToLower(raw), ",") {
				if addr := strings.TrimSpace(part); addr != "" {
					seen[addr] = true
				}
			}
		}
		rows, err := rowMap(ctx, c,
			"SELECT i.valeur FROM identite i JOIN personne pe ON pe.id=i.personne_id "+
				"WHERE pe.est_titulaire=1 AND i.type='mail' AND i.valide_au IS NULL")
		if err != nil {
			return err
		}
		for _, r := range rows {
			if addr := strings.ToLower(strings.TrimSpace(rowString(r, "valeur"))); addr != "" {
				seen[addr] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(seen))
	for addr := range seen {
		out = append(out, addr)
	}
	slices.Sort(out)
	return out, nil
}

// FindAgendaChannel returns the first existing `agenda` channel for `(system, accountID)` without creating one
// (`canal_agenda(creer=False)`). Returns (nil, nil) when none exists.
func (d *DB) FindAgendaChannel(ctx context.Context, system string, accountID *int64) (*PreflightChannelFull, error) {
	var existing *PreflightChannelFull
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var row map[string]any
		var qerr error
		switch {
		case accountID != nil:
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE type='agenda' AND compte_id=? ORDER BY id LIMIT 1", *accountID)
		case system != "":
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE type='agenda' AND systeme=? ORDER BY id LIMIT 1", system)
		default:
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE type='agenda' ORDER BY id LIMIT 1")
		}
		if qerr != nil || row == nil {
			return qerr
		}
		existing = channelFullFromRow(row)
		return nil
	})
	return existing, err
}

// MandateEvidenceOf reads the mandate a resolved mode names, with the approval behind it (`_ecriture` mandate lookup):
// nil when the mode names none, or one that does not serve the caller.
func (d *DB) MandateEvidenceOf(ctx context.Context, mandateID *int64) (*core.MandateEvidence, error) {
	if mandateID == nil {
		return nil, nil
	}
	var out *core.MandateEvidence
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := d.mandateOnConn(ctx, c, *mandateID)
		out = mandateEvidenceFrom(row)
		return err
	})
	return out, err
}

// UncertainCalendarWrite returns the most recent unresolved calendar write targeting `key` or `eventID` (`_incertaine`).
func (d *DB) UncertainCalendarWrite(ctx context.Context, key string, eventID *int64) (*core.CalendarUncertainWrite, error) {
	targetID := int64(-1)
	if eventID != nil {
		targetID = *eventID
	}
	var out *core.CalendarUncertainWrite
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			guardUncertainCalendarSQL, key, targetID)
		if err != nil || row == nil {
			return err
		}
		out = &core.CalendarUncertainWrite{ID: mustInt(row, "id"), Operation: rowString(row, "operation")}
		shown, err := d.sendShownOnConn(ctx, c, out.ID)
		if !shown {
			out.ID = 0 // a write the reach does not show still blocks, unnamed
		}
		return err
	})
	return out, err
}

// EnsureAgendaChannel finds or creates the `agenda` channel for `(system, accountID, spaceID)` (`canal_agenda`).
func (d *DB) EnsureAgendaChannel(ctx context.Context, system string, accountID, spaceID *int64) (*PreflightChannelFull, error) {
	var existing *PreflightChannelFull
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var row map[string]any
		var qerr error
		switch {
		case accountID != nil:
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE type='agenda' AND compte_id=? ORDER BY id LIMIT 1", *accountID)
		case system != "":
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE type='agenda' AND systeme=? ORDER BY id LIMIT 1", system)
		default:
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE type='agenda' ORDER BY id LIMIT 1")
		}
		if qerr != nil || row == nil {
			return qerr
		}
		existing = channelFullFromRow(row)
		return nil
	})
	if err != nil || existing != nil {
		return existing, err
	}
	var cid int64
	err = d.tx(ctx, func(c *sql.Conn) error {
		var ierr error
		cid, ierr = d.insertOnConn(ctx, c, "canal", "code", 0, true,
			Field{Name: "systeme", Value: system},
			Field{Name: "type", Value: core.ChannelAgenda},
			Field{Name: "ref_externe", Value: core.AgendaChannelRef},
			Field{Name: "titre", Value: core.AgendaChannelTitle},
			Field{Name: "compte_id", Value: nullInt64Ptr(accountID)},
			Field{Name: "espace_id", Value: nullInt64Ptr(spaceID)},
			Field{Name: "outil", Value: core.ToolFor(system, core.ChannelAgenda)},
		)
		return ierr
	})
	if err != nil {
		return nil, err
	}
	return d.PreflightChannelFullOf(ctx, cid)
}

// AgendaAnalysisData reads all local SQLite data needed by `services_agenda.analyse_action` and `preparer_ouverture`
// in one strictly read-only connection.
func (d *DB) AgendaAnalysisData(ctx context.Context, ev *core.AgendaEvent, invites []core.CalendarInvitee,
	details map[string]core.MailRecipientDetail, now string, loc *time.Location, tr *core.Translator) (AgendaAnalysisStoreData, error) {
	var out AgendaAnalysisStoreData
	err := d.readConn(ctx, func(c *sql.Conn) error {
		decisions, err := agendaDecisionsOnConn(ctx, c)
		if err != nil {
			return err
		}
		out.Decisions = decisions
		infos, err := newAgendaPeopleInfo(ctx, c)
		if err != nil {
			return err
		}
		if ev != nil {
			if out.Attendees, err = preflightAgendaAttendees(ctx, c, *ev, infos, tr); err != nil {
				return err
			}
			// what decides reads Attendees whole; what the answer says reads Shown, which names no sealed person
			var seal *agendaSeal
			if seal, err = agendaSealOnConn(ctx, c); err == nil {
				out.Shown = seal.shownAttendees(*ev, slices.Clone(out.Attendees))
			}
		} else if len(invites) > 0 {
			out.Attendees, err = preflightMeetingAttendees(ctx, c, invites, details, infos, tr)
			out.Shown = out.Attendees // a sealed invitee is refused before
		}
		if err != nil {
			return err
		}
		startISO, endISO, err := core.DaysWindow(now, 3650, 0, loc)
		if err != nil {
			return err
		}
		if out.AllEvents, err = agendaEventsQuery(ctx, c, startISO, endISO, now, false, loc); err != nil {
			return err
		}
		if out.LinkedPairs, err = agendaLinkedPairsOnConn(ctx, c); err != nil {
			return err
		}
		if ev != nil {
			if err := readAgendaEventLinks(ctx, c, ev.ID, &out); err != nil {
				return err
			}
		}
		ownerRows, err := rowMap(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id")
		if err != nil {
			return err
		}
		out.OwnerPersonIDs = make([]int64, len(ownerRows))
		for i, r := range ownerRows {
			out.OwnerPersonIDs[i] = mustInt(r, "id")
		}
		return nil
	})
	return out, err
}

func readAgendaEventLinks(ctx context.Context, c *sql.Conn, eventID int64, out *AgendaAnalysisStoreData) error {
	blockRow, err := oneRow(ctx, c,
		"SELECT b.id, b.sujet FROM agenda_lien l JOIN evenement b ON b.id=l.bloc_evenement_id "+
			"WHERE l.invitation_evenement_id=? AND l.retire_le IS NULL ORDER BY l.id LIMIT 1", eventID)
	if err != nil {
		return err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return err
	}
	shown := func(row map[string]any) (string, error) {
		subject, err := seal.shownSubject(ctx, c, mustInt(row, "id"), textPtr(row, "sujet"))
		if err != nil || subject == nil {
			return "", err
		}
		return *subject, nil
	}
	if blockRow != nil {
		subject, err := shown(blockRow)
		if err != nil {
			return err
		}
		out.LinkedBlock = &core.LinkedEvent{ID: mustInt(blockRow, "id"), Subject: subject}
	}
	invRows, err := rowMap(ctx, c,
		"SELECT i.id, i.sujet, i.reponse_titulaire FROM agenda_lien l "+
			"JOIN evenement i ON i.id=l.invitation_evenement_id WHERE l.bloc_evenement_id=? AND l.retire_le IS NULL",
		eventID)
	if err != nil {
		return err
	}
	out.LinkedInvitations = make([]core.LinkedEvent, len(invRows))
	for i, r := range invRows {
		subject, err := shown(r)
		if err != nil {
			return err
		}
		out.LinkedInvitations[i] = core.LinkedEvent{
			ID: mustInt(r, "id"), Subject: subject, Answer: rowString(r, "reponse_titulaire"),
		}
	}
	return nil
}

func preflightLabelsOf(ctx context.Context, c *sql.Conn, infos *agendaPeopleInfo, name string,
	personID *int64, tr *core.Translator) ([]string, error) {
	if personID == nil && strings.TrimSpace(name) != "" {
		if err := infos.indexNames(ctx, c); err != nil {
			return nil, err
		}
		candidates := infos.nameIndex[core.NormalizeName(name)]
		if len(candidates) == 1 {
			info, err := infos.person(ctx, c, candidates[0])
			if err != nil {
				return nil, err
			}
			suffix := tr.T("msg.services_agenda.by_name_suffix")
			labels := core.AttendeeLabels(info.category, info.facts)
			out := make([]string, len(labels))
			for i, l := range labels {
				out[i] = l + suffix
			}
			return out, nil
		}
	}
	if personID == nil {
		return []string{}, nil
	}
	info, err := infos.person(ctx, c, *personID)
	if err != nil {
		return nil, err
	}
	return core.AttendeeLabels(info.category, info.facts), nil
}

type agendaAttendeeCollector struct {
	infos *agendaPeopleInfo
	tr    *core.Translator
	seen  map[string]bool
	out   []core.AgendaAttendee
}

func (a *agendaAttendeeCollector) add(ctx context.Context, c *sql.Conn, name, mail string,
	personID *int64, role string, answer *string, ownerFlag bool) error {
	pid, isOwner, way, err := a.infos.resolve(ctx, c, name, mail, personID)
	if err != nil {
		return err
	}
	isOwner = isOwner || ownerFlag
	key := attendeeDedupKey(pid, isOwner, name, mail)
	if a.seen[key] {
		return nil
	}
	a.seen[key] = true
	labels := []string{}
	if !isOwner || pid != nil {
		if labels, err = preflightLabelsOf(ctx, c, a.infos, name, pid, a.tr); err != nil {
			return err
		}
	}
	a.out = append(a.out, core.AgendaAttendee{
		Name: attendeeDisplayName(name, mail), PersonID: pid, Role: role, Answer: answer,
		IsOwner: isOwner, Labels: labels, AttachedBy: way,
	})
	return nil
}

func agendaOrganizerName(ctx context.Context, c *sql.Conn, ev core.AgendaEvent) (string, error) {
	if ev.OrganizerName != nil && *ev.OrganizerName != "" {
		return *ev.OrganizerName, nil
	}
	if ev.OrganizerID == nil {
		return "", nil
	}
	row, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", *ev.OrganizerID)
	if err != nil || row == nil {
		return "", err
	}
	return rowString(row, "nom"), nil
}

func preflightAgendaAttendees(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, infos *agendaPeopleInfo,
	tr *core.Translator) ([]core.AgendaAttendee, error) {
	col := &agendaAttendeeCollector{infos: infos, tr: tr, seen: map[string]bool{}, out: []core.AgendaAttendee{}}
	if ev.OrganizerName != nil || ev.OrganizerID != nil {
		name, err := agendaOrganizerName(ctx, c, ev)
		if err != nil {
			return nil, err
		}
		if err := col.add(ctx, c, name, "", ev.OrganizerID, "organisateur", nil, ev.IsOrganizer); err != nil {
			return nil, err
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM evenement_participant WHERE evenement_id=? ORDER BY id", ev.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		role := rowString(r, "role")
		if role == "" {
			role = core.InviteeRequired
		}
		if err := col.add(ctx, c, rowString(r, "nom"), rowString(r, "mail"), intPtr(r, "personne_id"),
			role, textPtr(r, "reponse"), false); err != nil {
			return nil, err
		}
	}
	return col.out, nil
}

func preflightMeetingAttendees(ctx context.Context, c *sql.Conn, invites []core.CalendarInvitee,
	details map[string]core.MailRecipientDetail, infos *agendaPeopleInfo, tr *core.Translator) ([]core.AgendaAttendee, error) {
	out := make([]core.AgendaAttendee, 0, len(invites))
	for _, inv := range invites {
		det := details[inv.Address]
		pid, isOwner, way, err := infos.resolve(ctx, c, det.Name, inv.Address, det.PersonID)
		if err != nil {
			return nil, err
		}
		labels := []string{}
		if !isOwner || pid != nil {
			if labels, err = preflightLabelsOf(ctx, c, infos, det.Name, pid, tr); err != nil {
				return nil, err
			}
		}
		name := det.Name
		if name == "" {
			name = inv.Address
		}
		out = append(out, core.AgendaAttendee{
			Name: name, PersonID: pid, Role: inv.Role, Answer: nil,
			IsOwner: isOwner, Labels: labels, AttachedBy: way,
		})
	}
	return out, nil
}

func attendeeDedupKey(pid *int64, isOwner bool, name, mail string) string {
	switch {
	case pid != nil:
		return "p:" + strconv.FormatInt(*pid, 10)
	case isOwner:
		return "l"
	default:
		if norm := core.NormalizeName(name); norm != "" {
			return "m:" + norm
		}
		return "m:" + strings.ToLower(strings.TrimSpace(mail))
	}
}

func attendeeDisplayName(name, mail string) string {
	if s := strings.TrimSpace(name); s != "" {
		return s
	}
	if s := strings.TrimSpace(mail); s != "" {
		return s
	}
	return "?"
}
