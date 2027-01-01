// The drafting forms of `brief` are read-only, and a refusal stops them before anything is shown (#485).

package main

import (
	"context"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func briefFormsWanted(v *leafValues) bool {
	return v.has("message") || v.has("personne") || v.has("discussion") || v.has("sujet")
}

func briefFormVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	form, code, done := resolveBriefForm(ctx, native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	settings := searchONNXSettings(native.conf)
	embedder, closer, _, _ := openSearchEmbedderForQuery(ctx, native, settings)
	if closer != nil {
		defer func() { _ = closer() }()
	}
	form.opts.Embedder, form.opts.Model = embedder, settings.Model
	lastMessages, lastIDs, lerr := native.db.BriefLastMessages(ctx, form.sit, form.opts, native.rt.tr)
	if lerr != nil {
		lastMessages, lastIDs = nil, nil // an unread part is left out, never blocking
	}
	form.opts.ShownIDs = lastIDs
	block := native.db.BriefToKnow(ctx, form.sit, form.opts, native.rt.tr)
	fields := []core.Field{fld("a_savoir", core.ObjectValue(native.rt.tr.AdviseToKnow(block.Block)))} //nolint:misspell // internal key, translated at the boundary
	if len(lastMessages) > 0 {
		fields = append(fields, fld("derniers_messages", core.ListValue(lastMessages))) //nolint:misspell // internal key, translated at the boundary
	}
	if form.message != nil {
		notes, err := native.db.MessageNotes(ctx, store.BriefRowInt(form.message, "id"), native.rt.loc, native.rt.tr)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		shown := core.NewOrderedObject(fields...)
		setMessageNotes(&shown, notes)
		fields = shown.Fields()
	}
	if form.message != nil && !slices.Contains(form.moments, "meeting") {
		// A meeting rule that holds but was not shown is said; a failed read says nothing, on purpose.
		if held, herr := native.db.BriefMeetingRuleHeld(ctx, form.sit, form.opts, block.Trace); herr == nil && held {
			text := native.rt.tr.M("msg.services_brief.meeting", //nolint:misspell // internal message key
				core.IntParam("id", store.BriefRowInt(form.message, "id")))
			fields = append(fields, fld("rendez_vous_en_jeu", core.StringValue(text))) //nolint:misspell // internal key, translated at the boundary
		}
	}
	return succeed(native, internal, objectOf(fields...), block.Warnings, wantJSON, stdout, stderr)
}

type briefForm struct {
	sit     store.ToKnowSituation
	opts    store.BriefToKnowOptions
	moments []string
	message map[string]any
}

func resolveBriefForm(ctx context.Context, native nativeRead, v *leafValues, internal string,
	wantJSON bool, stdout, stderr io.Writer) (briefForm, int, bool) {
	var form briefForm
	tr := native.rt.tr
	message, code, done := briefMessageRef(ctx, native, v, internal, wantJSON, stdout, stderr)
	if done {
		return form, code, true
	}
	canal, code, done := briefConversationRef(ctx, native, v, internal, wantJSON, stdout, stderr)
	if done {
		return form, code, true
	}
	if message != nil {
		canal, code, done = briefChannelOfMessage(ctx, native, message, canal, internal, wantJSON, stdout, stderr)
		if done {
			return form, code, true
		}
	}
	espace, code, done := briefSpaceRef(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return form, code, true
	}
	if canal != nil && espace != nil {
		if other := store.BriefRowInt64Ptr(canal, "espace_id"); other != nil && *other != *espace {
			reason := tr.T("msg.services_brief.other_space", core.IntParam("canal", store.BriefRowInt(canal, "id"))) //nolint:misspell // internal message key
			return form, failUsage(native, internal, reason, wantJSON, stdout, stderr), true
		}
	}
	people, code, done := briefPeopleOf(ctx, native, v, canal, message, internal, wantJSON, stdout, stderr)
	if done {
		return form, code, true
	}
	topic, code, done := briefTopicRef(ctx, native, v, message, internal, wantJSON, stdout, stderr)
	if done {
		return form, code, true
	}
	form.message = message
	form.moments = v.all("moment") //nolint:misspell // internal dest name
	if len(form.moments) == 0 {
		form.moments = []string{"writing"}
	}
	if espace == nil && canal != nil {
		espace = store.BriefRowInt64Ptr(canal, "espace_id")
	}
	var cases []int64
	if message != nil {
		if dossier := store.BriefRowInt64Ptr(message, "dossier_id"); dossier != nil { //nolint:misspell // internal key
			cases = []int64{*dossier}
		}
	}
	form.sit = store.ToKnowSituation{
		People:  core.PersonOrder(authorOf(message), people),
		Channel: canal,
		Message: message,
	}
	form.opts = store.BriefToKnowOptions{
		ToKnowOptions: store.ToKnowOptions{NowISO: nowISO(native), Location: native.rt.loc},
		Moments:       form.moments,
		TopicID:       topic,
		CaseIDs:       cases,
		SpaceID:       espace,
	}
	return form, 0, false
}

func authorOf(message map[string]any) *int64 {
	if message == nil {
		return nil
	}
	return store.BriefRowInt64Ptr(message, "auteur_personne_id") //nolint:misspell // internal key
}

func briefMessageRef(ctx context.Context, native nativeRead, v *leafValues, internal string,
	wantJSON bool, stdout, stderr io.Writer) (map[string]any, int, bool) {
	if !v.has("message") {
		return nil, 0, false
	}
	ref := strings.TrimSpace(v.text("message"))
	id, err := parseStrictInt(ref)
	if err != nil {
		return nil, contextIDFailure(native, internal, ref, "label.table.message", wantJSON, stdout, stderr), true
	}
	row, found, err := native.db.BriefMessageRow(ctx, id)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if !found {
		code, reason := messageNotFoundRefusal(native, id)
		return nil, failCode(native, internal, code, reason, wantJSON, stdout, stderr), true
	}
	return row, 0, false
}

func briefConversationRef(ctx context.Context, native nativeRead, v *leafValues, internal string,
	wantJSON bool, stdout, stderr io.Writer) (map[string]any, int, bool) {
	if !v.has("discussion") {
		return nil, 0, false
	}
	id, refusal, err := resolveRuleChannel(native, strings.TrimSpace(v.text("discussion")))
	if refusal != nil {
		return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
	}
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	row, err := native.db.BriefCanalOf(ctx, id)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	return row, 0, false
}

func briefChannelOfMessage(ctx context.Context, native nativeRead, message, named map[string]any,
	internal string, wantJSON bool, stdout, stderr io.Writer) (map[string]any, int, bool) {
	if named != nil && store.BriefRowInt(named, "id") != store.BriefRowInt(message, "canal_id") {
		reason := native.rt.tr.T("msg.services_preflight.message_not_in_channel", //nolint:misspell // internal message key
			core.IntParam("message", store.BriefRowInt(message, "id")),
			core.IntParam("canal", store.BriefRowInt(named, "id")))
		return nil, failUsage(native, internal, reason, wantJSON, stdout, stderr), true
	}
	row, err := native.db.BriefCanalOf(ctx, store.BriefRowInt(message, "canal_id"))
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	return row, 0, false
}

func briefSpaceRef(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (*int64, int, bool) {
	if !v.has("espace") {
		return nil, 0, false
	}
	id, refusal, err := resolveRuleSpace(native, strings.TrimSpace(v.text("espace")))
	if refusal != nil {
		return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
	}
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	return &id, 0, false
}

func briefPeopleOf(ctx context.Context, native nativeRead, v *leafValues, canal, message map[string]any,
	internal string, wantJSON bool, stdout, stderr io.Writer) ([]int64, int, bool) {
	people := []int64{}
	for _, ref := range v.all("personne") {
		id, refusal, err := resolveRulePerson(native, strings.TrimSpace(ref))
		if refusal != nil {
			return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
		}
		if err != nil {
			return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
		}
		hidden, err := native.db.ReachHidesPerson(ctx, id)
		if err != nil {
			return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
		}
		if hidden {
			unknown := personNotFoundRefusal(native, strings.TrimSpace(ref))
			return nil, failCode(native, internal, unknown.code, unknown.reason, wantJSON, stdout, stderr), true
		}
		people = append(people, id)
	}
	if len(people) > 0 || canal == nil {
		return people, 0, false
	}
	ids, err := native.db.BriefInterlocuteurs(ctx, canal, message)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	return ids, 0, false
}

func briefTopicRef(ctx context.Context, native nativeRead, v *leafValues, message map[string]any,
	internal string, wantJSON bool, stdout, stderr io.Writer) (*int64, int, bool) {
	if !v.has("sujet") {
		if message == nil {
			return nil, 0, false
		}
		return store.BriefRowInt64Ptr(message, "sujet_id"), 0, false
	}
	ref := strings.TrimSpace(v.text("sujet"))
	row, found, err := native.db.BriefTopicRow(ctx, ref)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if !found {
		reason := native.rt.tr.M("msg.services_memoire.topic_not_found", core.StringParam("ref", ref))
		return nil, failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr), true //nolint:misspell // internal error code
	}
	id := store.BriefRowInt(row, "id")
	return &id, 0, false
}

func spaceScopeOf(native nativeRead, given bool, ref, internal string, wantJSON bool,
	stdout, stderr io.Writer) (*core.SpaceScope, int, bool) {
	if !given {
		return nil, 0, false
	}
	id, refusal, err := resolveRuleSpace(native, strings.TrimSpace(ref))
	if refusal != nil {
		return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
	}
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	scope, err := native.db.SpaceScopeOf(context.Background(), id)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	return scope, 0, false
}
