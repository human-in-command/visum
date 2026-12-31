//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

const (
	shownTitleTable = "temp.visum_shown_title"
	shownTitleDDL   = "CREATE TEMP TABLE IF NOT EXISTS visum_shown_title (id INTEGER PRIMARY KEY, titre TEXT NOT NULL)"
	shownChannels   = "SELECT t.id, t.cree_le, t.systeme, t.type, t.ref_externe, " +
		"COALESCE((SELECT s.titre FROM " + shownTitleTable + " s WHERE s.id=t.id), t.titre) AS titre, " +
		"t.chaud_jusqu_a, t.reactif_jusqu_a, t.compte_id, t.espace_id, t.outil, t.droits FROM main.canal AS t"
)

func shownTitleCandidatesSQL() string {
	carried := "SELECT 1 FROM main.message x WHERE x.canal_id=c.id " +
		"AND x.objet IN (c.titre, 'RE: '||c.titre, 'Re: '||c.titre) AND " + unsealedMessageCondition("x")
	return "SELECT c.id, c.titre, m.objet FROM main.canal c " +
		"LEFT JOIN main.message m ON m.canal_id=c.id AND " + unsealedMessageCondition("m") +
		" WHERE c.type='" + core.ChannelMail + "' AND c.titre<>'' AND c.titre<>? " +
		"AND NOT EXISTS (" + carried + ") ORDER BY c.id, m.recu_le, m.id"
}

func hiddenTitlesOnConn(ctx context.Context, c *sql.Conn) (hidden map[int64]string, err error) {
	rows, err := c.QueryContext(ctx, shownTitleCandidatesSQL(), core.NewMailChannelTitle)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	hidden = map[int64]string{}
	var id int64
	var title string
	var readable []string
	keep := func() {
		if shown := core.ShownMailTitle(title, readable); shown != title {
			hidden[id] = shown
		}
		readable = readable[:0]
	}
	for rows.Next() {
		var next int64
		var nextTitle string
		var subject sql.NullString
		if err := rows.Scan(&next, &nextTitle, &subject); err != nil {
			return nil, err
		}
		if next != id && id != 0 {
			keep()
		}
		id, title = next, nextTitle
		readable = append(readable, subject.String)
	}
	if id != 0 {
		keep()
	}
	return hidden, rows.Err()
}

func listShownTitlesOnConn(ctx context.Context, c *sql.Conn) error {
	var sealed bool
	if err := c.QueryRowContext(ctx, "SELECT EXISTS ("+sealedPersonIDsSQL+")").Scan(&sealed); err != nil {
		return fmt.Errorf("check for sealed persons: %w", err)
	}
	if !sealed {
		return nil
	}
	hidden, err := hiddenTitlesOnConn(ctx, c)
	if err != nil {
		return fmt.Errorf("read the titles of the mail conversations: %w", err)
	}
	for id, shown := range hidden {
		if _, err := c.ExecContext(ctx, "INSERT INTO "+shownTitleTable+" (id, titre) VALUES (?,?)", id, shown); err != nil {
			return fmt.Errorf("hide the title of conversation #%d: %w", id, err)
		}
	}
	if len(hidden) == 0 {
		return nil
	}
	// The view of a key's reach already shows these titles.
	var reached bool
	if err := c.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM temp.sqlite_master WHERE name=?)",
		reachMarkerTable).Scan(&reached); err != nil {
		return fmt.Errorf("check the reach of the call: %w", err)
	}
	if reached {
		return nil
	}
	if _, err := c.ExecContext(ctx, "CREATE TEMP VIEW IF NOT EXISTS canal AS "+shownChannels); err != nil {
		return fmt.Errorf("show the titles of the sealed conversations: %w", err)
	}
	return nil
}

func (d *DB) storedChannels() string {
	if d.reach != nil {
		return "canal"
	}
	return "main.canal"
}
