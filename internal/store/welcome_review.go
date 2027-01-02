//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	welcomeReviewSystem       = "accueil_revue"
	welcomeReviewIgnorePrefix = "ignore:"
)

var mailFieldsMissingSQL = "WITH missing(id) AS MATERIALIZED (" +
	"SELECT m.id FROM message m LEFT JOIN message_mail mm ON mm.message_id=m.id " +
	"CROSS JOIN canal c ON c.id=m.canal_id " +
	"WHERE c.type='conversation_mail' AND m.ref_message IS NOT NULL " +
	"AND (mm.message_id IS NULL OR (mm.parser_version<? AND mm.reread_state IS NULL))" +
	") SELECT COUNT(*) AS n FROM missing CROSS JOIN message m ON m.id=missing.id WHERE " +
	unsealedMessageCondition("m")

func (d *DB) welcomeReview(ctx context.Context, opts WelcomeOptions, result *WelcomeResult) error {
	if opts.Short || d.reach != nil {
		return nil
	}
	for _, rule := range result.FollowRules {
		if rule.ToConfirm {
			result.Review.FollowToConfirm++
		}
	}
	return d.readConn(ctx, func(c *sql.Conn) error {
		hasMail, err := oneRow(ctx, c, "SELECT 1 AS ok FROM canal WHERE type='conversation_mail' LIMIT 1")
		if err != nil {
			return fmt.Errorf("read the mail fields to review: %w", err)
		}
		if hasMail != nil {
			mails, err := rowMap(ctx, c, mailFieldsMissingSQL, core.MailParserVersion)
			if err != nil {
				return fmt.Errorf("read the mail fields to review: %w", err)
			}
			if len(mails) > 0 {
				result.Review.MailFieldsMissing = int(mustInt(mails[0], "n"))
			}
		}
		mandates, err := rowMap(ctx, c,
			"SELECT id, client_key_id FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le<=?) ORDER BY id",
			opts.NowISO)
		if err != nil {
			return fmt.Errorf("read the mandates to review: %w", err)
		}
		seen := d.seenMandates(mandates)
		result.Review.MandatesToVerify = make([]int64, 0, len(seen))
		for _, row := range seen {
			result.Review.MandatesToVerify = append(result.Review.MandatesToVerify, mustInt(row, "id"))
		}
		dismissed, err := d.reviewDismissalsOnConn(ctx, c)
		if err != nil {
			return err
		}
		result.ReviewDismissed = dismissed
		return nil
	})
}

func (d *DB) reviewDismissalsOnConn(ctx context.Context, c *sql.Conn) (map[string]string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT cle, valeur FROM curseur WHERE systeme=? AND compte_id=0 AND cle LIKE ?",
		welcomeReviewSystem, welcomeReviewIgnorePrefix+"%")
	if err != nil {
		return nil, fmt.Errorf("read the welcome review dismissals: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		kind := strings.TrimPrefix(rowString(row, "cle"), welcomeReviewIgnorePrefix)
		if kind != "" {
			out[kind] = rowString(row, "valeur")
		}
	}
	return out, nil
}

func (d *DB) ReviewDismissals(ctx context.Context) (map[string]string, error) {
	var out map[string]string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		out, err = d.reviewDismissalsOnConn(ctx, c)
		return err
	})
	return out, err
}

func (d *DB) IgnoreWelcomeReview(ctx context.Context, kind, version, nowISO string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return setCursorOnConn(ctx, c, welcomeReviewSystem, welcomeReviewIgnorePrefix+kind,
			core.NormalizeVersion(version), 0, nowISO)
	})
}

func (d *DB) ResetWelcomeReview(ctx context.Context, kind string, all bool) (int64, error) {
	var cleared int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var (
			res sql.Result
			err error
		)
		if all {
			res, err = c.ExecContext(ctx,
				"DELETE FROM curseur WHERE systeme=? AND compte_id=0 AND cle LIKE ?",
				welcomeReviewSystem, welcomeReviewIgnorePrefix+"%")
		} else {
			res, err = c.ExecContext(ctx,
				"DELETE FROM curseur WHERE systeme=? AND compte_id=0 AND cle=?",
				welcomeReviewSystem, welcomeReviewIgnorePrefix+kind)
		}
		if err != nil {
			return fmt.Errorf("reset the welcome review dismissals: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("count the cleared welcome review dismissals: %w", err)
		}
		cleared = n
		return nil
	})
	return cleared, err
}
