// The self-notes line passes the gate and is reserved before it is written, once. A certain failure releases it;
// an uncertain one keeps it, with an uncertain journal line.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// Journal kind: Microsoft 365 keeps teams-chat, any other connector writes <connector>-chat.

// clock is read at each line (a long collection writes several); nil reads the system clock.
type notesWriter struct {
	native nativeRead
	warn   func(string)
	clock  func() time.Time
}

func (n notesWriter) now() time.Time {
	if n.clock != nil {
		return n.clock()
	}
	return time.Now()
}

var _ core.NotesSender = notesWriter{}

// A refusal by the connector: nothing left.
type notesHTTPFailure struct{ reason string }

func (e notesHTTPFailure) Error() string { return e.reason }

func (n notesWriter) SendNotes(ctx context.Context, text, nature string) (core.NotesResult, error) {
	tr := n.native.rt.tr
	mode, modeErr := core.ConfiguredNotificationMode(n.native.conf, tr)
	if reason := core.NotesLineBlocked(mode, modeErr, n.native.conf.Opt(core.CollectSection, core.KeyNotesChats), tr); reason != "" {
		return core.NotesResult{Reason: reason}, nil
	}
	if mode == "bridge" {
		return core.NotesResult{}, &core.AppError{Code: "config_invalide", Reason: "self-notes notification is only " +
			"available when [notification] mode is notes or command (not bridge)"}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return core.NotesResult{Reason: tr.T("msg.notification.empty")}, nil
	}
	ref, err := core.NotesChatRef(n.native.conf.Opt(core.CollectSection, core.KeyNotesChats), tr)
	if err != nil {
		return core.NotesResult{Reason: err.Error()}, nil //nolint:nilerr // a configuration answer is a line not sent, never an error
	}
	target, found, err := n.target(ctx, ref)
	if err != nil {
		// A configuration answer is a line not sent, never an error after a send has gone out.
		var appErr *core.AppError
		if errors.As(err, &appErr) {
			return core.NotesResult{Reason: appErr.Reason}, nil
		}
		return core.NotesResult{}, err
	}
	if !found {
		return core.NotesResult{Reason: tr.T("msg.notification.notes_chat_unknown", core.StringParam("ref", ref))}, nil
	}
	if err := requireLevel(n.native, target.account, target.channel.System, core.PartChat, core.LevelSend); err != nil {
		// A line above the chosen level is a line not sent, never a failure of the pass or of the wake-up.
		return core.NotesResult{Reason: err.Error()}, nil //nolint:nilerr // told as the reason of a line not sent
	}
	native, err := notesSystemNative(ctx, n.native, target.channel.System)
	if err != nil {
		return core.NotesResult{}, err
	}
	if !native {
		if _, err := openTrialConnector(ctx, n.native, target.channel.System, nil); err != nil {
			return core.NotesResult{}, err
		}
		return core.NotesResult{Reason: tr.T("msg.notification.not_sent",
			core.StringParam("erreur", capabilityMissingError(tr, target.channel.System, "").Error()))}, nil
	}
	reason, held, err := n.gate(ctx, target.channel.ID)
	if err != nil || reason != "" {
		return core.NotesResult{Reason: reason}, err
	}
	kind := core.SendJournalKind(target.channel.System, core.TargetChat, false)
	return n.write(ctx, notesLine{channel: target.channel, account: target.account, ref: ref, mode: mode,
		nature: nature, text: core.NotificationTextWithHeld(text, held, tr), kind: kind})
}

// Why the line is held ("" when it may go), and the wake-ups still held back, which the line announces.
func (n notesWriter) gate(ctx context.Context, channelID int64) (string, int, error) {
	tr := n.native.rt.tr
	suspended, err := n.native.db.AutoSuspended(ctx)
	if err != nil {
		return "", 0, err
	}
	sent, held, err := n.native.db.NotesLoad(ctx, channelID, core.ToUTCISO(n.now().Add(-time.Hour)))
	if err != nil {
		return "", 0, err
	}
	raw, present := n.native.conf.Value("notification", core.KeyHourlyCap)
	limit, err := core.NotificationHourlyCap(raw, present, tr)
	if err != nil {
		return "", 0, err
	}
	decision := core.DecideNotification(suspended, sent, limit, tr)
	if !decision.Send {
		return decision.Reason, held, nil
	}
	return "", held, nil
}

type notesLine struct {
	channel store.NotesChannel
	account *core.Compte // nil when the channel has none
	ref     string
	mode    string
	nature  string
	text    string
	kind    string
}

func (n notesWriter) write(ctx context.Context, line notesLine) (core.NotesResult, error) {
	tr := n.native.rt.tr
	wire, err := n.connector(line.channel.System, line.account)
	if err != nil {
		return core.NotesResult{}, err
	}
	body, html := core.NotesLineBody(wire.plain, line.text)
	if wire.plain {
		if refusals := core.PlainSizeRefusals(body, wire.limit, tr); len(refusals) > 0 {
			return core.NotesResult{Reason: refusals[0].Reason}, nil
		}
	}
	modeJSON, err := core.PythonJSON(core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "envoi", Value: core.StringValue(core.SendAuto)},
		core.Field{Key: "marque", Value: core.StringValue(core.MarkMarquee)},
		core.Field{Key: "notification", Value: core.StringValue(line.mode)})))
	if err != nil {
		return core.NotesResult{}, err
	}
	at := n.now()
	now := core.ToUTCISO(at)
	expires := core.PreflightExpiry(at, core.PreflightDurationMinutes)
	marked := core.ApplyMark(line.text, core.MarkMarquee, nil)
	reserved, err := n.native.db.ReserveNotes(ctx, store.NotesReservation{Channel: line.channel, Text: line.text,
		MarkedText: marked, Subject: tr.T("msg.notification.subject", core.StringParam("nature", line.nature)),
		ModeJSON: modeJSON, ExpiresAt: expires, Now: now, Translator: tr})
	if err != nil {
		return core.NotesResult{}, err
	}
	authorization, err := core.AuthorizeWrite(&core.SealedPreflight{ID: reserved.PreflightID,
		State: core.PreflightStateConfirmed, ExpiresAt: expires, Action: core.PreflightActionMessage},
		core.AuthorizedWrite{Subject: line.channel.System, Action: core.PreflightActionMessage, TargetRef: line.ref},
		now, tr)
	var receipt core.WriteReceipt
	if err == nil {
		receipt, err = wire.writer.SendChat(ctx, authorization, core.ChatMessageWrite{ChatRef: line.ref,
			Body: body, HTML: html})
	}
	if err == nil && receipt.Status >= 300 {
		err = notesHTTPFailure{tr.T("msg.notification.http_error", core.StringParam("systeme", wire.label),
			core.IntParam("http", int64(receipt.Status)))}
	}
	target := cmp.Or(line.channel.Title, line.ref)
	approval := "notification " + line.nature + " (code) ; " + core.PreflightReference(reserved.PreflightID)
	if err != nil {
		return n.failed(ctx, reserved, err, notesTrace{at: now, target: target, approval: approval, marked: marked,
			kind: line.kind})
	}
	n.journal(now, demoJournalKind(line.channel.System, line.kind), target, approval, marked)
	if err := n.native.db.RecordNotes(ctx, reserved.SendID, line.channel.System, receipt.MessageRef,
		receipt.Status); err != nil {
		return core.NotesResult{}, err
	}
	return core.NotesResult{OK: true, SendID: reserved.SendID, MessageID: receipt.MessageRef}, nil
}

type notesTrace struct {
	at, target, approval, marked, kind string
}

// Released only when nothing left; otherwise kept, with an uncertain journal line.
func (n notesWriter) failed(ctx context.Context, reserved store.NotesReserved, cause error,
	trace notesTrace) (core.NotesResult, error) {
	tr := n.native.rt.tr
	var refused notesHTTPFailure
	if errors.As(cause, &refused) || !core.WriteMayHaveLeft(cause) {
		if err := n.native.db.CancelNotes(ctx, reserved); err != nil {
			return core.NotesResult{}, err
		}
		return core.NotesResult{Reason: tr.T("msg.notification.not_sent", core.StringParam("erreur", cause.Error()))},
			nil
	}
	n.journal(trace.at, trace.kind+core.SendJournalUncertainSuffix, trace.target, trace.approval, trace.marked)
	return core.NotesResult{SendID: reserved.SendID, Reason: tr.T("msg.notification.uncertain",
		core.IntParam("envoi", reserved.SendID), core.StringParam("erreur", cause.Error()))}, nil
}

type notesWire struct {
	writer core.ConnectorWrite
	label  string
	plain  bool
	limit  int
}

func (n notesWriter) connector(system string, account *core.Compte) (notesWire, error) {
	tr := n.native.rt.tr
	if system == demo.Name {
		return notesWire{writer: demo.NewWrites(tr), label: demo.Name}, nil
	}
	read, err := openNamedConnector(n.native, system, account)
	if err != nil {
		return notesWire{}, err
	}
	writer, ok := read.(core.ConnectorWrite)
	if !ok {
		return notesWire{}, errors.New("notes: the active connector " + system + " writes nothing natively")
	}
	caps := read.Capabilities()
	return notesWire{writer: writer, label: cmp.Or(caps.Label, system), plain: caps.PlainTextOnly,
		limit: caps.MaxTextRunes}, nil
}

// A journal that cannot be written is only a warning.
func (n notesWriter) journal(at, kind, target, approval, text string) {
	if _, warning := appendWriteJournal(n.native, at, kind, target, approval, text); warning != "" && n.warn != nil {
		n.warn(warning)
	}
}
