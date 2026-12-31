package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func addPartialInvitee(ctx context.Context, db *store.DB, ref string, rec core.MailRecipientDetail,
	partial *[]core.MailRecipientDetail) error {
	if rec.PersonID == nil {
		return nil
	}
	slug, names, err := db.PersonDesignations(ctx, *rec.PersonID)
	if err == nil && !core.NamesInFull(ref, slug, names) {
		*partial = append(*partial, rec)
	}
	return err
}
