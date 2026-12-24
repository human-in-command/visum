// The one path of automatic and manual marks (visum#843): reserved, authorized, written once.
// A certain failure is kept as failed, a possible write as uncertain; neither is replayed.

package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type markWriter struct {
	native nativeRead
	warn   func(string)
}

type markRequest struct {
	mail       store.MarkMail
	kind       core.MarkKind
	origin     string
	approvalID int64
	approval   string
	remove     bool
}

// Released: nothing left and nothing was recorded. Failure is nil when the connector answered.
type markResult struct {
	id       int64
	state    core.MarkState
	already  bool
	released bool
	failure  error
}

// An error leaves nothing reserved.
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

func (w markWriter) keepApproval(approvalID int64, failure error) {
	if failure == nil || core.WriteMayHaveLeft(failure) {
		w.native.db.KeepApproval(approvalID)
	}
}

// The error is Visum's own failure; a failure of the provider is in the result.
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
	w.keepApproval(request.approvalID, failure)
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
