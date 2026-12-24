// The line the code writes on its own in the owner's self-notes chat (ported from `ecrire_notes` of
// `assistant/notification.py`): the native core.NotesSender of the report of an automatic send and of the wake-up of
// the collection. The gate holds the line when the automatic sends are suspended or the hourly cap is reached; a line
// that passes gets a pre-flight the code confirms itself, is reserved, then written through the active connector,
// marked, once. A certain failure releases it; an uncertain one keeps it with an uncertain journal line.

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

// The journal kind of a line in the notes chat is computed by the core from the connector of the
// channel's account: Microsoft 365 keeps teams-chat, any other connector writes <connector>-chat.

// notesWriter is the native self-notes channel. warn receives the warnings of the write journal. clock is the current
// instant, read at each line (`ctx.maintenant()`): a long collection writes several; nil reads the system clock.
type notesWriter struct {
	native nativeRead
	warn   func(string)
	clock  func() time.Time
}

// now is the instant of the line being written.
func (n notesWriter) now() time.Time {
	if n.clock != nil {
		return n.clock()
	}
	return time.Now()
}

var _ core.NotesSender = notesWriter{}

// notesHTTPFailure is an answer of the connector that refused the line: nothing left (`echec_certain` of an
// ErreurExterne).
type notesHTTPFailure struct{ reason string }

func (e notesHTTPFailure) Error() string { return e.reason }

// SendNotes writes one marked line in the notes chat (`ecrire_notes`). A line held or refused answers why; a broken
// configuration is an error.
func (n notesWriter) SendNotes(ctx context.Context, text, nature string) (core.NotesResult, error) {
	tr := n.native.rt.tr
	mode, modeErr := core.ConfiguredNotificationMode(n.native.conf, tr)
	if reason := core.NotesLineBlocked(mode, modeErr, n.native.conf.Opt("collecte", "chats_notes"), tr); reason != "" {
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
	ref, err := core.NotesChatRef(n.native.conf.Opt("collecte", "chats_notes"), tr)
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

// gate is the decision of the notes chat (`decider`): why the line is held, "" when it may go, and the wake-ups
// still held back, which the line announces.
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
	raw, present := n.native.conf.Value("notification", "plafond_heure")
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

// notesLine is one line to write in the notes chat.
type notesLine struct {
	channel store.NotesChannel
	account *core.Compte // the account of the channel, nil when it has none
	ref     string
	mode    string
	nature  string
	text    string
	kind    string // the journal kind of the connector the line goes through
}

// write reserves the line, writes it through the active connector, then settles the reservation by the outcome.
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

// notesTrace is what the write journal says of a line: its instant, its conversation, its origin and its text.
type notesTrace struct {
	at, target, approval, marked, kind string
}

// failed settles a line that did not go through: released and cancelled when nothing left, kept with an uncertain
// journal line otherwise.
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

// notesWire is what a notes line needs from the connector that carries it: the write port, its label, and whether it
// takes plain text only, with its length limit.
type notesWire struct {
	writer core.ConnectorWrite
	label  string
	plain  bool
	limit  int
}

// connector is the write port of a notes channel's connector, read from the account of the channel: the simulated writes
// of a trial database, or the connector's own.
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

// journal appends one line to the write journal, dated at the instant given; a journal that cannot be written is a
// warning.
func (n notesWriter) journal(at, kind, target, approval, text string) {
	if _, warning := appendWriteJournal(n.native, at, kind, target, approval, text); warning != "" && n.warn != nil {
		n.warn(warning)
	}
}
