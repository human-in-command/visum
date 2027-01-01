package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// The failure is returned, not written, so that `health --notify` can answer a database it could not read (#765).
// The role and the reach of a client key are checked against internal.
func openNativeOn(rt runtimeConfig, internal string, argv []string, globals globalOpts,
	open func(context.Context, string) (*store.DB, error)) (nativeRead, error) {
	now := time.Now()
	ctx := context.Background()
	servedBySocket, peerUID := servedIdentity(os.Getenv)
	presented := resolvePresentedClientKey(globals.clientKey, os.Getenv)
	if err := refuseOutsideConsole(rt, catalogueLeafOf(internal), presented, servedBySocket); err != nil {
		return nativeRead{}, err
	}
	dbPath, err := resolveDBPath(rt.conf, globals, rt.tr)
	if err != nil {
		return nativeRead{}, err
	}
	db, err := open(ctx, dbPath)
	if err != nil {
		return nativeRead{}, err
	}
	keyRec, gerr := enforceClientKeyGate(ctx, db, rt.conf, scan(argv).command, presented, servedBySocket, rt.tr)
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
		if err := adviseClientKey(ctx, db, rt.tr, keyRec); err != nil {
			_ = db.Close()
			return nativeRead{}, err
		}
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
		clientKey: keyRec}, nil
}

func nativeFailure(err error) core.Failure {
	var failure core.Failure
	if errors.As(err, &failure) {
		return failure
	}
	return &core.AppError{Code: "usage", Reason: err.Error()}
}
