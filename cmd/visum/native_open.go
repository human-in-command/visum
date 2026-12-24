// The opening of the native read side (#765): openNativeOn opens the database of a read with a given open function and
// returns the failure instead of writing it, so that `health --notify` can answer a database it could not read with a
// short busy timeout. openNativeRead (state.go) keeps its answer and its exit codes; both paths share the same gates.

package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// openNativeOn opens the database of a read with the configuration it loaded, through open (the store's default, or
// a shorter busy timeout). internal is the internal name of the command, which the role and the reach of a client key
// are checked against. The failure is returned, not written: the caller decides what it answers.
func openNativeOn(rt runtimeConfig, internal string, argv []string, globals globalOpts,
	open func(context.Context, string) (*store.DB, error)) (nativeRead, error) {
	now := time.Now()
	ctx := context.Background()
	servedBySocket, peerUID := servedIdentity(os.Getenv)
	presented := resolvePresentedClientKey(globals.clientKey, os.Getenv)
	if err := refuseOutsideConsole(rt, catalogueLeafOf(internal), presented, servedBySocket); err != nil {
		return nativeRead{}, err
	}
	db, err := open(ctx, resolveDBPath(rt.conf, globals))
	if err != nil {
		return nativeRead{}, err
	}
	keyRec, gerr := enforceClientKeyGate(ctx, db, rt.conf, scan(argv).command, presented, servedBySocket)
	if gerr == nil {
		gerr = authorizeClientKey(ctx, db, rt, keyRec, catalogueLeafOf(internal))
	}
	if gerr != nil {
		_ = db.Close()
		return nativeRead{}, gerr
	}
	db.SetCaller(auditCallerOf(keyRec, peerUID))
	if keyRec != nil {
		db.SetCallerKey(core.KeyCaller{ID: keyRec.ID, Role: keyRec.Role}, rt.tr)
	}
	presentedHash := ""
	if presented := resolvePresentedClientKey(globals.clientKey, os.Getenv); keyRec == nil && presented != "" {
		presentedHash = core.HashClientKey(presented)
	}
	db.SetClaimant(presentedHash, rt.loc, rt.tr)
	conf, cerr := effectiveConf(ctx, db, rt)
	if cerr != nil {
		_ = db.Close()
		return nativeRead{}, cerr
	}
	rt.confWarnings = confWarningsInReach(rt.confWarnings, db.Reach())
	warnings := &warnSink{}
	if keyRec == nil {
		if warning := unappliedReachWarning(ctx, db, rt, presented); warning != "" {
			warnings.add(warning)
		}
	}
	return nativeRead{rt: rt, db: db, conf: conf, now: now, gateWarnings: warnings,
		claims: &approvalClaims{}, clientKey: keyRec}, nil
}

// nativeFailure is the failure a read answers when its database cannot be opened: the error's own refusal when it
// is one (a client key), a usage failure otherwise.
func nativeFailure(err error) core.Failure {
	var failure core.Failure
	if errors.As(err, &failure) {
		return failure
	}
	return &core.AppError{Code: "usage", Reason: err.Error()}
}
