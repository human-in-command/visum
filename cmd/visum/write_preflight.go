// The native `preflight confirm` and `preflight cancel` (ported from `cmd_confirmer` and `cmd_annuler` of
// `assistant/services_preflight.py`). All actions (calendar, chat message, reaction, mail) are answered natively.
package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// preflightConfirmDecl is the native `preflight confirm`.
func preflightConfirmDecl() verbDecl {
	return verbDecl{
		internal: "preflight confirmer", //nolint:misspell // internal command name, shared with Python
		decl: commandDecl{
			options: []optDecl{
				{flag: "--text", dest: "texte", kind: optText, help: "arg.preflight confirmer.texte"},                                                     //nolint:misspell // internal dest name
				{flag: "--file", dest: "fichier", kind: optText, help: "arg.fichier"},                                                                     //nolint:misspell // internal dest name
				{flag: "--remove", dest: "retirer", kind: optFlag, help: "arg.preflight confirmer.retirer"},                                               //nolint:misspell // internal dest name
				{flag: "--subject", dest: "objet", kind: optText, help: "arg.preflight confirmer.objet"},                                                  //nolint:misspell // internal dest name
				{flag: "--attach", dest: "joindre", kind: optAppendText, help: "arg.preflight confirmer.joindre"},                                         //nolint:misspell // internal dest name
				{flag: "--inline", dest: "inline", kind: optAppendText, help: "arg.preflight confirmer.inline", metavar: "NAME=PATH"},                     //nolint:misspell // internal dest name
				{flag: "--seen", dest: "vu", kind: optText, help: "arg.vu"},                                                                               //nolint:misspell // internal dest name
				{flag: "--despite-content", dest: "malgre_contenu", kind: optAppendText, help: "arg.preflight confirmer.malgre-contenu", metavar: "CODE"}, //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "reference", required: true, help: "arg.preflight confirm.reference"}},
		},
		native: preflightConfirmVerb,
	}
}

// preflightCancelDecl is the native `preflight cancel`.
func preflightCancelDecl() verbDecl {
	return verbDecl{
		internal: "preflight annuler", //nolint:misspell // internal command name, shared with Python
		decl:     commandDecl{positionals: []posDecl{{name: "reference", required: true, help: "arg.preflight cancel.reference"}}},
		native:   preflightCancelVerb,
	}
}

// lookupPreflightFacts reads a pre-flight by reference, accepting any Unicode decimal digits like Python `\d` and
// answering unreadable or missing references with `preflight_introuvable` (exit 5).
func lookupPreflightFacts(ctx context.Context, native nativeRead, internal, ref string, wantJSON bool,
	stdout, stderr io.Writer) (store.PreflightFacts, int, bool) {
	reference, readable := core.CalendarPreflightReference(ref)
	err := store.ErrPreflightNotFound
	var facts store.PreflightFacts
	if readable {
		facts, err = native.db.PreflightFactsOf(ctx, reference)
	}
	if err == nil {
		return facts, 0, true
	}
	if !errors.Is(err, store.ErrPreflightNotFound) {
		return store.PreflightFacts{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	reason := preflightNotFoundReason(native, ref)
	return store.PreflightFacts{}, failCode(native, internal, "preflight_introuvable", reason, wantJSON, stdout, stderr), false //nolint:misspell // internal error code
}

func unconfirmablePreflight(native nativeRead, internal string, id int64, wantJSON bool, stdout, stderr io.Writer) int {
	return failUsage(native, internal, "the stored pre-flight "+core.FormatPreflightReference(id)+
		" cannot be confirmed as it is: nothing was written", wantJSON, stdout, stderr)
}

func isStorableArg(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func isValidConfirmShape(facts store.PreflightFacts, source messageSource) bool {
	switch facts.Action {
	case core.PreflightActionAgenda:
		return facts.MailOperation == "" &&
			!slices.Contains([]string{core.ChannelTypeChat1a1, core.ChannelTypeGroupChat, core.ChannelMail}, facts.ChannelType)
	case core.PreflightActionMessage:
		return facts.MailOperation == "" && (facts.ChannelType == "" ||
			slices.Contains([]string{core.ChannelTypeChat1a1, core.ChannelTypeGroupChat, core.ChannelNotes, core.ChannelTypeTeam}, facts.ChannelType))
	case core.PreflightActionReaction:
		return facts.MailOperation == ""
	case core.PreflightActionMail:
		return source.Channel.Ref == core.NewMailChannelRef || facts.ChannelType == "" || facts.ChannelType == core.ChannelMail
	default:
		return false
	}
}

// preflightConfirmVerb answers `preflight confirm` (`cmd_confirmer`).
func preflightConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	facts, code, ok := lookupPreflightFacts(ctx, native, internal, v.pos(0), wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	// the message may have been claimed by another since this pre-flight was opened
	if facts.MessageID != nil {
		if err := requireUnclaimed(ctx, native, v, *facts.MessageID); err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
	}
	mode, modeOK := core.ParsePreflightMode(facts.Mode)
	stored, alerts, contextOK := core.ParseConfirmContext(facts.Context)
	if !modeOK || !contextOK {
		return unconfirmablePreflight(native, internal, facts.ID, wantJSON, stdout, stderr)
	}
	if !isStorableArg(v.text("texte")) || !isStorableArg(v.text("vu")) { //nolint:misspell // internal dest names
		return failUsage(native, internal, "invalid UTF-8 in argument", wantJSON, stdout, stderr)
	}
	if code, done := useBoundText(native, v, internal, facts, stored, wantJSON, stdout, stderr); done {
		return code
	}
	var source messageSource
	var route reactionRoute
	var err error
	if facts.Action == core.PreflightActionMessage || facts.Action == core.PreflightActionReaction || facts.Action == core.PreflightActionMail {
		if source, err = resolveMessageSource(ctx, native, facts); err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		if source.ConfigErr != nil {
			return writeAppFailure(native, internal, source.ConfigErr, wantJSON, stdout, stderr)
		}
	}
	if facts.Action == core.PreflightActionReaction {
		if route, err = resolveReactionRoute(ctx, native, source.Channel.System, source.Channel.AccountID); err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		if err := checkSpacesReadable(ctx, native); err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
	}
	if !isValidConfirmShape(facts, source) {
		return unconfirmablePreflight(native, internal, facts.ID, wantJSON, stdout, stderr)
	}
	mandate, err := native.db.ActiveCommitmentMandate(ctx, mode.CommitmentMandateID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if facts.Action == core.PreflightActionMessage || facts.Action == core.PreflightActionReaction || facts.Action == core.PreflightActionMail {
		run := messageRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
			facts: facts, mode: mode, context: stored, alerts: alerts, source: source, reaction: route, mandate: mandate}
		return run.confirm()
	}
	data, err := calendarConfirmation(native, facts, mode, stored, alerts, mandate,
		func() (string, error) { return readConfirmText(v, native.rt.tr) }, v.text("vu"), v.all("malgre_contenu"))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// useBoundText gives the confirmation of a pre-flight opened on a proposal the text it bound: as the text of the call
// when none is given, and else the only one accepted. A pre-flight that is over is left to its own refusal.
func useBoundText(native nativeRead, v *leafValues, internal string, facts store.PreflightFacts,
	stored core.OrderedObject, wantJSON bool, stdout, stderr io.Writer) (int, bool) {
	bound, ok := core.BoundProposalOf(stored)
	state := core.PreflightStateAt(facts.State, facts.ExpiresAt, nowISO(native))
	if !ok || (state != core.PreflightStateOpen && state != core.PreflightStateConfirmed) {
		return 0, false
	}
	text := bound.Text
	if v.has("texte") || v.text("fichier") != "" { //nolint:misspell // internal dest names
		given, err := readConfirmText(v, native.rt.tr)
		if err == nil {
			err = core.BoundTextRefusal(bound.Text, given, native.rt.tr)
		}
		if err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
		}
		text = given               // a file is read once: what was compared is what is sealed
		delete(v.texts, "fichier") //nolint:misspell // internal dest name
	}
	if v.texts == nil {
		v.texts = map[string][]string{}
	}
	v.texts["texte"] = []string{text} //nolint:misspell // internal dest name
	return 0, false
}

func checkSpacesReadable(ctx context.Context, native nativeRead) error {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil || trial == "1" || native.conf == nil {
		return err
	}
	if _, err := core.ReadSpaces(native.conf); err != nil {
		return &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	return nil
}

func activeConnectorName(ctx context.Context, native nativeRead) (string, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return "", err
	}
	if trial == "1" {
		return demo.Name, nil
	}
	return activeSystemOf(native.conf), nil
}

// staticPlainTextCapabilities are the declared limits of a plain-text connector, for when it cannot open because its
// settings are missing; they come from core.ConnectorCatalog.
func staticPlainTextCapabilities(provider string) (core.ConnectorCapabilities, bool) {
	d, known := core.ConnectorDescriptorOf(provider)
	if !known || !d.PlainText {
		return core.ConnectorCapabilities{}, false
	}
	return core.ConnectorCapabilities{Source: d.Name, Label: d.Label, PlainTextOnly: true, MaxTextRunes: d.MaxTextRunes}, true
}

func isAuthConnectorFailure(err error) bool {
	var ce *core.ConnectorError
	return errors.As(err, &ce) && ce.Code == core.CodeAuthRequired
}

func isSourceUnavailableAppError(err *core.AppError) bool {
	return err.Code == "compte_inconnu" || err.Code == core.CodeExternal || err.Code == core.CodeUnsupportedCapability
}

func rereadOpenFailureText(err error) string {
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		return core.RereadFailureDetail(ce.Reason)
	}
	var ae *core.AppError
	if errors.As(err, &ae) {
		if isSourceUnavailableAppError(ae) {
			return core.RereadFailureDetail(ae.Reason)
		}
		return "ErreurUsage"
	}
	return "Exception"
}

func openWithFallback(native nativeRead, provider, activeSys string, account *core.Compte) (
	conn core.ConnectorRead, caps core.ConnectorCapabilities, warnErr, fatalErr error) {
	target := cmpOr(provider, activeSys)
	conn, err := openNamedConnector(native, target, account)
	if err == nil {
		return conn, conn.Capabilities(), nil, nil
	}
	// the fallback names no account: a key with a reach has none to fall back to, and keeps the failure (#794)
	if provider != "" && provider != activeSys && native.db.Reach() == nil {
		var ae *core.AppError
		if errors.As(err, &ae) && ae.Code == core.CodeConfigInvalid {
			fb, fbErr := openNamedConnector(native, activeSys, nil)
			if fbErr == nil {
				return fb, fb.Capabilities(), err, nil
			}
			if staticCaps, ok := staticPlainTextCapabilities(activeSys); ok && isAuthConnectorFailure(fbErr) {
				return nil, staticCaps, err, nil
			}
			return nil, core.ConnectorCapabilities{}, nil, fbErr
		}
	}
	if staticCaps, ok := staticPlainTextCapabilities(target); ok && isAuthConnectorFailure(err) {
		return nil, staticCaps, err, nil
	}
	return nil, core.ConnectorCapabilities{}, nil, err
}

func (r *messageRun) openConfirmConnector(ctx context.Context) (core.ConnectorRead, core.ConnectorCapabilities, int, bool) {
	if !r.needsChannelConnector() {
		return nil, core.ConnectorCapabilities{}, 0, false
	}
	activeSys, err := activeConnectorName(ctx, r.native)
	if err != nil {
		return nil, core.ConnectorCapabilities{}, r.failStore(err), true
	}
	// refused here, or the reread of the conversation would be skipped with a mere warning (#794)
	if err := requireRoutedAccount(ctx, r.native, r.source.Account); err != nil {
		return nil, core.ConnectorCapabilities{}, r.fail(err), true
	}
	if r.facts.Action == core.PreflightActionMail || r.facts.Action == core.PreflightActionReaction {
		if r.source.ChooseErr != nil {
			r.connectorOpenErr = r.source.ChooseErr
			return nil, core.ConnectorCapabilities{}, 0, false
		}
		conn, openErr := openNamedConnector(r.native, cmpOr(r.source.Provider, activeSys), r.source.Account)
		if openErr != nil {
			r.connectorOpenErr = openErr
			return nil, core.ConnectorCapabilities{}, 0, false
		}
		return conn, conn.Capabilities(), 0, false
	}
	if r.source.ChooseErr != nil && slices.Contains(plainTextConnectors, r.source.Provider) {
		return nil, core.ConnectorCapabilities{}, r.fail(r.source.ChooseErr), true
	}
	conn, caps, warnErr, fatalErr := openWithFallback(r.native, r.source.Provider, activeSys, r.source.Account)
	if fatalErr != nil {
		return nil, core.ConnectorCapabilities{}, r.fail(fatalErr), true
	}
	if warnErr != nil {
		r.connectorOpenErr = warnErr
	} else if r.source.ChooseErr != nil {
		r.connectorOpenErr = r.source.ChooseErr
	}
	return conn, caps, 0, false
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// confirmationOf is a stored pre-flight as its confirmation is judged.
func confirmationOf(facts store.PreflightFacts, mode core.PreflightModeFacts, mandate bool,
	alerts []core.PreflightAlert, now string) core.PreflightConfirmation {
	return core.PreflightConfirmation{Reference: core.FormatPreflightReference(facts.ID), State: facts.State,
		ExpiresAt: facts.ExpiresAt, Action: facts.Action, Commitment: facts.Commitment, Send: mode.Send,
		MailOperation: facts.MailOperation, CommitmentMandate: mandate, Alerts: alerts, Now: now}
}

// calendarConfirmation binds the text of a calendar pre-flight (the calendar half of `cmd_confirmer`) and answers
// the data of the confirmation, or the error that refused it. The text is read once the pre-flight is known to be
// usable, so that a pre-flight that is over is refused before its text is looked at.
func calendarConfirmation(native nativeRead, facts store.PreflightFacts, mode core.PreflightModeFacts,
	stored core.OrderedObject, alerts []core.PreflightAlert, mandate bool, readText func() (string, error),
	seen string, overrides []string) (core.Value, error) {
	ctx := context.Background()
	now := nowISO(native)
	tr := native.rt.tr
	reference := core.FormatPreflightReference(facts.ID)
	confirmation := confirmationOf(facts, mode, mandate, alerts, now)
	if refusals := core.EvaluatePreflightConfirmation(confirmation, tr); len(refusals) > 0 {
		return core.Value{}, core.NewRefusals(refusals...)
	}
	agendaText, err := readText()
	if err != nil {
		return core.Value{}, err
	}
	bound, err := core.ConfirmAgenda(core.AgendaConfirmation{
		PreflightConfirmation: confirmation, Text: agendaText, Overrides: overrides,
	}, tr)
	if err != nil {
		return core.Value{}, err
	}
	stored = core.WithSeenByAgent(stored, seen)
	contextJSON, err := core.PythonJSON(core.ObjectValue(stored))
	if err != nil {
		return core.Value{}, err
	}
	done, err := native.db.BindPreflight(ctx, store.PreflightBinding{ID: facts.ID, Text: bound.Text, Seal: bound.Seal,
		Now: now, Context: contextJSON})
	if err != nil {
		return core.Value{}, err
	}
	if !done {
		return core.Value{}, core.PreflightAlreadyConsumed(tr)
	}
	return objectOf(
		fld("reference", core.StringValue(reference)),
		fld("etat", core.StringValue(core.PreflightStateConfirmed)),                  //nolint:misspell // internal key, translated at the boundary
		fld("expire_paris", core.StringValue(localInstant(facts.ExpiresAt, native))), //nolint:misspell // internal key, translated at the boundary
		fld("texte_sha256", core.StringValue(bound.Seal)),                            //nolint:misspell // internal key, translated at the boundary
		fld("taille", core.IntValue(int64(bound.Size))),                              //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(facts.Action)),
		fld("suite", core.StringValue(core.ConfirmedNext(reference, tr))), //nolint:misspell // internal key, translated at the boundary
	), nil
}

// localInstant is a stored UTC instant in the local time of the call (`p`); an instant that does not read is shown as stored.
func localInstant(iso string, native nativeRead) string {
	parsed, err := core.ParseUTC(iso)
	if err != nil {
		return iso
	}
	return core.LocalISO(parsed, native.rt.loc)
}

// preflightCancelVerb answers `preflight cancel` (`cmd_annuler`).
func preflightCancelVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	facts, code, ok := lookupPreflightFacts(ctx, native, internal, v.pos(0), wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	reference := core.FormatPreflightReference(facts.ID)
	done, err := native.db.CancelPreflight(ctx, facts.ID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if !done {
		state := core.EffectivePreflightState(facts.State, facts.ExpiresAt, nowISO(native))
		return writeAppFailure(native, internal, core.CancelConflict(reference, state, native.rt.tr), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("reference", core.StringValue(reference)),
		fld("etat", core.StringValue(core.PreflightStateCancelled)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
