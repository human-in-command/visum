//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type agendaListContext struct {
	espaces   map[int64]map[string]any
	comptes   map[int64]map[string]any
	canalByID map[int64]map[string]any
}

type agendaListRows struct {
	espace map[string]any
	compte map[string]any
	canal  map[string]any
}

type agendaListFilter struct {
	unansweredOnly bool
	conflictsOnly  bool
	agenda         string
	space          string
	category       string
	account        string
	connector      string
	tool           string
}

func agendaListOnConn(ctx context.Context, c *sql.Conn, startISO, endISO string, opts AgendaListOptions, result *AgendaListResult) error {
	loc := opts.Location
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
	lookup, err := agendaListContextOnConn(ctx, c)
	if err != nil {
		return err
	}
	pairs, err := core.FindConflicts(events, linked, loc)
	if err != nil {
		return err
	}
	result.Conflicts = len(pairs)
	inConflict := agendaConflictIndex(pairs)
	filter := newAgendaListFilter(opts)
	for _, ev := range events {
		others, conflicting := inConflict[ev.ID]
		if !filter.keepsState(ev, conflicting) {
			continue
		}
		rows := lookup.rowsOf(ev)
		if !filter.keepsSource(ev, rows) {
			continue
		}
		line := agendaListLine(ev, decisions, rows, loc)
		if conflicting {
			line.ConflictsWith = others
		}
		result.Events = append(result.Events, line)
	}
	result.Total = len(result.Events)
	return nil
}

func agendaListContextOnConn(ctx context.Context, c *sql.Conn) (agendaListContext, error) {
	espaces, err := agendaIndexByID(ctx, c, "espace")
	if err != nil {
		return agendaListContext{}, err
	}
	comptes, err := agendaIndexByID(ctx, c, "compte")
	if err != nil {
		return agendaListContext{}, err
	}
	canaux, err := rowMap(ctx, c, "SELECT * FROM canal WHERE type='agenda'")
	if err != nil {
		return agendaListContext{}, err
	}
	canalByID := map[int64]map[string]any{}
	for _, row := range canaux {
		canalByID[mustInt(row, "id")] = row
	}
	return agendaListContext{espaces: espaces, comptes: comptes, canalByID: canalByID}, nil
}

func (l agendaListContext) rowsOf(ev core.AgendaEvent) agendaListRows {
	return agendaListRows{
		espace: agendaRowOf(l.espaces, ev.SpaceID),
		compte: agendaRowOf(l.comptes, ev.AccountID),
		canal:  agendaRowOf(l.canalByID, ev.ChannelID),
	}
}

func agendaConflictIndex(pairs []core.AgendaConflict) map[int64][]int64 {
	inConflict := map[int64][]int64{}
	for _, pair := range pairs {
		inConflict[pair.A.ID] = append(inConflict[pair.A.ID], pair.B.ID)
		inConflict[pair.B.ID] = append(inConflict[pair.B.ID], pair.A.ID)
	}
	return inConflict
}

func newAgendaListFilter(opts AgendaListOptions) agendaListFilter {
	return agendaListFilter{
		unansweredOnly: opts.UnansweredOnly,
		conflictsOnly:  opts.ConflictsOnly,
		agenda:         strings.ToLower(strings.TrimSpace(opts.Agenda)),
		space:          strings.ToLower(strings.TrimSpace(opts.Space)),
		category:       strings.ToLower(strings.TrimSpace(opts.Category)),
		account:        strings.ToLower(strings.TrimSpace(opts.Account)),
		connector:      strings.ToLower(strings.TrimSpace(opts.Connector)),
		tool:           strings.ToLower(strings.TrimSpace(opts.Tool)),
	}
}

func (f agendaListFilter) keepsState(ev core.AgendaEvent, conflicting bool) bool {
	if f.unansweredOnly && (ev.OwnerAnswer == nil || *ev.OwnerAnswer != "notResponded") { //nolint:misspell // stored owner answer, shared with Python
		return false
	}
	return !f.conflictsOnly || conflicting
}

func (f agendaListFilter) keepsSource(ev core.AgendaEvent, rows agendaListRows) bool {
	if f.agenda != "" && !agendaNameMatches(ev, rows.canal, f.agenda) {
		return false
	}
	if f.space != "" && !spaceRowMatches(rows.espace, f.space) {
		return false
	}
	if f.category != "" && (rows.espace == nil || !agendaFoldEquals(rows.espace, "categorie", f.category)) {
		return false
	}
	if f.account != "" && (rows.compte == nil || !agendaMatchesAny(rows.compte, f.account, "slug", "identifiant")) {
		return false
	}
	if f.connector != "" && (rows.compte == nil || !agendaMatchesAny(rows.compte, f.connector, "provider", "slug")) {
		return false
	}
	return f.tool == "" || agendaFoldEquals(rows.canal, "outil", f.tool)
}

func agendaListLine(ev core.AgendaEvent, decisions []core.AgendaDecision, rows agendaListRows, loc *time.Location) AgendaEventLine {
	line := eventLineOf(ev, decisions, loc)
	if rows.espace != nil {
		line.Space = textPtr(rows.espace, "slug")
		line.Category = textPtr(rows.espace, "categorie")
	}
	if rows.compte != nil {
		line.Account = textPtr(rows.compte, "slug")
		line.Connector = textPtr(rows.compte, "provider")
	}
	if rows.canal != nil {
		line.Tool = textPtr(rows.canal, "outil")
	}
	return line
}
