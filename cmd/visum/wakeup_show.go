// The native `visum wakeup show` command (ported from `reveil_voir` in `services_etat.py`): the first
// call after a wake-up. It gives the reason, every message with its whole text, the groups still to decide,
// the messages already seen again, the `to_know` block of each conversation and the required actions. It
// WRITES on the first call: the wake-up is taken into account (before the blocks are read) and the rules
// shown are recorded (after); a second call writes nothing. Nothing is cut to a preview.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// wakeupShowDecl declares `wakeup show <number> [--full-rules]`.
func wakeupShowDecl() verbDecl {
	return verbDecl{
		internal: "reveil voir", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "number", required: true, help: "arg.wakeup show.number"}},
			options:     []optDecl{{flag: "--full-rules", dest: "full_rules", kind: optFlag, help: "arg.reveil voir.full-rules"}},
		},
		native: wakeupShowVerb,
	}
}

// wakeupShowVerb answers `wakeup show` (`reveil_voir`).
func wakeupShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	id, err := parseStrictInt(strings.TrimSpace(v.pos(0)))
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
			core.StringParam("nom", native.rt.tr.T("msg.services_etat.wakeup_label")), //nolint:misspell // internal param name
			core.StringParam("valeur", v.pos(0)))                                      //nolint:misspell // internal param name
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	if err := seeWakeups(context.Background(), native, v.globals); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	res, err := native.db.WakeupShowFull(context.Background(), store.WakeupShowInput{
		ID: id, FullRules: v.flag("full_rules"), By: v.globals.actor, Now: nowISO(native),
		Location: native.rt.loc, Translator: native.rt.tr, DefaultMark: defaultMarkOf(native),
		EmbeddingModel: learningEmbeddingModel(native),
	})
	if err != nil {
		if errors.Is(err, store.ErrWakeupNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
				core.StringParam("nom", native.rt.tr.T("msg.services_etat.wakeup_label")), //nolint:misspell // internal param name
				core.IntParam("id", id))
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // catalogue internal code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, wakeupShowObject(res, native), res.Warnings, wantJSON, stdout, stderr)
}

// wakeupShowObject is the answer, its keys in the reference's order.
func wakeupShowObject(res store.WakeupShowResult, native nativeRead) core.Value {
	loc, w := native.rt.loc, res.Wakeup
	obj := core.NewOrderedObject(
		fld("reveil", core.IntValue(w.ID)),                                 //nolint:misspell // internal key, translated at the boundary
		fld("motif", core.StringValue(w.Reason)),                           //nolint:misspell // internal key, translated at the boundary
		fld("detail", nullableTextValue(w.Detail)),                         //nolint:misspell // internal key, translated at the boundary
		fld("le", localTextValue(w.At, loc)),                               //nolint:misspell // internal key, translated at the boundary
		fld("pris_en_compte_paris", localTextValue(w.AcknowledgedAt, loc)), //nolint:misspell // internal key, translated at the boundary
		fld("premier_appel", core.BoolValue(res.FirstCall)),                //nolint:misspell // internal key, translated at the boundary
		fld("suite", nullableTextValue(w.FollowUp)),                        //nolint:misspell // internal key, translated at the boundary
	)
	if w.ClientKey != nil {
		obj.Set("client_key", core.StringValue(*w.ClientKey))
	}
	if len(res.Context.Groups) > 0 {
		obj.Set("groupes_a_decider", stringsValue(res.Context.Groups)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(res.Context.SeenOpen) > 0 {
		obj.Set("deja_vus_ouverts", seenOpenValue(res.Context.SeenOpen)) //nolint:misspell // internal key, translated at the boundary
	}
	messages := make([]core.Value, len(res.Messages))
	for i, m := range res.Messages {
		messages[i] = wakeupShownMessageValue(m, native)
	}
	obj.Set("messages", core.ListValue(messages))
	if len(res.ToKnow) > 0 {
		obj.Set("a_savoir", toKnowEntriesValue(res.ToKnow)) //nolint:misspell // internal key, translated at the boundary
	}
	if res.HasRequired {
		obj.Set("required_actions", core.ObjectValue(res.Required))
	}
	return core.ObjectValue(obj)
}

func stringsValue(texts []string) core.Value {
	items := make([]core.Value, len(texts))
	for i, text := range texts {
		items[i] = core.StringValue(text)
	}
	return core.ListValue(items)
}

func seenOpenValue(lines []store.SeenOpenLine) core.Value {
	items := make([]core.Value, len(lines))
	for i, line := range lines {
		items[i] = objectOf(
			fld("canal_id", core.IntValue(line.ChannelID)), //nolint:misspell // internal key, translated at the boundary
			fld("titre", nullableTextValue(line.Title)),    //nolint:misspell // internal key, translated at the boundary
			fld("messages", core.IntValue(line.Messages)),
		)
	}
	return core.ListValue(items)
}

func toKnowEntriesValue(entries []store.WakeupToKnowEntry) core.Value {
	items := make([]core.Value, len(entries))
	for i, entry := range entries {
		obj := core.NewOrderedObject(
			fld("canal_id", core.IntValue(entry.ChannelID)), //nolint:misspell // internal key, translated at the boundary
			fld("titre", nullableTextValue(entry.Title)),    //nolint:misspell // internal key, translated at the boundary
		)
		for _, key := range entry.Block.Keys() {
			value, _ := entry.Block.Get(key)
			obj.Set(key, value)
		}
		items[i] = core.ObjectValue(obj)
	}
	return core.ListValue(items)
}
