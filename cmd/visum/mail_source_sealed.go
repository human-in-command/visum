// The sealed persons on the mail reads that go to the provider (`mail search`, `mail thread`): the same filter as the
// stored reads.

package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

// unsealedSourceMails leaves out the mails of the sealed persons, and says whether anyone is sealed: the answer says
// so whether or not a mail was left out, or a search would tell what a sealed person wrote.
func unsealedSourceMails(ctx context.Context, native nativeRead, mails []core.SourceMessage) (
	[]core.SourceMessage, bool, error) {
	anyone, err := native.db.AnyoneSealed(ctx)
	if err != nil || !anyone {
		return mails, false, err
	}
	sealed, err := native.db.SealedRecipients(ctx, core.SourceMailAddresses(mails))
	if err != nil {
		return nil, false, err
	}
	owner, err := native.db.OwnerAddresses(ctx)
	if err != nil {
		return nil, false, err
	}
	refs := make([]string, len(mails))
	for i := range mails {
		refs[i] = mails[i].Ref
	}
	stored, err := native.db.SealedMessageRefs(ctx, refs)
	if err != nil {
		return nil, false, err
	}
	return core.LeaveOutSealedMails(mails, sealed, owner, stored), true, nil
}
