// The native channel writes (ported from `canal_poser` and `canal_reactif` of `assistant/services_canal.py`):
// `channel set` registers a conversation and `channel make-reactive` arms, extends or removes its temporary
// reactive window. The pure window logic is in `internal/core`, the SQL in `internal/store`; this file reads
// the options, resolves the reference in the store and words the refusals and the response.

package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// channelSetDecl is the native `channel set --ref REF --type TYPE [--title TITLE] [--system SYSTEM]`.
func channelSetDecl() verbDecl {
	return verbDecl{
		internal: "canal poser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--ref", dest: "ref", kind: optText, required: true, help: "arg.channel set.ref"},
				{flag: "--type", dest: "type", kind: optChoice, choices: store.ChannelTypes, required: true, help: "arg.channel set.type"},
				{flag: "--title", dest: "titre", kind: optText, help: "arg.channel set.title"},      //nolint:misspell // internal dest name
				{flag: "--system", dest: "systeme", kind: optText, help: "arg.canal poser.systeme"}, //nolint:misspell // internal dest name
			},
		},
		native: channelSetVerb,
	}
}

// channelMakeReactiveDecl is the native `channel make-reactive CANAL [--minutes N] [--remove]`.
func channelMakeReactiveDecl() verbDecl {
	return verbDecl{
		internal: "canal reactif", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "channel", required: true, help: "arg.canal reactif.canal"}},
			options: []optDecl{
				{flag: "--minutes", dest: "minutes", kind: optInt, help: "arg.canal reactif.minutes"}, //nolint:misspell // internal dest name
				{flag: "--remove", dest: "retirer", kind: optFlag, help: "arg.canal reactif.retirer"}, //nolint:misspell // internal dest name
			},
		},
		native: channelMakeReactiveVerb,
	}
}

// channelSetVerb answers `channel set`.
func channelSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := v.text("ref")
	system := v.text("systeme")
	if system == "" {
		system = activeSystemOf(native.conf)
	}
	var title *string
	if v.has("titre") {
		value := v.text("titre")
		title = &value
	}
	result, err := native.db.ChannelSet(context.Background(), store.ChannelSetInput{
		System: system, Type: v.choice("type"), Ref: ref, Title: title,
		By: v.globals.actor,
	})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("canal", core.IntValue(result.ID)),      //nolint:misspell // internal key, translated at the boundary
		fld("cree", core.BoolValue(result.Created)), //nolint:misspell // internal key, translated at the boundary
	), nil, wantJSON, stdout, stderr)
}

// channelMakeReactiveVerb answers `channel make-reactive`.
func channelMakeReactiveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ref := strings.TrimSpace(v.pos(0))
	minutes, given := v.intValue("minutes")
	var minutesPtr *int
	if given {
		// Its range is refused once the conversation is found, and never for a removal: a value out of range stays out
		// of range here, whatever the size of an int.
		value := core.ReactiveMaxMinutes + 1
		if minutes >= 0 && minutes <= core.ReactiveMaxMinutes {
			value = int(minutes)
		}
		minutesPtr = &value
	}
	result, err := native.db.ChannelReactiveSet(context.Background(), store.ChannelReactiveOptions{
		Ref: ref, Remove: v.flag("retirer"), Minutes: minutesPtr,
		By: v.globals.actor, NowISO: nowISO(native), Loc: native.rt.loc, Tr: native.rt.tr,
	})
	if err != nil {
		return channelMakeReactiveFailure(native, internal, ref, err, wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("canal", core.IntValue(result.ID)),        //nolint:misspell // internal key, translated at the boundary
		fld("titre", nullableTextValue(result.Title)), //nolint:misspell // internal key, translated at the boundary
		fld("type", core.StringValue(result.Type)),
		fld("ref_externe", core.StringValue(result.ExternalRef)), //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(result.Action)),
		fld("actif_avant", core.BoolValue(result.ActiveBefore)),
		fld("actif", core.BoolValue(result.Active)),
		fld("reactif_jusqu_a", nullableTextValue(result.ReactiveUntil)), //nolint:misspell // internal key, translated at the boundary
		fld("minutes", intPtrValue(result.Minutes)),
		fld("reste_min", core.IntValue(int64(result.RemainingMin))), //nolint:misspell // internal key, translated at the boundary
		fld("reportes_en_attente", core.IntValue(result.Postponed)), //nolint:misspell // internal key, translated at the boundary
	}
	if result.Active && result.Postponed > 0 {
		fields = append(fields, fld("note", core.StringValue(native.rt.tr.T("msg.services_canal.released_next_pass",
			core.IntParam("n", result.Postponed))))) //nolint:misspell // internal key, translated at the boundary
	}
	warnings, err := channelReactiveWindowWarning(native, result.Active)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(fields...), warnings, wantJSON, stdout, stderr)
}

// channelMakeReactiveFailure maps a `channel make-reactive` store error to its catalogue refusal: an
// ambiguous reference, a non-reactive conversation type, an unknown channel or an out-of-range duration.
func channelMakeReactiveFailure(native nativeRead, internal, ref string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	var ambiguous *store.ChannelAmbiguousError
	if errors.As(err, &ambiguous) {
		ids := make([]string, len(ambiguous.IDs))
		for i, id := range ambiguous.IDs {
			ids[i] = strconv.FormatInt(id, 10)
		}
		reason := native.rt.tr.T("msg.services_preflight.channel_ambiguous",
			core.StringParam("ref", ref),
			core.IntParam("n", int64(len(ambiguous.IDs))),
			core.StringParam("ids", strings.Join(ids, ", ")))
		return failCode(native, internal, "reference_ambigue", reason, wantJSON, stdout, stderr)
	}
	var notReactive *store.ChannelNotReactiveError
	if errors.As(err, &notReactive) {
		why := native.rt.tr.T("msg.services_canal.notes_already_immediate")
		if notReactive.Type != "notes" {
			why = native.rt.tr.T("msg.services_canal.calendar_not_conversation")
		}
		reason := native.rt.tr.T("msg.services_canal.not_reactive",
			core.IntParam("id", notReactive.ID),
			core.StringParam("type", notReactive.Type),
			core.StringParam("raison", why)) //nolint:misspell // catalogue parameter name, shared with Python
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	if errors.Is(err, store.ErrChannelNotFound) {
		reason := native.rt.tr.T("msg.services_preflight.channel_unknown",
			core.StringParam("ref", ref))
		return failCode(native, internal, "canal_introuvable", reason, wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
}

// channelReactiveWindowWarning returns the outside-collection-window warning when the reactive window is
// active but the current instant is outside the collection window. The bound itself is now + duration,
// never a window edge.
func channelReactiveWindowWarning(native nativeRead, active bool) ([]string, error) {
	if !active {
		return nil, nil
	}
	start, end, weekdays, startText, endText, err := collectionWindow(native.conf)
	if err != nil {
		return nil, err
	}
	if !core.InWindow(native.now, native.rt.loc, start, end, weekdays) {
		return []string{native.rt.tr.T("msg.services_canal.outside_window",
			core.StringParam("debut", startText),
			core.StringParam("fin", endText))}, nil
	}
	return nil, nil
}

// collectionWindow reads the general collection window for the outside-window warning. The reactive bound
// itself is now + duration (`core.ReactiveEnd`), never a window edge.
func collectionWindow(conf *core.INIFile) (start, end int, weekdaysOnly bool, startText, endText string, err error) {
	start, end, weekdaysOnly, err = core.CollectionWindow(conf)
	if err != nil {
		return 0, 0, false, "", "", err
	}
	startText = conf.Opt(core.CollectSection, "heure_debut") //nolint:misspell // stored key name, shared with Python
	if startText == "" {
		startText = "8"
	}
	endText = conf.Opt(core.CollectSection, "heure_fin") //nolint:misspell // stored key name, shared with Python
	if endText == "" {
		endText = "20"
	}
	return start, end, weekdaysOnly, startText, endText, nil
}
