// The native `preflight confirm` and `preflight cancel` (ported from `cmd_confirmer` and `cmd_annuler` of
// `assistant/services_preflight.py`). Cancel is whole. Confirm answers the calendar action; every other case is
// handed to Python, decided from the stored facts before anything is written or printed, so a check that is not
// ported yet is never skipped (the rule is `core.ConfirmsNatively`).
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// preflightConfirmDecl is the native `preflight confirm`.
func preflightConfirmDecl() verbDecl {
	return verbDecl{
		internal: "preflight confirmer", //nolint:misspell // internal command name, shared with Python
		decl: commandDecl{
			options: []optDecl{
				{flag: "--text", dest: "texte", kind: optText},                           //nolint:misspell // internal dest name
				{flag: "--file", dest: "fichier", kind: optText},                         //nolint:misspell // internal dest name
				{flag: "--remove", dest: "retirer", kind: optFlag},                       //nolint:misspell // internal dest name
				{flag: "--subject", dest: "objet", kind: optText},                        //nolint:misspell // internal dest name
				{flag: "--attach", dest: "joindre", kind: optAppendText},                 //nolint:misspell // internal dest name
				{flag: "--inline", dest: "inline", kind: optAppendText},                  //nolint:misspell // internal dest name
				{flag: "--seen", dest: "vu", kind: optText},                              //nolint:misspell // internal dest name
				{flag: "--despite-content", dest: "malgre_contenu", kind: optAppendText}, //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "reference", required: true}},
		},
		native: preflightConfirmVerb,
	}
}

// preflightCancelDecl is the native `preflight cancel`.
func preflightCancelDecl() verbDecl {
	return verbDecl{
		internal: "preflight annuler", //nolint:misspell // internal command name, shared with Python
		decl:     commandDecl{positionals: []posDecl{{name: "reference", required: true}}},
		native:   preflightCancelVerb,
	}
}

// isASCII reports whether a text holds ASCII only.
func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}

// preflightLookupFailure answers a pre-flight that could not be read. A reference with a character beyond ASCII may
// read as a number to Python (`\d` takes every digit), so Python answers it.
func preflightLookupFailure(native nativeRead, v *leafValues, internal, ref string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	if !errors.Is(err, store.ErrPreflightNotFound) {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if !isASCII(ref) {
		return handToPython(native, v, stdout, stderr)
	}
	reason := preflightNotFoundReason(native, ref)
	return failCode(native, internal, "preflight_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
}

// preflightConfirmVerb answers `preflight confirm` (`cmd_confirmer`).
func preflightConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	ref := v.pos(0)
	facts, err := native.db.PreflightFactsOf(ctx, ref)
	if err != nil {
		return preflightLookupFailure(native, v, internal, ref, err, wantJSON, stdout, stderr)
	}
	mode, modeOK := core.ParsePreflightMode(facts.Mode)
	stored, alerts, contextOK := core.ParseConfirmContext(facts.Context)
	var source messageSource
	var activeSystem string
	var reactionNative bool
	if facts.Action == core.PreflightActionMessage || facts.Action == core.PreflightActionReaction || facts.Action == core.PreflightActionMail {
		if source, err = resolveMessageSource(ctx, native, facts); err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	if facts.Action == core.PreflightActionReaction {
		if activeSystem, reactionNative, err = resolveReactionSource(ctx, native); err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	if !core.ConfirmsNatively(core.ConfirmFacts{Action: facts.Action, MailOperation: facts.MailOperation,
		ChannelType: facts.ChannelType, ChannelRef: source.Channel.Ref, Text: v.text("texte"), Seen: v.text("vu"),
		FilePath: v.text("fichier"), Readable: modeOK && contextOK, SourceNative: source.Native,
		MailSourceNative: source.MailNative, ReactionNative: reactionNative}) {
		return handToPython(native, v, stdout, stderr)
	}
	mandate, err := native.db.ActiveCommitmentMandate(ctx, mode.CommitmentMandateID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if facts.Action == core.PreflightActionMessage || facts.Action == core.PreflightActionReaction || facts.Action == core.PreflightActionMail {
		run := messageRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
			facts: facts, mode: mode, context: stored, alerts: alerts, source: source, activeSystem: activeSystem, mandate: mandate}
		return run.confirm()
	}
	data, err := calendarConfirmation(native, facts, mode, stored, alerts, mandate,
		func() (string, error) { return readConfirmText(v, native.rt.tr) }, v.text("vu"), v.all("malgre_contenu"))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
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
	confirmation := core.PreflightConfirmation{Reference: reference, State: facts.State, ExpiresAt: facts.ExpiresAt,
		Action: facts.Action, Commitment: facts.Commitment, Send: mode.Send, CommitmentMandate: mandate,
		Alerts: alerts, Now: now}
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
	ref := v.pos(0)
	facts, err := native.db.PreflightFactsOf(ctx, ref)
	if err != nil {
		return preflightLookupFailure(native, v, internal, ref, err, wantJSON, stdout, stderr)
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
