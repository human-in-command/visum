// Who a wake-up read is for (visum#433): the client key of the call when it has a wake-up subscription, the owner's
// terminal, or the main path. As for a claim, a key presented in open mode is verified: a wrong or revoked one is
// refused rather than read as no key, which would hand it the wake-ups of the main path.

package main

import (
	"context"

	"github.com/human-in-command/visum/internal/store"
)

// seeWakeups sets whose wake-ups the call reads. With no subscription it does nothing: every caller reads them all.
func seeWakeups(ctx context.Context, native nativeRead, globals globalOpts) error {
	subscriptions, err := native.db.WakeSubscriptions(ctx)
	if err != nil || len(subscriptions) == 0 {
		return err
	}
	caller, err := claimCallerOf(ctx, native, globals)
	if err != nil {
		return err
	}
	view := store.WakeupView{Console: caller.Console}
	if len(subscriptions[caller.KeyID]) > 0 {
		view.KeyID = caller.KeyID
	}
	native.db.SetWakeupView(view)
	return nil
}
