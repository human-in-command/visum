// The native mandate writes (ported from `assistant/services_regles.py`): `mandate set`, the owner's decisions
// `mandate confirm|refuse|revoke|review`, and `mandate topics`. The order of the checks is the reference one:
// options and lines, references, end date, then the owner's approval gate, and only then the writes, so a
// refused call writes nothing but what Python writes too (a declared approval is recorded by the gate itself).
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// cellValue is one stored value as the reference answers it: integers, reals and texts as they are, NULL null.
func cellValue(value any) core.Value {
	switch v := value.(type) {
	case nil:
		return core.NullValue()
	case int64:
		return core.IntValue(v)
	case float64:
		return core.FloatValue(v)
	case string:
		return core.StringValue(v)
	case []byte:
		return core.StringValue(string(v))
	case bool:
		return intBoolValue(v)
	default:
		return core.StringValue("")
	}
}

// orderedObject is a stored row as an object, its columns in the table order.
func orderedObject(row store.OrderedRow) core.OrderedObject {
	obj := core.NewOrderedObject()
	for _, f := range row {
		obj.Set(f.Name, cellValue(f.Value))
	}
	return obj
}

// mandateRecordValue is a mandate as the write commands answer it (`_mandat_complet`).
func mandateRecordValue(record store.MandateRecord) core.Value {
	obj := orderedObject(record.Columns)
	obj.Set("expire_paris", nullableTextValue(record.ExpiresLocal)) //nolint:misspell // internal key, translated at the boundary
	keyID, named := record.Columns.Get("client_key_id").(int64)
	if named {
		obj.Set("client_key", mandateKeyValue(&keyID, record.KeyLabel))
	}
	lines := make([]core.Value, len(record.Lines))
	for i, line := range record.Lines {
		lineObj := orderedObject(line.Columns)
		if line.HasGroup {
			lineObj.Set("groupe", nullableTextValue(line.Group))  //nolint:misspell // internal key, translated at the boundary
			lineObj.Set("membres", stringListValue(line.Members)) //nolint:misspell // internal key, translated at the boundary
		}
		lines[i] = core.ObjectValue(lineObj)
	}
	obj.Set("lignes", core.ListValue(lines)) //nolint:misspell // internal key, translated at the boundary
	states := make([]core.Value, len(record.States))
	for i, state := range record.States {
		states[i] = core.ObjectValue(orderedObject(state))
	}
	obj.Set("etats", core.ListValue(states)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// mandateAnswer writes the full mandate after a write, with the extra fields and warnings of the command.
func mandateAnswer(native nativeRead, internal string, id int64, extra []core.Field, warnings []string,
	wantJSON bool, stdout, stderr io.Writer) int {
	record, err := native.db.MandateFull(context.Background(), id, native.rt.loc)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	fields := append([]core.Field{fld("mandat", mandateRecordValue(record))}, extra...) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, objectOf(fields...), warnings, wantJSON, stdout, stderr)
}

// notesWarning is the warning of an approval of the notes chat that opens automatic lines outside it.
func notesWarning(native nativeRead, id int64, approval store.MandateApproval, outside int64) []string {
	if approval.NotesLabel == nil || outside == 0 {
		return nil
	}
	return []string{native.rt.tr.T("msg.services_regles.notes_word_opens_auto", core.IntParam("id", id),
		core.StringParam("parole", *approval.NotesLabel), core.IntParam("n", outside))}
}

// lineEntityFailure maps a refused line or topic reference to its catalogue refusal.
func lineEntityFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	var refusal *store.GovernanceEntityError
	if errors.As(err, &refusal) {
		genreKey := map[string]string{ //nolint:misspell // internal kind names, shared with Python
			"channel": "msg.services_regles.kind_channel",
			"person":  "msg.services_regles.kind_person",
			"group":   "msg.services_regles.kind_group",
			"topic":   "msg.services_regles.kind_topic",
		}[refusal.Kind]
		candidates := refusal.Candidates
		if !refusal.Ambiguous {
			candidates = nil
		}
		failure := entityRefusal(native, genreKey, refusal.Ref, candidates)
		return failCode(native, internal, failure.code, failure.reason, wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
}

// mandateDecideDecl declares one owner decision on a mandate.
// page is the help key prefix of the decision, reasonHelp the help key of its free text.
func mandateDecideDecl(internal, page, reasonFlag, reasonDest, reasonHelp string, native verbFunc) verbDecl {
	return verbDecl{
		internal: internal,
		decl: commandDecl{
			options: []optDecl{
				{flag: "--approval", dest: "parole", kind: optText, required: true, help: "arg.parole"}, //nolint:misspell // internal dest name
				{flag: reasonFlag, dest: reasonDest, kind: optText, help: reasonHelp},
			},
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: page + ".id"}},
		},
		native: native,
	}
}

// mandateStateOf reads the state of the mandate a decision names, refusing an unknown one.
func mandateStateOf(native nativeRead, id int64) (string, error) {
	state, err := native.db.MandateState(context.Background(), id)
	if errors.Is(err, store.ErrMandateNotFound) {
		return "", core.MandateNotFoundError(id, native.rt.tr)
	}
	return state, err
}

// decideMandate is `_changer_etat`: the state the decision starts from, the owner's approval, the new state.
func decideMandate(native nativeRead, v *leafValues, internal string, from []string, to, defaultReasonKey string,
	wantJSON bool, stdout, stderr io.Writer) int {
	id := v.posInt(0)
	state, err := mandateStateOf(native, id)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if !containsValue(from, state) {
		return writeAppFailure(native, internal, core.MandateStateError(id, state, from, native.rt.tr),
			wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	reason := v.text("raison") //nolint:misspell // internal dest name
	if reason == "" {
		reason = native.rt.tr.T(defaultReasonKey)
	}
	outside, err := native.db.MandateDecide(context.Background(), id, to, reason, v.globals.actor, approval,
		nowISO(native))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return mandateAnswer(native, internal, id, nil, notesWarning(native, id, approval, outside),
		wantJSON, stdout, stderr)
}

// containsValue reports whether list holds value.
func containsValue(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func mandateConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return decideMandate(native, v, internal, []string{core.MandateStateProposed}, core.MandateStateActive,
		"msg.services_regles.confirmed_by_owner", wantJSON, stdout, stderr)
}

func mandateRefuseVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return decideMandate(native, v, internal, []string{core.MandateStateProposed}, core.MandateStateRefused,
		"msg.services_regles.refused_by_owner", wantJSON, stdout, stderr)
}

func mandateRevokeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return decideMandate(native, v, internal, []string{core.MandateStateActive, core.MandateStateProposed},
		core.MandateStateRevoked, "msg.services_regles.revoked_by_owner", wantJSON, stdout, stderr)
}

// mandateReviewVerb answers `mandate review`: the owner keeps an active mandate (`cmd_mandat_revoir`).
func mandateReviewVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	id := v.posInt(0)
	state, err := mandateStateOf(native, id)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if state != core.MandateStateActive {
		return writeAppFailure(native, internal, core.MandateReviewStateError(id, state, native.rt.tr),
			wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	reason := core.MandateReviewReason(v.text("remarque"), native.rt.tr) //nolint:misspell // internal dest name
	outside, err := native.db.MandateReview(context.Background(), id, reason, v.globals.actor, approval, nowISO(native))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return mandateAnswer(native, internal, id, nil, notesWarning(native, id, approval, outside),
		wantJSON, stdout, stderr)
}

// mandateTopicsDecl is the native `mandate topics ID --topic T... --approval A`.
func mandateTopicsDecl() verbDecl {
	return verbDecl{
		internal: "mandat sujets", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--topic", dest: "sujet", kind: optAppendText, required: true, help: "arg.sujet"}, //nolint:misspell // internal dest name
				{flag: "--approval", dest: "parole", kind: optText, required: true, help: "arg.parole"},  //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.mandate topics.id"}},
		},
		native: mandateTopicsVerb,
	}
}

// mandateTopicsVerb answers `mandate topics` (`cmd_mandat_sujets`).
func mandateTopicsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id := v.posInt(0)
	state, err := mandateStateOf(native, id)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	allowed := []string{core.MandateStateActive, core.MandateStateProposed}
	if !containsValue(allowed, state) {
		return writeAppFailure(native, internal, core.MandateStateError(id, state, allowed, native.rt.tr),
			wantJSON, stdout, stderr)
	}
	topicIDs, err := native.db.ResolveTopics(ctx, v.all("sujet")) //nolint:misspell // internal dest name
	if err != nil {
		return lineEntityFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	models, err := native.db.MandateTopicModels(ctx, id)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if models == 0 {
		return writeAppFailure(native, internal, core.MandateNoAutoLineError(id, native.rt.tr), wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	outside, err := native.db.MandateAddTopics(ctx, id, topicIDs, v.globals.actor, approval)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return mandateAnswer(native, internal, id, nil, notesWarning(native, id, approval, outside),
		wantJSON, stdout, stderr)
}
