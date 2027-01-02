// a key presented in open mode is still verified: a wrong or revoked one is refused, not read as no key,
// which would hand it the wake-ups of the main path (visum#433)

package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// with no subscription nothing is set: every caller reads all the wake-ups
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
	if native.clientKey == nil && view.KeyID != core.MainWakeupKey {
		noteOpenWakeupReachWarning(ctx, native, globals, view.KeyID)
	}
	return nil
}
