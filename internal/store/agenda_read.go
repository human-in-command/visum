// Local read-only agenda queries (ported from the reading half of `assistant/services_agenda.py`):
// `agenda list` and `agenda conflicts` over the local store alone — no connector refresh, no write.
// An event is found by database id, remote reference or ical_uid; a series with several occurrences
// refuses rather than guesses. Every read checks that `historique` did not move.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrEventNotFound refuses an event reference that matches nothing (`evenement_introuvable`).
	ErrEventNotFound = errors.New("event not found")
	// ErrAmbiguousEvent refuses an ical_uid carried by several occurrences (`reference_ambigue`).
	ErrAmbiguousEvent = errors.New("ambiguous event reference")
)

// AgendaDecisionLine is one standing decision on an event, as the reads show it (`_resume_decision`).
type AgendaDecisionLine struct {
	ID         int64   `json:"id"`
	Decision   string  `json:"decision"`
	Label      string  `json:"label"`
	Source     string  `json:"source"`
	Reason     *string `json:"reason"`
	SinceLocal *string `json:"since_local"`
	Scope      string  `json:"scope"`
}

// AgendaEventLine is one event as the agenda reads show it (`resume_evenement`, enriched).
type AgendaEventLine struct {
	ID            int64               `json:"id"`
	Subject       *string             `json:"subject"`
	StartLocal    *string             `json:"start_local"`
	EndLocal      *string             `json:"end_local"`
	AllDay        bool                `json:"all_day"`
	Organizer     *string             `json:"organizer"`
	OwnerAnswer   *string             `json:"owner_answer"`
	ShownAs       *string             `json:"shown_as"`
	Block         bool                `json:"block"`
	Cancelled     bool                `json:"cancelled"`
	Decision      *AgendaDecisionLine `json:"decision"`
	AgendaName    *string             `json:"agenda_name,omitempty"`
	AgendaID      *string             `json:"agenda_id,omitempty"`
	Space         *string             `json:"space,omitempty"`
	Category      *string             `json:"category,omitempty"`
	Account       *string             `json:"account,omitempty"`
	Connector     *string             `json:"connector,omitempty"`
	Tool          *string             `json:"tool,omitempty"`
	ConflictsWith []int64             `json:"conflicts_with"`
}

// AgendaListOptions is the read of `agenda list`: a date range or a number of days, the no-reply and
// conflicts-only cuts, and the space/account/connector/tool filters.
type AgendaListOptions struct {
	NowISO         string
	Location       *time.Location
	FromDate       *string
	ToDate         *string
	Days           *int
	UnansweredOnly bool
	ConflictsOnly  bool
	Agenda         string
	Space          string
	Category       string
	Account        string
	Connector      string
	Tool           string
}

// AgendaListResult is the answer of `agenda list`.
type AgendaListResult struct {
	FromLocal string            `json:"from_local"`
	ToLocal   string            `json:"to_local"`
	Total     int               `json:"total"`
	Conflicts int               `json:"conflicts"`
	Events    []AgendaEventLine `json:"events"`
	ReadOnly  string            `json:"read_only"`
}

// AgendaEventAttendeesLine is one conflict event with its important attendees.
type AgendaEventAttendeesLine struct {
	AgendaEventLine
	ImportantAttendees []string `json:"important_attendees"`
}

// AgendaConflictLine is one conflict as `agenda conflicts` renders it (`_conflit_rendu`).
type AgendaConflictLine struct {
	StartLocal     *string                     `json:"start_local"`
	EndLocal       *string                     `json:"end_local"`
	Minutes        int                         `json:"minutes"`
	Events         [2]AgendaEventAttendeesLine `json:"events"`
	DecidedByOwner bool                        `json:"decided_by_owner"`
}

// AgendaConflictsResult is the answer of `agenda conflicts`.
type AgendaConflictsResult struct {
	FromLocal            string               `json:"from_local"`
	ToLocal              string               `json:"to_local"`
	Total                int                  `json:"total"`
	WithoutOwnerDecision int                  `json:"without_owner_decision"`
	Conflicts            []AgendaConflictLine `json:"conflicts"`
	Rule                 string               `json:"rule"`
}

const agendaConflictsRule = "overlap between non-cancelled events the owner has not declined, excluding showAs free; an all-day event only counts if it blocks (busy/away); a block linked to its invitation is not a conflict"
const agendaListNote = "local times; `owner_answer` = what the owner replied (notResponded = no reply)"

// eventOfRow maps one `evenement` row to the pure event.
func eventOfRow(row map[string]any) core.AgendaEvent {
	return core.AgendaEvent{
		ID: mustInt(row, "id"), Ref: rowString(row, "ref_evenement"), ICalUID: textPtr(row, "ical_uid"),
		Subject: textPtr(row, "sujet"), StartISO: rowString(row, "debut"), EndISO: rowString(row, "fin"),
		OrganizerID: intPtr(row, "organisateur_id"), OrganizerName: textPtr(row, "organisateur_nom"),
		Cancelled: mustInt(row, "annule") != 0, OwnerAnswer: textPtr(row, "reponse_titulaire"),
		IsOrganizer: mustInt(row, "est_organisateur") != 0, ShownAs: textPtr(row, "montre_comme"),
		AllDay: mustInt(row, "toute_journee") != 0, EventType: textPtr(row, "type_evenement"),
		SeenAt: textPtr(row, "vu_le"), Block: mustInt(row, "bloc") != 0,
		AgendaID: textPtr(row, "agenda_id"), AgendaName: textPtr(row, "agenda_nom"),
		ChannelID: intPtr(row, "canal_id"), AccountID: intPtr(row, "compte_id"), SpaceID: intPtr(row, "espace_id"),
	}
}

func agendaDecisionOfRow(row map[string]any) core.AgendaDecision {
	return core.AgendaDecision{
		ID: mustInt(row, "id"), Key: rowString(row, "cle"), EventID: intPtr(row, "evenement_id"),
		ICalUID: textPtr(row, "ical_uid"), Decision: rowString(row, "decision"), Reason: textPtr(row, "raison"),
		Source: rowString(row, "source"), ValidFrom: rowString(row, "valide_du"),
		ValidTo: textPtr(row, "valide_au"), ApprovalID: intPtr(row, "parole_id"),
	}
}

// agendaEventsQuery is the living events touching [start, end[ (`evenements_fenetre`), anchor-filtered.
func agendaEventsQuery(ctx context.Context, c *sql.Conn, startISO, endISO, nowISO string, includeCancelled bool, loc *time.Location) ([]core.AgendaEvent, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM evenement WHERE debut<? AND fin>? ORDER BY debut, id", endISO, startISO)
	if err != nil {
		return nil, err
	}
	events := make([]core.AgendaEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, eventOfRow(row))
	}
	anchorRow, err := oneRow(ctx, c, "SELECT MAX(vu_le) AS m FROM evenement WHERE debut<?", agendaCollectionEnd(nowISO, loc))
	if err != nil {
		return nil, err
	}
	anchor := ""
	if anchorRow != nil {
		anchor = rowString(anchorRow, "m")
	}
	living, err := core.LivingEvents(events, anchor, agendaCollectionEnd(nowISO, loc), loc)
	if err != nil {
		return nil, err
	}
	out := []core.AgendaEvent{}
	for _, ev := range living {
		if includeCancelled || !ev.Cancelled {
			out = append(out, ev)
		}
	}
	return out, nil
}

func agendaCollectionEnd(nowISO string, loc *time.Location) string {
	_, end, err := core.DaysWindow(nowISO, core.AgendaCollectionDays, 0, loc)
	if err != nil {
		return ""
	}
	return end
}

// agendaDecisionsOnConn is every standing meeting decision (`decisions_en_cours`).
func agendaDecisionsOnConn(ctx context.Context, c *sql.Conn) ([]core.AgendaDecision, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM reunion_decision WHERE valide_au IS NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	out := make([]core.AgendaDecision, 0, len(rows))
	for _, row := range rows {
		out = append(out, agendaDecisionOfRow(row))
	}
	return out, nil
}

// agendaLinkedPairsOnConn is the standing (block, invitation) pairs (`paires_liees`).
func agendaLinkedPairsOnConn(ctx context.Context, c *sql.Conn) ([][2]int64, error) {
	rows, err := rowMap(ctx, c, "SELECT bloc_evenement_id, invitation_evenement_id FROM agenda_lien WHERE retire_le IS NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	out := make([][2]int64, 0, len(rows))
	for _, row := range rows {
		block, _ := mapInt(row, "bloc_evenement_id")
		invitation, _ := mapInt(row, "invitation_evenement_id")
		out = append(out, [2]int64{block, invitation})
	}
	return out, nil
}

func decisionScopeOf(decision core.AgendaDecision) string {
	if strings.HasPrefix(decision.Key, "serie:") {
		return "series"
	}
	return "this occurrence"
}

// decisionLineOf renders one decision (`_resume_decision`).
func decisionLineOf(decision *core.AgendaDecision, loc *time.Location) *AgendaDecisionLine {
	if decision == nil {
		return nil
	}
	return &AgendaDecisionLine{
		ID: decision.ID, Decision: decision.Decision, Label: core.AgendaDecisionLabel(decision.Decision),
		Source: decision.Source, Reason: decision.Reason, SinceLocal: localPtr(decision.ValidFrom, loc),
		Scope: decisionScopeOf(*decision),
	}
}

// eventLineOf renders one event with its standing decision (`resume_evenement`).
func eventLineOf(ev core.AgendaEvent, decisions []core.AgendaDecision, loc *time.Location) AgendaEventLine {
	return AgendaEventLine{
		ID: ev.ID, Subject: ev.Subject, StartLocal: localPtr(ev.StartISO, loc), EndLocal: localPtr(ev.EndISO, loc),
		AllDay: ev.AllDay, Organizer: ev.OrganizerName, OwnerAnswer: ev.OwnerAnswer, ShownAs: ev.ShownAs,
		Block: ev.Block, Cancelled: ev.Cancelled,
		Decision:   decisionLineOf(core.CurrentAgendaDecision(ev, decisions), loc),
		AgendaName: ev.AgendaName, AgendaID: ev.AgendaID,
		ConflictsWith: []int64{},
	}
}

// agendaEventByRefOnConn finds an event by database id, remote ref or sole ical_uid
// (`_chercher_en_base`), a series with several occurrences refused by name.
func agendaEventByRefOnConn(ctx context.Context, c *sql.Conn, ref string) (*core.AgendaEvent, error) {
	ref = strings.TrimSpace(ref)
	if isDigits(ref) {
		id, _ := strconv.ParseInt(ref, 10, 64)
		row, err := oneRow(ctx, c, "SELECT * FROM evenement WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			ev := eventOfRow(row)
			return &ev, nil
		}
	}
	row, err := oneRow(ctx, c, "SELECT * FROM evenement WHERE ref_evenement=?", ref)
	if err != nil {
		return nil, err
	}
	if row != nil {
		ev := eventOfRow(row)
		return &ev, nil
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM evenement WHERE ical_uid=? ORDER BY debut", ref)
	if err != nil {
		return nil, err
	}
	if len(rows) == 1 {
		ev := eventOfRow(rows[0])
		return &ev, nil
	}
	if len(rows) > 1 {
		ids := make([]string, 0, len(rows))
		for _, candidate := range rows {
			ids = append(ids, strconv.FormatInt(mustInt(candidate, "id"), 10))
		}
		uid := ref
		if len([]rune(uid)) > 20 {
			uid = string([]rune(uid)[:20])
		}
		return nil, fmt.Errorf("%w: ical_uid %q: %d occurrences (ids %s); give the occurrence id",
			ErrAmbiguousEvent, uid, len(rows), strings.Join(ids, ", "))
	}
	return nil, nil
}

// AgendaEventByRef is the local lookup of one event (`trouver_evenement` without the on-demand
// connector re-read, which belongs to the wiring layer).
func (d *DB) AgendaEventByRef(ctx context.Context, ref string) (core.AgendaEvent, error) {
	var found *core.AgendaEvent
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		found, err = agendaEventByRefOnConn(ctx, c, ref)
		return err
	})
	if err != nil {
		return core.AgendaEvent{}, err
	}
	if found == nil {
		short := strings.TrimSpace(ref)
		if len([]rune(short)) > 30 {
			short = string([]rune(short)[:30])
		}
		return core.AgendaEvent{}, fmt.Errorf("%w: %q", ErrEventNotFound, short)
	}
	return *found, nil
}

// AgendaWindowOf is the window `agenda list` reads, from its options, exported for the
// on-demand source read that happens before the listing.
func AgendaWindowOf(opts AgendaListOptions) (string, string, error) { return agendaWindowOf(opts) }

func agendaWindowOf(opts AgendaListOptions) (string, string, error) {
	loc := opts.Location
	if opts.FromDate != nil || opts.ToDate != nil {
		from := ""
		if opts.FromDate != nil {
			from = *opts.FromDate
		} else {
			now, err := core.ParseUTC(opts.NowISO)
			if err != nil {
				return "", "", err
			}
			from = core.LocalDay(now, loc)
		}
		to := from
		if opts.ToDate != nil {
			to = *opts.ToDate
		}
		return core.DatesWindow(from, to, loc)
	}
	days := 7
	if opts.Days != nil {
		days = *opts.Days
	}
	return core.DaysWindow(opts.NowISO, days, 0, loc)
}

// AgendaList is `agenda list` over the local store (`cmd_lister` without the on-demand source read).
func (d *DB) AgendaList(ctx context.Context, opts AgendaListOptions) (AgendaListResult, error) {
	startISO, endISO, err := agendaWindowOf(opts)
	if err != nil {
		return AgendaListResult{}, &core.AppError{Code: "usage", Reason: err.Error()}
	}
	loc := opts.Location
	result := AgendaListResult{
		FromLocal: *localPtr(startISO, loc), ToLocal: *localPtr(endISO, loc),
		Events: []AgendaEventLine{}, ReadOnly: agendaListNote,
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		events, err := agendaEventsQuery(ctx, c, startISO, endISO, opts.NowISO, false, loc)
		if err != nil {
			return err
		}
		decisions, err := agendaDecisionsOnConn(ctx, c)
		if err != nil {
			return err
		}
		linked, err := agendaLinkedPairsOnConn(ctx, c)
		if err != nil {
			return err
		}
		espaces, err := agendaIndexByID(ctx, c, "espace")
		if err != nil {
			return err
		}
		comptes, err := agendaIndexByID(ctx, c, "compte")
		if err != nil {
			return err
		}
		canaux, err := rowMap(ctx, c, "SELECT * FROM canal WHERE type='agenda'")
		if err != nil {
			return err
		}
		canalByID := map[int64]map[string]any{}
		for _, row := range canaux {
			canalByID[mustInt(row, "id")] = row
		}
		pairs, err := core.FindConflicts(events, linked, loc)
		if err != nil {
			return err
		}
		result.Conflicts = len(pairs)
		inConflict := map[int64][]int64{}
		for _, pair := range pairs {
			inConflict[pair.A.ID] = append(inConflict[pair.A.ID], pair.B.ID)
			inConflict[pair.B.ID] = append(inConflict[pair.B.ID], pair.A.ID)
		}
		filterAgenda := strings.ToLower(strings.TrimSpace(opts.Agenda))
		filterSpace := strings.ToLower(strings.TrimSpace(opts.Space))
		filterCategory := strings.ToLower(strings.TrimSpace(opts.Category))
		filterAccount := strings.ToLower(strings.TrimSpace(opts.Account))
		filterConnector := strings.ToLower(strings.TrimSpace(opts.Connector))
		filterTool := strings.ToLower(strings.TrimSpace(opts.Tool))
		for _, ev := range events {
			if opts.UnansweredOnly && (ev.OwnerAnswer == nil || *ev.OwnerAnswer != "notResponded") { //nolint:misspell // stored owner answer, shared with Python
				continue
			}
			if opts.ConflictsOnly {
				if _, ok := inConflict[ev.ID]; !ok {
					continue
				}
			}
			espRow := agendaRowOf(espaces, ev.SpaceID)
			cptRow := agendaRowOf(comptes, ev.AccountID)
			canRow := agendaRowOf(canalByID, ev.ChannelID)
			if filterAgenda != "" && !agendaNameMatches(ev, canRow, filterAgenda) {
				continue
			}
			if filterSpace != "" && (espRow == nil || !agendaMatchesAny(espRow, filterSpace, "slug", "nom")) {
				continue
			}
			if filterCategory != "" && (espRow == nil || !agendaFoldEquals(espRow, "categorie", filterCategory)) {
				continue
			}
			if filterAccount != "" && (cptRow == nil || !agendaMatchesAny(cptRow, filterAccount, "slug", "identifiant")) {
				continue
			}
			if filterConnector != "" && (cptRow == nil || !agendaMatchesAny(cptRow, filterConnector, "provider", "slug")) {
				continue
			}
			if filterTool != "" && !agendaFoldEquals(canRow, "outil", filterTool) {
				continue
			}
			line := eventLineOf(ev, decisions, loc)
			if espRow != nil {
				line.Space = textPtr(espRow, "slug")
				line.Category = textPtr(espRow, "categorie")
			}
			if cptRow != nil {
				line.Account = textPtr(cptRow, "slug")
				line.Connector = textPtr(cptRow, "provider")
			}
			if canRow != nil {
				line.Tool = textPtr(canRow, "outil")
			}
			if others, ok := inConflict[ev.ID]; ok {
				line.ConflictsWith = others
			}
			result.Events = append(result.Events, line)
		}
		result.Total = len(result.Events)
		return nil
	})
	if err != nil {
		return AgendaListResult{}, err
	}
	return result, nil
}

func agendaIndexByID(ctx context.Context, c *sql.Conn, table string) (map[int64]map[string]any, error) {
	// table is one of the two literals chosen by the caller above ("espace", "compte").
	rows, err := rowMap(ctx, c, "SELECT * FROM "+table)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]any{}
	for _, row := range rows {
		out[mustInt(row, "id")] = row
	}
	return out, nil
}

func agendaRowOf(index map[int64]map[string]any, id *int64) map[string]any {
	if id == nil {
		return nil
	}
	return index[*id]
}

func agendaFoldEquals(row map[string]any, key, folded string) bool {
	if row == nil {
		return false
	}
	return strings.ToLower(rowString(row, key)) == folded
}

func agendaMatchesAny(row map[string]any, folded string, keys ...string) bool {
	for _, key := range keys {
		if agendaFoldEquals(row, key, folded) {
			return true
		}
	}
	return false
}

func agendaNameMatches(ev core.AgendaEvent, canalRow map[string]any, folded string) bool {
	values := []string{}
	if ev.AgendaName != nil {
		values = append(values, strings.ToLower(*ev.AgendaName))
	}
	if ev.AgendaID != nil {
		values = append(values, strings.ToLower(*ev.AgendaID))
	}
	if canalRow != nil {
		values = append(values, strings.ToLower(rowString(canalRow, "titre")))
	}
	return containsString(values, folded)
}

// conflictLineOf renders one conflict with attendees (`_conflit_rendu`).
func conflictLineOf(ctx context.Context, c *sql.Conn, pair core.AgendaConflict, decisions []core.AgendaDecision, infos *agendaPeopleInfo, loc *time.Location) (AgendaConflictLine, error) {
	render := func(ev core.AgendaEvent) (AgendaEventAttendeesLine, error) {
		attendees, err := agendaAttendees(ctx, c, ev, infos)
		if err != nil {
			return AgendaEventAttendeesLine{}, err
		}
		return AgendaEventAttendeesLine{
			AgendaEventLine:    eventLineOf(ev, decisions, loc),
			ImportantAttendees: core.ImportantAttendeeLabels(attendees),
		}, nil
	}
	a, err := render(pair.A)
	if err != nil {
		return AgendaConflictLine{}, err
	}
	b, err := render(pair.B)
	if err != nil {
		return AgendaConflictLine{}, err
	}
	da := core.OwnerStatedDecision(core.CurrentAgendaDecision(pair.A, decisions))
	db := core.OwnerStatedDecision(core.CurrentAgendaDecision(pair.B, decisions))
	return AgendaConflictLine{
		StartLocal: localPtr(pair.StartISO, loc), EndLocal: localPtr(pair.EndISO, loc),
		Minutes: pair.Minutes, Events: [2]AgendaEventAttendeesLine{a, b},
		DecidedByOwner: da != nil || db != nil,
	}, nil
}

// AgendaConflicts is `agenda conflicts` over the local store (`cmd_conflits`).
func (d *DB) AgendaConflicts(ctx context.Context, nowISO string, days int, loc *time.Location) (AgendaConflictsResult, error) {
	if days <= 0 {
		days = 14
	}
	startISO, endISO, err := core.DaysWindow(nowISO, days, 0, loc)
	if err != nil {
		return AgendaConflictsResult{}, err
	}
	result := AgendaConflictsResult{
		FromLocal: *localPtr(startISO, loc), ToLocal: *localPtr(endISO, loc),
		Conflicts: []AgendaConflictLine{}, Rule: agendaConflictsRule,
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		events, err := agendaEventsQuery(ctx, c, startISO, endISO, nowISO, false, loc)
		if err != nil {
			return err
		}
		decisions, err := agendaDecisionsOnConn(ctx, c)
		if err != nil {
			return err
		}
		linked, err := agendaLinkedPairsOnConn(ctx, c)
		if err != nil {
			return err
		}
		pairs, err := core.FindConflicts(events, linked, loc)
		if err != nil {
			return err
		}
		infos, err := newAgendaPeopleInfo(ctx, c)
		if err != nil {
			return err
		}
		for _, pair := range pairs {
			if pair.EndISO <= nowISO {
				continue
			}
			line, err := conflictLineOf(ctx, c, pair, decisions, infos, loc)
			if err != nil {
				return err
			}
			if !line.DecidedByOwner {
				result.WithoutOwnerDecision++
			}
			result.Conflicts = append(result.Conflicts, line)
		}
		result.Total = len(result.Conflicts)
		return nil
	})
	if err != nil {
		return AgendaConflictsResult{}, err
	}
	return result, nil
}
