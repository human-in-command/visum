// The native learning signal write commands (ported from `assistant/services_apprentissage.py`):
// `learning ignore`, `learning postpone`, and `learning reset`. Pure validation lives in
// internal/core; SQL upsert/delete lives in internal/store.
package main

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func learningIgnoreDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "key", required: true}},
		options: []optDecl{
			{flag: "--reason", dest: "raison", kind: optText}, //nolint:misspell // internal dest name
		},
	}
}

func learningPostponeDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "key", required: true}},
		options: []optDecl{
			{flag: "--days", dest: "jours", kind: optInt},     //nolint:misspell // internal dest name
			{flag: "--reason", dest: "raison", kind: optText}, //nolint:misspell // internal dest name
		},
	}
}

func learningResetDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "key", required: true}},
	}
}

func learningRequireKey(native nativeRead, raw, internal string, wantJSON bool, stdout, stderr io.Writer) (string, string, int, bool) {
	key, family, ok := core.ValidateLearningSignalKey(pythonStrip(raw))
	if !ok {
		reason := native.rt.tr.T("msg.services_apprentissage.invalid_signal_key", //nolint:misspell // internal message key
			core.StringParam("cle", raw), //nolint:misspell // locale parameter name
			core.StringParam("familles", strings.Join(core.LearningFamilies, ", "))) //nolint:misspell // locale parameter name
		return "", "", failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	return key, family, 0, true
}

// learningIgnoreVerb answers `learning ignore` (`cmd_ignorer`).
func learningIgnoreVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	key, family, code, ok := learningRequireKey(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	reason := textOptPtr(v, "raison") //nolint:misspell // internal dest name
	id, err := native.db.LearningIgnore(context.Background(), key, family, reason, v.globals.actor, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(id)),
		fld("cle", core.StringValue(key)),                        //nolint:misspell // internal key, translated at the boundary
		fld("famille", core.StringValue(family)),                 //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(core.LearningStateIgnored)), //nolint:misspell // internal key, translated at the boundary
		fld("raison", nullableTextValue(reason)),                 //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// learningPostponeVerb answers `learning postpone` (`cmd_reporter`).
func learningPostponeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	key, family, code, ok := learningRequireKey(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	days := int64(core.LearningCooldownDays)
	if d := int64OptPtr(v, "jours"); d != nil { //nolint:misspell // internal dest name
		days = *d
	}
	if !core.ValidateLearningPostponeDays(days) || days > math.MaxInt32 {
		reason := native.rt.tr.T("msg.services_apprentissage.days_not_positive") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	now := nowISO(native)
	until, err := core.LearningUntil(now, int(days))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	untilParsed, err := core.ParseUTC(until)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	untilLocal := core.LocalISO(untilParsed, native.rt.loc)
	reason := textOptPtr(v, "raison") //nolint:misspell // internal dest name
	id, err := native.db.LearningPostpone(context.Background(), key, family, until, reason, v.globals.actor, now)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(id)),
		fld("cle", core.StringValue(key)),                          //nolint:misspell // internal key, translated at the boundary
		fld("famille", core.StringValue(family)),                   //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(core.LearningStatePostponed)), //nolint:misspell // internal key, translated at the boundary
		fld("jours", core.IntValue(days)),                          //nolint:misspell // internal key, translated at the boundary
		fld("jusqua_paris", core.StringValue(untilLocal)),          //nolint:misspell // internal key, translated at the boundary
		fld("raison", nullableTextValue(reason)),                   //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// learningResetVerb answers `learning reset` (`cmd_reinitialiser`).
func learningResetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	key := pythonStrip(v.pos(0))
	res, err := native.db.LearningReset(context.Background(), key, v.globals.actor)
	if err != nil {
		if errors.Is(err, store.ErrLearningTrackingNotFound) {
			reason := native.rt.tr.T("msg.services_apprentissage.no_tracking_for_key", //nolint:misspell // internal message key
				core.StringParam("cle", key)) //nolint:misspell // locale parameter name
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("cle", core.StringValue(res.Key)),                      //nolint:misspell // internal key, translated at the boundary
		fld("etat_precedent", core.StringValue(res.PreviousState)), //nolint:misspell // internal key, translated at the boundary
		fld("reinitialise", core.BoolValue(res.Reset)),             //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
