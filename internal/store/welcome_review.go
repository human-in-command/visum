//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

var mailFieldsMissingSQL = "SELECT COUNT(*) AS n FROM message m JOIN canal c ON c.id=m.canal_id " +
	"LEFT JOIN message_mail mm ON mm.message_id=m.id " +
	"WHERE c.type='conversation_mail' AND m.ref_message IS NOT NULL " +
	"AND (mm.message_id IS NULL OR (mm.parser_version<? AND mm.reread_state IS NULL)) AND " +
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
		mails, err := rowMap(ctx, c, mailFieldsMissingSQL, core.MailParserVersion)
		if err != nil {
			return fmt.Errorf("read the mail fields to review: %w", err)
		}
		if len(mails) > 0 {
			result.Review.MailFieldsMissing = int(mustInt(mails[0], "n"))
		}
		mandates, err := rowMap(ctx, c,
			"SELECT id FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le<=?) ORDER BY id", opts.NowISO)
		if err != nil {
			return fmt.Errorf("read the mandates to review: %w", err)
		}
		result.Review.MandatesToVerify = make([]int64, 0, len(mandates))
		for _, row := range mandates {
			result.Review.MandatesToVerify = append(result.Review.MandatesToVerify, mustInt(row, "id"))
		}
		return nil
	})
}
