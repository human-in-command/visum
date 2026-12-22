// On-demand calendar import (ported from `importer_depuis_connecteur` and `ancre_lecture` of
// `assistant/services_agenda.py`): events read at the source on demand are stored the way a
// collection pass stores them, silently (no message, no wake-up), and an event inside the
// collection window keeps the collection anchor as its last-read mark, so a read beyond the window
// never makes the agenda of the window read as gone between two passes.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// AgendaOnDemandResult is what one on-demand import stored: how many events, and the anchor it
// kept for them.
type AgendaOnDemandResult struct {
	Count        int
	AnchorISO    string
	WindowEndISO string
}

// AgendaCollectionWindowEnd is `fin_fenetre_collecte`: the end (UTC ISO) of the window the
// collection reads; beyond it, an event is read on demand.
func AgendaCollectionWindowEnd(nowISO string, loc *time.Location) (string, error) {
	_, end, err := core.DaysWindow(nowISO, core.AgendaCollectionDays, 0, loc)
	return end, err
}

// AgendaReadAnchor is `ancre_lecture`: the last read of the agenda BY THE COLLECTION (an event
// read on demand beyond its window does not move it), "" when the calendar was never read.
func (d *DB) AgendaReadAnchor(ctx context.Context, windowEndISO string) (string, error) {
	var anchor *string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT MAX(vu_le) AS m FROM evenement WHERE debut<?", windowEndISO)
		if err != nil {
			return err
		}
		anchor = textPtr(row, "m")
		return nil
	})
	if err != nil || anchor == nil {
		return "", err
	}
	return *anchor, nil
}

// OwnerAddressesSetting is the `adresses_titulaire` setting as its non-empty items, as Python splits it.
func (d *DB) OwnerAddressesSetting(ctx context.Context) ([]string, error) {
	value, _, err := d.Setting(ctx, "adresses_titulaire")
	if err != nil || value == "" {
		return []string{}, err
	}
	out := []string{}
	for _, entry := range strings.Split(value, ",") {
		if entry != "" {
			out = append(out, entry)
		}
	}
	return out, nil
}

// AccountRowBySlug is the database id and space of one account slug (nil each when it is not stored).
func (d *DB) AccountRowBySlug(ctx context.Context, slug string) (accountID, spaceID *int64, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, rerr := oneRow(ctx, c, "SELECT id, espace_id FROM compte WHERE slug=?", slug)
		if rerr != nil || row == nil {
			return rerr
		}
		accountID, spaceID = intPtr(row, "id"), intPtr(row, "espace_id")
		return nil
	})
	return accountID, spaceID, err
}

// AgendaEventLookup is `_chercher_en_base`: the local row by database id, remote ref or sole ical_uid,
// nil when absent; a series with several occurrences is refused with ErrAmbiguousEvent.
func (d *DB) AgendaEventLookup(ctx context.Context, ref string) (*core.AgendaEvent, error) {
	var found *core.AgendaEvent
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		found, err = agendaEventByRefOnConn(ctx, c, ref)
		return err
	})
	return found, err
}

// ImportEventsOnDemand is `importer_depuis_connecteur`: the events read at the source on demand
// are stored silently, one unique reference each, and the ones inside the collection window keep
// the anchor as their last-read mark. Never a wake-up, never a message: the collection decides of
// those, inside its own window.
func (d *DB) ImportEventsOnDemand(ctx context.Context, events []core.SourceEvent, opts IngestOptions,
	loc *time.Location) (AgendaOnDemandResult, error) {
	seen := map[string]core.SourceEvent{}
	for _, ev := range events {
		seen[ev.Ref] = ev
	}
	unique := make([]core.SourceEvent, 0, len(seen))
	for _, ev := range seen {
		unique = append(unique, ev)
	}
	windowEnd, err := AgendaCollectionWindowEnd(opts.Now, loc)
	if err != nil {
		return AgendaOnDemandResult{}, err
	}
	anchor, err := d.AgendaReadAnchor(ctx, windowEnd)
	if err != nil {
		return AgendaOnDemandResult{}, err
	}
	if len(opts.OwnerAddresses) == 0 {
		opts.OwnerAddresses, err = d.OwnerAddressesSetting(ctx)
		if err != nil {
			return AgendaOnDemandResult{}, err
		}
	}
	out := AgendaOnDemandResult{Count: len(unique), AnchorISO: anchor, WindowEndISO: windowEnd}
	collection := core.Collection{Events: unique, InitialSections: []string{"agenda"}}
	// a write of a key with a reach stores only what an account of its reach gave (#794)
	if d.reach != nil && d.reachWriting && (opts.AccountID == nil || !d.reach.Accounts[*opts.AccountID]) {
		return AgendaOnDemandResult{}, core.WriteTargetFound(d.reach, false)
	}
	err = d.outsideCut(ctx, func() error {
		return d.tx(ctx, func(c *sql.Conn) error {
			if _, err := d.ingestCollectionOnConn(ctx, c, collection, opts); err != nil {
				return err
			}
			return applyOnDemandAnchorOnConn(ctx, c, unique, anchor, windowEnd)
		})
	})
	if err != nil {
		return AgendaOnDemandResult{}, err
	}
	return out, nil
}

// applyOnDemandAnchorOnConn keeps the collection anchor for every imported event inside the
// window: its last-read mark is the collection's, not this read's.
func applyOnDemandAnchorOnConn(ctx context.Context, c *sql.Conn, events []core.SourceEvent,
	anchor, windowEnd string) error {
	if anchor == "" {
		return nil
	}
	for _, ev := range events {
		if ev.Start == "" || ev.Start >= windowEnd {
			continue
		}
		if _, err := c.ExecContext(ctx,
			"UPDATE evenement SET vu_le=? WHERE ref_evenement=? AND vu_le>?", anchor, ev.Ref, anchor); err != nil {
			return err
		}
	}
	return nil
}
