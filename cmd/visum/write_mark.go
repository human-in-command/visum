// The write of a mark in the owner's mailbox (visum#843): the one path of the marks the collection sets by itself and of
// `message mark`. A mark is reserved, authorized (action `mark`), written once through the connector of the mail's
// account, then settled: a certain failure is kept as failed, a write that may have left as uncertain, and neither is
// replayed.

package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// markWriter writes marks. warn receives the warnings of the write journal.
type markWriter struct {
	native nativeRead
	warn   func(string)
}

// markRequest is one mark to set, or to remove.
type markRequest struct {
	mail       store.MarkMail
	kind       core.MarkKind
	origin     string
	approvalID int64
	approval   string // as the write journal names it
	remove     bool
}

// markResult is what became of a mark. Failure is the connector's, nil when it answered. Released says nothing left and
// nothing was recorded: the mail stays as it was.
type markResult struct {
	id       int64
	state    core.MarkState
	already  bool
	released bool
	failure  error
}

// connector is the marking port of the mail's account; an error leaves nothing reserved.
func (w markWriter) connector(ctx context.Context, mail store.MarkMail) (core.ConnectorMarks, error) {
	spaces, err := core.ReadSpaces(w.native.conf)
	if err != nil {
		return nil, &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	var account *core.Compte
	if mail.AccountID != nil {
		byID, err := notesWriter{native: w.native}.accountsByID(ctx, spaces.Accounts)
		if err != nil {
			return nil, err
		}
		if found, ok := byID[*mail.AccountID]; ok {
			account = &found
		}
	}
	// A key with a reach (#721) goes to the source only through an account it holds.
	if !w.native.db.Reach().HoldsSource(account) {
		return nil, core.OutsideReachError("the mail belongs to no account in the reach of the client key: it cannot be marked")
	}
	if err := requireLevel(w.native, account, mail.Connector, core.PartMail, core.LevelDraft); err != nil {
		return nil, err
	}
	read, err := openNamedConnector(w.native, mail.Connector, account)
	if err != nil {
		return nil, err
	}
	marks, ok := read.(core.ConnectorMarks)
	if !ok {
		return nil, core.CapabilityMissingError(mail.Connector, "marks", w.native.rt.tr)
	}
	return marks, nil
}

// write reserves, writes and settles one mark. The error is a failure of Visum's own (connector not opened, database):
// the failure of the provider is in the result.
func (w markWriter) write(ctx context.Context, request markRequest, at string) (markResult, error) {
	tr := w.native.rt.tr
	port, err := w.connector(ctx, request.mail)
	if err != nil {
		return markResult{}, err
	}
	id, err := w.native.db.ReserveMark(ctx, store.MarkReservation{MessageID: request.mail.ID, Kind: request.kind,
		Origin: request.origin, From: request.mail.Record, ApprovalID: request.approvalID, Now: at})
	if err != nil {
		return markResult{}, err
	}
	out := markResult{id: id}
	authorization, err := core.AuthorizeMark(id, request.mail.Connector, request.mail.Ref, tr)
	if err != nil {
		return out, errors.Join(err, w.native.db.ReleaseMark(ctx, id, request.mail.Record))
	}
	receipt, failure := port.SetMark(ctx, authorization, core.MarkWrite{MessageRef: request.mail.Ref,
		Kind: request.kind, Clear: request.remove})
	out.failure, out.already = failure, receipt.Already
	out.state, out.released = core.MarkOutcome(failure, receipt.Already)
	if request.remove {
		out.state = core.MarkRemoved
		if failure != nil { // still set, unless the removal may have left
			out.state, out.released = core.MarkSet, false
			if core.WriteMayHaveLeft(failure) {
				out.state = core.MarkUncertain
			}
		}
	}
	if out.released {
		return out, w.native.db.ReleaseMark(ctx, id, request.mail.Record)
	}
	uncertain := out.state == core.MarkUncertain
	if uncertain || failure == nil && !receipt.Already {
		kind := demoJournalKind(request.mail.Connector, core.MarkJournalKind(request.mail.Connector, uncertain))
		target := "message #" + strconv.FormatInt(request.mail.ID, 10)
		approval := request.approval + " ; " + core.MarkRefPrefix + strconv.FormatInt(id, 10)
		if _, warning := appendWriteJournal(w.native, at, kind, target, approval, ""); warning != "" && w.warn != nil {
			w.warn(warning)
		}
	}
	detail := ""
	if failure != nil {
		detail = core.TruncateRunesPrefix(failure.Error(), 200)
	}
	return out, w.native.db.SettleMark(ctx, id, out.state, detail)
}
