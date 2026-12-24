// Read-only queries of `visum state` (ported from `services_etat.etat` and `etat_notes`), plus the
// connector rights derived from the vault without a network call. Every method here only reads: the
// depot was opened (and migrated) by the caller, no row is written, and no secret value ever leaves
// this file — the rights reader answers validity, expiry, scope names and an error sentence only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// StatePass is one collection pass row as `state` summarizes it (`passe_resume`).
type StatePass struct {
	ID        int64
	Start     *string
	End       *string
	Connector string
	New       int64
	Mode      *string
	Errors    *string
}

// StateMandate is one active mandate row as `state` lists it.
type StateMandate struct {
	ID          int64
	Title       *string
	Origin      *string
	Supervision *string
	ActiveFrom  *string
	ExpiresAt   *string
	KeyID       *int64 // the client key it names (#797), nil for none
}

// StateWakeup is one open wake-up row as `state` lists it.
type StateWakeup struct {
	ID           int64
	Reason       string
	At           *string
	Acknowledged bool
}

// StateSnapshot is everything `state` reads from the database in one pass.
type StateSnapshot struct {
	LastPass            *StatePass
	RecentFailures      []StatePass
	ConsecutiveFailures int
	ActiveMandates      []StateMandate
	OpenWakeups         []StateWakeup
	OwnerOpenWakeupIDs  []int64
	CollectMode         *string
	AutoSuspended       bool
	Phase               *string
	SeenVersion         *string
	DBPath              string
}

// rowTextPtr reads a nullable text column of a rowMap row.
func rowTextPtr(row map[string]any, column string) *string {
	switch value := row[column].(type) {
	case nil:
		return nil
	case string:
		text := value
		return &text
	case []byte:
		text := string(value)
		return &text
	default:
		text := fmt.Sprintf("%v", value)
		return &text
	}
}

// rowTextValue reads a text column, "" when NULL.
func rowTextValue(row map[string]any, column string) string {
	if text := rowTextPtr(row, column); text != nil {
		return *text
	}
	return ""
}

// rowIntValue reads an integer column, 0 when NULL or absent.
func rowIntValue(row map[string]any, column string) int64 {
	if n, ok := row[column].(int64); ok {
		return n
	}
	return 0
}

// passFromRow maps one passe row.
func passFromRow(row map[string]any) StatePass {
	return StatePass{
		ID: rowIntValue(row, "id"), Start: rowTextPtr(row, "debut"), End: rowTextPtr(row, "fin"),
		Connector: rowTextValue(row, "connecteur"), New: rowIntValue(row, "nouveaux"),
		Mode: rowTextPtr(row, "mode"), Errors: rowTextPtr(row, "erreurs"),
	}
}

// StateSnapshot reads passes, failures, mandates, open wake-ups and the state settings.
func (d *DB) StateSnapshot(ctx context.Context, nowISO string) (out StateSnapshot, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c, "SELECT * FROM passe ORDER BY id DESC LIMIT 1")
		if qerr != nil {
			return qerr
		}
		if len(rows) > 0 {
			pass := passFromRow(rows[0])
			out.LastPass = &pass
		}
		rows, qerr = rowMap(ctx, c, "SELECT * FROM passe WHERE erreurs IS NOT NULL AND erreurs<>'' ORDER BY id DESC LIMIT 5")
		if qerr != nil {
			return qerr
		}
		out.RecentFailures = []StatePass{}
		for _, row := range rows {
			out.RecentFailures = append(out.RecentFailures, passFromRow(row))
		}
		// per account and connector: passes of several accounts interleaved would hide a failing one between healthy ones
		if out.ConsecutiveFailures, qerr = maxConsecutiveFailuresOnConn(ctx, c); qerr != nil {
			return qerr
		}
		rows, qerr = rowMap(ctx, c,
			"SELECT * FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le>?) ORDER BY id", nowISO)
		if qerr != nil {
			return qerr
		}
		out.ActiveMandates = []StateMandate{}
		for _, row := range d.heldMandates(rows) {
			out.ActiveMandates = append(out.ActiveMandates, StateMandate{
				ID: rowIntValue(row, "id"), Title: rowTextPtr(row, "titre"),
				Origin: rowTextPtr(row, "origine"), Supervision: rowTextPtr(row, "supervision"),
				ActiveFrom: rowTextPtr(row, "actif_du"), ExpiresAt: rowTextPtr(row, "expire_le"),
				KeyID: intPtr(row, creatorKeyColumn),
			})
		}
		rows, qerr = rowMap(ctx, c, "SELECT * FROM reveil WHERE suite IS NULL AND "+unsealedWakeupCondition("reveil")+
			" AND "+d.wakeupView.waiting("reveil")+" ORDER BY id")
		if qerr != nil {
			return qerr
		}
		if qerr = d.showWakeupsOnConn(ctx, c, rows...); qerr != nil {
			return qerr
		}
		out.OpenWakeups = []StateWakeup{}
		out.OwnerOpenWakeupIDs = []int64{}
		for _, row := range rows {
			wake := StateWakeup{
				ID: rowIntValue(row, "id"), Reason: rowTextValue(row, "motif"),
				At: rowTextPtr(row, "le"), Acknowledged: rowTextPtr(row, "pris_en_compte_le") != nil,
			}
			out.OpenWakeups = append(out.OpenWakeups, wake)
			if wake.Reason == "titulaire" && !wake.Acknowledged { //nolint:misspell // stored wake-up reason, shared with Python
				out.OwnerOpenWakeupIDs = append(out.OwnerOpenWakeupIDs, wake.ID)
			}
		}
		return nil
	})
	if err != nil {
		return StateSnapshot{}, fmt.Errorf("read the application state: %w", err)
	}
	for _, setting := range []struct {
		key string
		dst **string
	}{
		{"mode_collecte", &out.CollectMode},
		{"phase", &out.Phase},
		{core.SeenVersionKey, &out.SeenVersion},
	} {
		value, found, serr := d.Setting(ctx, setting.key)
		if serr != nil {
			return StateSnapshot{}, serr
		}
		if found {
			text := value
			*setting.dst = &text
		}
	}
	auto, serr := d.AutoSuspended(ctx)
	if serr != nil {
		return StateSnapshot{}, serr
	}
	out.AutoSuspended = auto
	path, perr := d.DatabaseListPath(ctx)
	if perr != nil {
		return StateSnapshot{}, perr
	}
	out.DBPath = path
	return d.reachStateSnapshot(out), nil
}

// DatabaseListPath is the file of the main database (`PRAGMA database_list`), "" for an in-memory base.
func (d *DB) DatabaseListPath(ctx context.Context) (path string, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c, "PRAGMA database_list")
		if qerr != nil {
			return qerr
		}
		fallback := ""
		for _, row := range rows {
			file := rowTextValue(row, "file")
			if file == "" {
				continue
			}
			if rowTextValue(row, "name") == "main" {
				path = file
				return nil
			}
			if fallback == "" {
				fallback = file
			}
		}
		path = fallback
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read the database path: %w", err)
	}
	return path, nil
}

// SendsSince counts real sends since an ISO instant (the write audit of `state`).
func (d *DB) SendsSince(ctx context.Context, sinceISO string) (int64, error) {
	var n int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx,
			"SELECT COUNT(*) AS n FROM envoi WHERE simule=0 AND le>=?", sinceISO).Scan(&n)
	})
	if err != nil {
		return 0, fmt.Errorf("count the sends since %s: %w", sinceISO, err)
	}
	return n, nil
}

// ActiveAccountID is the id of the first candidate slug the database knows, 0 when none does
// (`compte_actif` reads the legacy row then).
func (d *DB) ActiveAccountID(ctx context.Context, slugs []string) (int64, error) {
	for _, slug := range slugs {
		var id int64
		err := d.readConn(ctx, func(c *sql.Conn) error {
			return c.QueryRowContext(ctx, "SELECT id FROM compte WHERE slug=?", slug).Scan(&id)
		})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("read account %s: %w", slug, err)
		}
		return id, nil
	}
	return 0, nil
}

// CursorSections is the set of sections of the cursors row read (`lire_curseurs`): the account row,
// else the legacy row, else nothing.
func (d *DB) CursorSections(ctx context.Context, system string, accountID int64) (map[string]bool, error) {
	out := map[string]bool{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT compte_id, valeur, maj_le FROM curseur WHERE systeme=? AND cle='etat'", system)
		if qerr != nil {
			return qerr
		}
		var chosen map[string]any
		for _, row := range rows {
			cid := rowIntValue(row, "compte_id")
			if cid == accountID {
				chosen = row
				break
			}
			if cid == 0 && chosen == nil {
				chosen = row
			}
		}
		if chosen == nil {
			return nil
		}
		text := rowTextValue(chosen, "valeur")
		if text == "" {
			return nil
		}
		var sections map[string]json.RawMessage
		if jerr := json.Unmarshal([]byte(text), &sections); jerr == nil {
			for key := range sections {
				out[key] = true
			}
			return nil
		}
		var list []string
		if jerr := json.Unmarshal([]byte(text), &list); jerr == nil {
			for _, key := range list {
				out[key] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the cursors of %s: %w", system, err)
	}
	return out, nil
}

// StateNotesChat is one notes chat row of `state` (`etat_notes`).
type StateNotesChat struct {
	Ref           string
	ChannelID     *int64
	ChannelType   *string
	Seeded        bool
	Messages      int64
	LastMessageAt *string
	LastFrom      *string
	LastOwnerAt   *string
}

// NotesChatStates reads the notes chats of the configuration, in order.
func (d *DB) NotesChatStates(ctx context.Context, system string, accountID int64, refs []string) ([]StateNotesChat, error) {
	sections, err := d.CursorSections(ctx, system, accountID)
	if err != nil {
		return nil, err
	}
	out := []StateNotesChat{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, ref := range refs {
			line := StateNotesChat{Ref: ref, Seeded: sections["notes"]}
			rows, qerr := rowMap(ctx, c,
				"SELECT id, type FROM canal WHERE systeme=? AND ref_externe=?", system, ref)
			if qerr != nil {
				return qerr
			}
			if len(rows) > 0 {
				id := rowIntValue(rows[0], "id")
				line.ChannelID = &id
				ctype := rowTextValue(rows[0], "type")
				line.ChannelType = &ctype
				var count int64
				if qerr := c.QueryRowContext(ctx,
					"SELECT COUNT(*) AS n FROM message WHERE canal_id=?", id).Scan(&count); qerr != nil {
					return fmt.Errorf("count the notes messages: %w", qerr)
				}
				line.Messages = count
				rows, qerr = rowMap(ctx, c,
					"SELECT recu_le, de_titulaire FROM message WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 1", id)
				if qerr != nil {
					return qerr
				}
				if len(rows) > 0 {
					line.LastMessageAt = rowTextPtr(rows[0], "recu_le")
					from := "assistant" //nolint:misspell // sender word of the reference, shared with Python
					if rowIntValue(rows[0], "de_titulaire") != 0 {
						from = "titulaire" //nolint:misspell // sender word of the reference, shared with Python
					}
					line.LastFrom = &from
				}
				rows, qerr = rowMap(ctx, c,
					"SELECT MAX(recu_le) AS r FROM message WHERE canal_id=? AND de_titulaire=1 AND COALESCE(emetteur,'titulaire')='titulaire'", id)
				if qerr != nil {
					return qerr
				}
				if len(rows) > 0 {
					line.LastOwnerAt = rowTextPtr(rows[0], "r")
				}
			}
			out = append(out, line)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the notes chats: %w", err)
	}
	return out, nil
}

// StateReactiveChannel is one channel in reactive mode whose window is open.
type StateReactiveChannel struct {
	ID            int64
	Type          string
	Title         *string
	ReactiveUntil *string
}

// ReactiveChannels lists the channels in reactive mode, window open (`canaux_reactifs`).
func (d *DB) ReactiveChannels(ctx context.Context, nowISO string) ([]StateReactiveChannel, error) {
	out := []StateReactiveChannel{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT id, systeme, compte_id, type, titre, ref_externe, reactif_jusqu_a FROM canal "+
				"WHERE reactif_jusqu_a IS NOT NULL AND reactif_jusqu_a>? AND "+unsealedChannelCondition("canal"), nowISO)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			out = append(out, StateReactiveChannel{
				ID: rowIntValue(row, "id"), Type: rowTextValue(row, "type"),
				Title: rowTextPtr(row, "titre"), ReactiveUntil: rowTextPtr(row, "reactif_jusqu_a"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the reactive channels: %w", err)
	}
	return out, nil
}

// SendsOfReachSince are the real sends since sinceISO, whatever the reach, each saying whether the reach of this depot
// holds it: the write audit of a key with a reach pairs the journal with all of them and counts its own.
func (d *DB) SendsOfReachSince(ctx context.Context, sinceISO string) ([]core.AuditSend, error) {
	out := []core.AuditSend{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, auditSendsSQL, sinceISO)
		for _, row := range rows {
			out = append(out, core.AuditSend{At: rowString(row, "le"), InReach: mustInt(row, "in_reach") != 0})
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the sends since %s: %w", sinceISO, err)
	}
	return out, nil
}

// auditSendsSQL reads `main.envoi` around the view of the reach, and asks the view which rows it keeps.
const auditSendsSQL = "SELECT le, id IN (SELECT id FROM temp.envoi) AS in_reach FROM main.envoi WHERE simule=0 AND le>=?"
