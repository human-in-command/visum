// Every method here only reads, and no secret value ever leaves this file: the rights reader answers
// validity, expiry, scope names and an error sentence only.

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

type StatePass struct {
	ID        int64
	Start     *string
	End       *string
	Connector string
	New       int64
	Mode      *string
	Errors    *string
}

type StateMandate struct {
	ID          int64
	Title       *string
	Origin      *string
	Supervision *string
	ActiveFrom  *string
	ExpiresAt   *string
	KeyID       *int64 // the client key it names (#797), nil for none
}

type StateWakeup struct {
	ID           int64
	Reason       string
	At           *string
	Acknowledged bool
}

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

func rowTextValue(row map[string]any, column string) string {
	if text := rowTextPtr(row, column); text != nil {
		return *text
	}
	return ""
}

func rowIntValue(row map[string]any, column string) int64 {
	if n, ok := row[column].(int64); ok {
		return n
	}
	return 0
}

func passFromRow(row map[string]any) StatePass {
	return StatePass{
		ID: rowIntValue(row, "id"), Start: rowTextPtr(row, "debut"), End: rowTextPtr(row, "fin"),
		Connector: rowTextValue(row, "connecteur"), New: rowIntValue(row, "nouveaux"),
		Mode: rowTextPtr(row, "mode"), Errors: rowTextPtr(row, "erreurs"),
	}
}

func (d *DB) StateSnapshot(ctx context.Context, nowISO string) (out StateSnapshot, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if qerr := statePassesOnConn(ctx, c, &out); qerr != nil {
			return qerr
		}
		if qerr := d.stateMandatesOnConn(ctx, c, nowISO, &out); qerr != nil {
			return qerr
		}
		return d.stateWakeupsOnConn(ctx, c, &out)
	})
	if err != nil {
		return StateSnapshot{}, fmt.Errorf("read the application state: %w", err)
	}
	if serr := d.stateSettings(ctx, &out); serr != nil {
		return StateSnapshot{}, serr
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

func statePassesOnConn(ctx context.Context, c *sql.Conn, out *StateSnapshot) error {
	rows, err := rowMap(ctx, c, "SELECT * FROM passe ORDER BY id DESC LIMIT 1")
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		pass := passFromRow(rows[0])
		out.LastPass = &pass
	}
	rows, err = rowMap(ctx, c, "SELECT * FROM passe WHERE erreurs IS NOT NULL AND erreurs<>'' ORDER BY id DESC LIMIT 5")
	if err != nil {
		return err
	}
	out.RecentFailures = []StatePass{}
	for _, row := range rows {
		out.RecentFailures = append(out.RecentFailures, passFromRow(row))
	}
	// per account and connector: passes of several accounts interleaved would hide a failing one between healthy ones
	out.ConsecutiveFailures, err = maxConsecutiveFailuresOnConn(ctx, c)
	return err
}

func (d *DB) stateMandatesOnConn(ctx context.Context, c *sql.Conn, nowISO string, out *StateSnapshot) error {
	rows, err := rowMap(ctx, c,
		"SELECT * FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le>?) ORDER BY id", nowISO)
	if err != nil {
		return err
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
	return nil
}

func (d *DB) stateWakeupsOnConn(ctx context.Context, c *sql.Conn, out *StateSnapshot) error {
	rows, err := rowMap(ctx, c, "SELECT * FROM reveil WHERE suite IS NULL AND "+unsealedWakeupCondition("reveil")+
		" AND "+d.wakeupView.waiting("reveil")+" ORDER BY id")
	if err != nil {
		return err
	}
	if err := d.showWakeupsOnConn(ctx, c, rows...); err != nil {
		return err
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
}

func (d *DB) stateSettings(ctx context.Context, out *StateSnapshot) error {
	for _, setting := range []struct {
		key string
		dst **string
	}{
		{"mode_collecte", &out.CollectMode},
		{"phase", &out.Phase},
		{core.SeenVersionKey, &out.SeenVersion},
	} {
		value, found, err := d.Setting(ctx, setting.key)
		if err != nil {
			return err
		}
		if found {
			text := value
			*setting.dst = &text
		}
	}
	return nil
}

// "" for an in-memory database.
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

// 0 when the database knows no candidate slug: the legacy row is read then.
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

func (d *DB) CursorSections(ctx context.Context, system string, accountID int64) (map[string]bool, error) {
	out := map[string]bool{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT compte_id, valeur, maj_le FROM curseur WHERE systeme=? AND cle='etat'", system)
		if qerr != nil {
			return qerr
		}
		chosen := cursorSectionsChosen(rows, accountID)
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

func cursorSectionsChosen(rows []map[string]any, accountID int64) map[string]any {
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
	return chosen
}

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

func (d *DB) NotesChatStates(ctx context.Context, system string, accountID int64, refs []string) ([]StateNotesChat, error) {
	sections, err := d.CursorSections(ctx, system, accountID)
	if err != nil {
		return nil, err
	}
	out := []StateNotesChat{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, ref := range refs {
			line, err := notesChatStatesLine(ctx, c, system, ref, sections["notes"])
			if err != nil {
				return err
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

func notesChatStatesLine(ctx context.Context, c *sql.Conn, system, ref string, seeded bool) (StateNotesChat, error) {
	line := StateNotesChat{Ref: ref, Seeded: seeded}
	rows, qerr := rowMap(ctx, c,
		"SELECT id, type FROM canal WHERE systeme=? AND ref_externe=?", system, ref)
	if qerr != nil {
		return line, qerr
	}
	if len(rows) > 0 {
		id := rowIntValue(rows[0], "id")
		line.ChannelID = &id
		ctype := rowTextValue(rows[0], "type")
		line.ChannelType = &ctype
		var count int64
		if qerr := c.QueryRowContext(ctx,
			"SELECT COUNT(*) AS n FROM message WHERE canal_id=?", id).Scan(&count); qerr != nil {
			return line, fmt.Errorf("count the notes messages: %w", qerr)
		}
		line.Messages = count
		rows, qerr = rowMap(ctx, c,
			"SELECT recu_le, de_titulaire FROM message WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 1", id)
		if qerr != nil {
			return line, qerr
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
			return line, qerr
		}
		if len(rows) > 0 {
			line.LastOwnerAt = rowTextPtr(rows[0], "r")
		}
	}
	return line, nil
}

type StateReactiveChannel struct {
	ID            int64
	Type          string
	Title         *string
	ReactiveUntil *string
}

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

// All real sends, whatever the reach, each saying whether the reach holds it: the audit of a key with a reach
// pairs the journal with all of them and counts only its own.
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

// Reads `main.envoi` around the view of the reach on purpose, and asks the view which rows it keeps.
const auditSendsSQL = "SELECT le, id IN (SELECT id FROM temp.envoi) AS in_reach FROM main.envoi WHERE simule=0 AND le>=?"
