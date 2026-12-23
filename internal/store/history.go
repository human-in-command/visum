// The storage of the historical backfill (ported from the cursor and page half of
// `assistant/historique.py`): the cursors of its sources (the exact JSON shape the reference stores, so a run
// started by one implementation resumes on the other), the status of those cursors, and the write of one page —
// channels, messages stored as closed with the history reason, recipients and the cursor of the page, all in one
// transaction, rolled back on a dry run. No wake-up is ever planned: what the backfill stores is closed.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// historySystemName is the cursor system of the backfill.
const historySystemName = core.HistorySystem //nolint:misspell // stored system name shared with Python

// ReadHistoryCursor reads one saved cursor of a source: nil when there is none or it does not parse
// (`lire_curseur`).
func (d *DB) ReadHistoryCursor(ctx context.Context, key string) (*core.HistoryCursor, error) {
	raw, found, err := d.GetCursor(ctx, historySystemName, key, 0)
	if err != nil || !found {
		return nil, err
	}
	var cursor core.HistoryCursor
	if json.Unmarshal([]byte(raw), &cursor) != nil {
		return nil, nil //nolint:nilerr // corrupt cursor treated as absent
	}
	return &cursor, nil
}

// WriteHistoryCursor saves one cursor of a source outside the write of a page (the unreadable 403 mark).
func (d *DB) WriteHistoryCursor(ctx context.Context, key string, cursor core.HistoryCursor, nowISO string) error {
	encoded, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	return d.SetCursor(ctx, historySystemName, key, string(encoded), 0)
}

// HistoryStatus is the read-only status of the cursors of the backfill (`etat_curseurs`): the sources by state,
// the messages read and inserted, and the instant the latest cursor was written ("" when there is none).
type HistoryStatus struct {
	Sources  int
	ByState  map[string]int
	Read     int
	Inserted int
	Updated  string
}

// HistoryStatusOf reads the status of the cursors of the backfill, a pure read.
func (d *DB) HistoryStatusOf(ctx context.Context) (HistoryStatus, error) {
	out := HistoryStatus{ByState: map[string]int{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		// the cursors of gap fills (gapCursorPrefix) are not sources of the backfill: they are kept apart
		rows, err := c.QueryContext(ctx,
			"SELECT cle, valeur, maj_le FROM curseur WHERE systeme=? AND cle NOT LIKE ?",
			historySystemName, gapCursorPrefix+"%")
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var key, value string
			var updated sql.NullString
			if err := rows.Scan(&key, &value, &updated); err != nil {
				return err
			}
			var cursor core.HistoryCursor
			_ = json.Unmarshal([]byte(value), &cursor)
			state := cursor.State
			if state == "" {
				state = "?"
			}
			out.ByState[state]++
			out.Sources++
			out.Read += cursor.Read
			out.Inserted += cursor.Inserted
			if updated.Valid && (out.Updated == "" || updated.String > out.Updated) {
				out.Updated = updated.String
			}
		}
		return rows.Err()
	})
	return out, err
}

// LastCompletePassStart is the start of the last successful pass of a system (`_derniere_passe`): complete
// mails or Teams, never a dry run, "" when there was none.
func (d *DB) LastCompletePassStart(ctx context.Context, system string) (string, error) {
	var start sql.NullString
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx,
			"SELECT MAX(debut) AS d FROM passe WHERE connecteur IN (?, ?) AND mode<>'a_sec' "+
				"AND fin IS NOT NULL AND (erreurs IS NULL OR erreurs NOT LIKE 'ECHEC%')",
			system, system+":teams").Scan(&start)
	})
	return start.String, err
}

// HistoryAccountIDs resolves the row ids of one configured account by slug, a pure read for the runs whose
// space upsert is skipped (`--dry-run`, the reference reads its account row there too): ok is false when the
// account has no row yet.
func (d *DB) HistoryAccountIDs(ctx context.Context, slug string) (accountID, spaceID int64, ok bool, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, rerr := oneRow(ctx, c, "SELECT id, espace_id FROM compte WHERE slug=?", slug)
		if rerr != nil || row == nil {
			return rerr
		}
		accountID, spaceID, ok = mustInt(row, "id"), mustInt(row, "espace_id"), true
		return nil
	})
	return accountID, spaceID, ok, err
}

// HistoryPageWrite is one page of one source of the backfill, ready to be written.
type HistoryPageWrite struct {
	System             string
	AccountID          *int64
	SpaceID            *int64
	Now                string
	Channels           []core.SourceChannel
	Messages           []core.SourceMessage
	CursorKey          string // "" writes no cursor
	Cursor             core.HistoryCursor
	DryRun             bool
	OwnerAddresses     []string
	OwnerPhones        []string
	DefaultCountryCode string
	DefaultMark        string
	WriteJournal       []core.WriteLogEntry
	Location           *time.Location
	Translator         *core.Translator
	// GapID (#824) is the recorded gap a gap-fill page reads: its messages are stored open, as a collection pass
	// stores them, and the wake-up candidates of those it inserted are kept on the gap in this transaction. 0 is a
	// backfill page: its messages are stored closed, with no candidate.
	GapID int64
	// SetAside is the gaps the fill of GapID leaves for the mails of the page it could not read, recorded in this
	// transaction: the cursor never moves past a mail that nothing names.
	SetAside []core.CollectionGap
}

// HistoryPageCounts is what the write of one page answered.
type HistoryPageCounts struct {
	Inserted       int
	AlreadyKnown   int
	Moved          int
	Errors         int
	Recipients     int
	PersonsCreated int
}

// WriteHistoryPage writes one page in ONE transaction (`_ecrire_page`): the channels, the messages stored as
// closed with the history reason, their recipients, and the cursor that describes the page — a resume stands at
// the page, so at the message: the insertion is idempotent. A dry run writes nothing at all.
func (d *DB) WriteHistoryPage(ctx context.Context, in HistoryPageWrite) (HistoryPageCounts, error) {
	var result IngestResult
	seedReason := core.HistoryCloseReason
	if in.GapID != 0 {
		seedReason = ""
	}
	err := d.tx(ctx, func(c *sql.Conn) error {
		collection := core.Collection{Channels: in.Channels, Messages: in.Messages}
		var ierr error
		result, ierr = d.ingestCollectionOnConn(ctx, c, collection, IngestOptions{
			System: in.System, AccountID: in.AccountID, SpaceID: in.SpaceID, Now: in.Now,
			SeedReason: seedReason, OwnerAddresses: in.OwnerAddresses, OwnerPhones: in.OwnerPhones,
			DefaultCountryCode: in.DefaultCountryCode, DefaultMark: in.DefaultMark,
			WriteJournal: in.WriteJournal, Location: in.Location, Translator: in.Translator, DryRun: in.DryRun,
		})
		if ierr != nil {
			return ierr
		}
		if in.GapID != 0 && !in.DryRun {
			if gerr := insertGapWakeupsOnConn(ctx, c, in.GapID, result.Messages); gerr != nil {
				return gerr
			}
			if gerr := recordSetAsideGapsOnConn(ctx, c, in.GapID, in.SetAside, in.Now); gerr != nil {
				return gerr
			}
		}
		if in.CursorKey != "" && !in.DryRun {
			// the cursor counts the page it describes: its inserted total takes this page in before it is
			// saved (`curseur(compte)` in the reference writes after adding `compte["inseres"]`).
			in.Cursor.Inserted += result.Counts.Inserted
			encoded, merr := json.Marshal(in.Cursor)
			if merr != nil {
				return merr
			}
			if serr := setCursorOnConn(ctx, c, historySystemName, in.CursorKey, string(encoded), 0, in.Now); serr != nil {
				return serr
			}
		}
		if in.DryRun {
			return errIngestDryRun
		}
		return nil
	})
	if err != nil && !errors.Is(err, errIngestDryRun) {
		return HistoryPageCounts{}, err
	}
	return historyPageCountsOf(result), nil
}

// historyPageCountsOf maps the ingest answer to the counts of a page.
func historyPageCountsOf(result IngestResult) HistoryPageCounts {
	return HistoryPageCounts{
		Inserted: result.Counts.Inserted, AlreadyKnown: result.Counts.AlreadyKnown, Moved: result.Counts.Moved,
		Errors: len(result.FailedMails), Recipients: int(result.Recipients), PersonsCreated: result.PersonsCreated,
	}
}

// ResolveHistoryPerson resolves one `--person` of the backfill (`resoudre_personne`): by id, by slug, or by one
// unambiguous name match. A person nothing names is refused with the catalogue code of the reference.
func (d *DB) ResolveHistoryPerson(ctx context.Context, ref string, tr *core.Translator) (int64, error) {
	row, _, err := d.resolvePerson(ctx, ref)
	if err != nil {
		switch {
		case errors.Is(err, ErrPersonNotFound):
			reason := ref
			if tr != nil {
				reason = tr.T("msg.services_memoire.person_not_found", core.StringParam("ref", ref))
			}
			return 0, &core.AppError{Code: "personne_introuvable", Reason: reason}
		case errors.Is(err, ErrAmbiguousPerson):
			return 0, &core.AppError{Code: "usage", Reason: err.Error()}
		}
		return 0, err
	}
	if row == nil {
		return 0, &core.AppError{Code: "personne_introuvable", Reason: ref}
	}
	return mustInt(row, "id"), nil
}

// FixSentSenders corrects the senders of the mails the owner sent (the received copies of them, `corriger_emetteurs_envoyes`).
func (d *DB) FixSentSenders(ctx context.Context) (int, error) {
	var corrected int
	err := d.tx(ctx, func(c *sql.Conn) error {
		n, err := fixSentSendersOnConn(ctx, c)
		corrected = int(n)
		return err
	})
	return corrected, err
}
