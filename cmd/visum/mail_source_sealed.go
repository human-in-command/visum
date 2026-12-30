package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

// The answer says that someone is sealed whether or not a mail was left out, or a search would tell what a
// sealed person wrote.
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

func shownSourceRecipients(ctx context.Context, native nativeRead, mails []core.SourceMessage) (
	[]core.SourceMessage, []string, error) {
	out := make([]core.SourceMessage, len(mails))
	var warnings []string
	for i, mail := range mails {
		shown, err := native.db.ShownSourceRecipients(ctx, mail.Recipients)
		if err != nil {
			return nil, nil, err
		}
		if len(shown) < len(mail.Recipients) {
			warnings = []string{native.rt.tr.T("msg.sealed.participant_not_shown")}
		}
		mail.Recipients = shown
		out[i] = mail
	}
	return out, warnings, nil
}
