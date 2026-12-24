// The native read-only message commands (issue #402): `message show` (the `--fresh` reread at the
// source included, issue #485, delegated only for the connectors Go does not open) and
// `message search`, the three `context` readings, `channel list` and `channel reactive`, and
// `exchanges`. Of the writes, `message confirm` and `message sender` run natively too (#453),
// as do `mail dedupe` (#457), `message sender-backfill` with `channel attach-members` (#479) and,
// since #478, the source reads and backfills `mail search`, `mail thread`, `mail refetch-bodies`
// and `message refetch-source-class` (in mail_source.go and mail_refetch.go). The other write
// verbs stay with Python.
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

// --- message ---

// messageClaimLeaf is `message claim`.
func messageClaimLeaf() verbDecl {
	return verbDecl{
		internal: "message reserver", //nolint:misspell // internal command name, translated at the boundary
		decl:     messageClaimDecl(), native: messageClaimVerb,
	}
}

// messageConfirmLeaf is `message confirm`.
func messageConfirmLeaf() verbDecl {
	return verbDecl{
		internal: "message confirmer", //nolint:misspell // internal command name, translated at the boundary
		decl:     messageConfirmDecl(), native: messageConfirmVerb,
	}
}

// messageMarkLeaf is `message mark`.
func messageMarkLeaf() verbDecl {
	return verbDecl{
		internal: "message marquer", //nolint:misspell // internal command name, translated at the boundary
		decl:     messageMarkDecl(), native: messageMarkVerb,
	}
}

// messageRefetchMailFieldsLeaf is `message refetch-mail-fields`.
func messageRefetchMailFieldsLeaf() verbDecl {
	return verbDecl{ //nolint:misspell // internal command name, translated at the boundary
		internal: "message relire-champs-mail", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: mailFieldsOptions()}, native: messageRefetchMailFieldsVerb,
	}
}

// messageRefetchSourceClassLeaf is `message refetch-source-class`.
func messageRefetchSourceClassLeaf() verbDecl {
	return verbDecl{ //nolint:misspell // internal command name, translated at the boundary
		internal: "message relire-classe-source", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: refetchOptions("arg.message relire-classe-source", true)}, native: messageRefetchSourceClassVerb,
	}
}

// messageSearchLeaf is `message search`.
func messageSearchLeaf() verbDecl {
	return verbDecl{
		internal: "message chercher", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "texte", required: true, public: "text", help: "arg.texte"}},  //nolint:misspell // internal positional name
			options:     []optDecl{{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"}}, //nolint:misspell // internal dest name
		},
		native: messageSearchVerb,
	}
}

// messageSenderLeaf is `message sender`.
func messageSenderLeaf() verbDecl {
	return verbDecl{
		internal: "message emetteur", //nolint:misspell // internal command name, translated at the boundary
		decl:     messageSenderDecl(), native: messageSenderVerb,
	}
}

// messageSenderBackfillLeaf is `message sender-backfill`.
func messageSenderBackfillLeaf() verbDecl {
	return verbDecl{
		internal: "message emetteur-reprendre", //nolint:misspell // internal command name, translated at the boundary
		decl:     senderBackfillDecl(), native: senderBackfillVerb,
	}
}

// messageBackfillBurstsLeaf is `message backfill-bursts`.
func messageBackfillBurstsLeaf() verbDecl {
	return verbDecl{
		internal: "message rafale-reprendre", //nolint:misspell // internal command name, translated at the boundary
		decl:     messageBackfillBurstsDecl(), native: messageBackfillBurstsVerb,
	}
}

// messageQualifyLeaf is `message qualify`.
func messageQualifyLeaf() verbDecl {
	return verbDecl{
		internal: "message qualifier", //nolint:misspell // internal command name, translated at the boundary
		decl:     messageQualifyDecl(), native: messageQualifyVerb,
	}
}

// messageShowLeaf is `message show`.
func messageShowLeaf() verbDecl {
	return verbDecl{
		internal: "message voir", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: false, help: "arg.message show.id"}},
			options: []optDecl{
				{flag: "--fresh", dest: "frais", kind: optFlag, help: "arg.frais"},               //nolint:misspell // internal dest name
				{flag: "--full", dest: "entier", kind: optFlag, help: "arg.message voir.entier"}, //nolint:misspell // internal dest name
			},
		},
		native: messageShowVerb,
	}
}

// parseStrictInt is int() of the reference on one identifier token.
func parseStrictInt(ref string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(ref), 10, 64)
}

// messageNotFoundRefusal is the `message_introuvable` refusal of one absent id.
func messageNotFoundRefusal(native nativeRead, id int64) (string, string) {
	reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
		core.StringParam("nom", native.rt.tr.T("label.table.message")), core.IntParam("id", id)) //nolint:misspell // internal param name
	return "message_introuvable", reason //nolint:misspell // internal error code
}

// messageFailure maps a message resolution error of the store to its catalogue refusal.
func messageFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrMessageNotFound) {
		code, reason := messageNotFoundRefusal(native, messageIDOf(err))
		return failCode(native, internal, code, reason, wantJSON, stdout, stderr)
	}
	if errors.Is(err, store.ErrEmptyMessageSearch) {
		reason := native.rt.tr.T("msg.services_memoire.empty_search") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// messageIDOf is the id a wrapped not-found error names (the store appends "#<id>").
func messageIDOf(err error) int64 {
	text := err.Error()
	at := strings.LastIndex(text, "#")
	if at < 0 {
		return 0
	}
	id, perr := parseStrictInt(text[at+1:])
	if perr != nil {
		return 0
	}
	return id
}

// messageShowVerb answers `message show` natively: the local view, and the `--fresh` reread at the
// source (`_relire`), which hands the line to Python when the channel depends on a connector Go
// does not open or on the team-channel read.
func messageShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	ref := strings.TrimSpace(v.pos(0))
	id, err := parseStrictInt(ref)
	if err != nil {
		return contextIDFailure(native, internal, ref, "label.table.message", wantJSON, stdout, stderr)
	}
	result, err := native.db.MessageShow(ctx, id, store.MessageShowOptions{
		Full: v.flag("entier"), Location: native.rt.loc, Now: nowISO(native), DefaultMark: defaultMarkOf(native), //nolint:misspell // internal dest name
	})
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	var frais *core.Value
	if v.flag("frais") { //nolint:misspell // internal dest name
		message, err := native.db.MessageForListing(ctx, id)
		if err != nil {
			return attachmentLookupFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		if message.MessageRef == "" {
			return failUsage(native, internal, native.rt.tr.T("msg.services_etat.no_graph_id"), wantJSON, stdout, stderr) //nolint:misspell // internal message key
		}
		fresh, code, done := messageFreshRead(ctx, native, v, internal, message, result.BodyText, wantJSON, stdout, stderr)
		if done {
			return code
		}
		frais = &fresh
	}
	hidden, err := native.db.HidesSealedParticipant(ctx, id)
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	var warnings []string
	if hidden {
		warnings = []string{native.rt.tr.T("msg.sealed.participant_not_shown")}
	}
	return succeed(native, internal, messageShowValue(result, frais, native), warnings, wantJSON, stdout, stderr)
}

// messageSearchVerb answers `message search` natively.
func messageSearchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	text := v.pos(0)
	limit := 10
	if value := v.limitPtr("limite"); value != nil && *value != 0 { //nolint:misspell // internal dest name
		limit = *value
	}
	result, err := native.db.MessageSearch(context.Background(), text, limit, native.rt.loc)
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Results))
	for i, hit := range result.Results {
		obj := messageSummaryObject(hit.MessageSummaryLine, true)
		obj.Set("extrait", core.StringValue(hit.Excerpt)) //nolint:misspell // internal key, translated at the boundary
		values[i] = core.ObjectValue(obj)
	}
	data := objectOf(
		fld("requete", core.StringValue(result.Query)), //nolint:misspell // internal key, translated at the boundary
		fld("resultats", core.ListValue(values)),       //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// --- context ---

// contextCaseLeaf is `context case`.
func contextCaseLeaf() verbDecl {
	return verbDecl{
		internal: "contexte dossier", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, help: "arg.context case.id"}}},
		native:   contextCaseVerb,
	}
}

// contextMessageLeaf is `context message`.
func contextMessageLeaf() verbDecl {
	return verbDecl{
		internal: "contexte message", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, help: "arg.context message.id"}}},
		native:   contextMessageVerb,
	}
}

// contextPersonLeaf is `context person`.
func contextPersonLeaf() verbDecl {
	return verbDecl{
		internal: "contexte personne", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, help: "arg.contexte personne.id"}}},
		native:   contextPersonVerb,
	}
}

func contextOptionsOf(native nativeRead) store.ContextOptions {
	return store.ContextOptions{
		Location: native.rt.loc, Now: nowISO(native), DefaultMark: defaultMarkOf(native), Translator: native.rt.tr,
	}
}

// contextIDFailure is the usage refusal of a non-numeric context identifier.
func contextIDFailure(native nativeRead, internal, ref, labelKey string, wantJSON bool, stdout, stderr io.Writer) int {
	reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
		core.StringParam("nom", native.rt.tr.T(labelKey)), core.StringParam("valeur", ref)) //nolint:misspell // internal param names
	return failUsage(native, internal, reason, wantJSON, stdout, stderr)
}

// contextMessageVerb answers `context message` natively.
func contextMessageVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := strings.TrimSpace(v.pos(0))
	id, err := parseStrictInt(ref)
	if err != nil {
		return contextIDFailure(native, internal, ref, "label.table.message", wantJSON, stdout, stderr)
	}
	result, err := native.db.ContextMessage(context.Background(), id, contextOptionsOf(native))
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, contextMessageValue(result, native), nil, wantJSON, stdout, stderr)
}

// contextPersonVerb answers `context person` natively.
func contextPersonVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := strings.TrimSpace(v.pos(0))
	result, err := native.db.ContextPerson(context.Background(), ref, contextOptionsOf(native))
	if err != nil {
		return personFailure(native, internal, ref, err, wantJSON, stdout, stderr)
	}
	var warnings []string
	if result.ResolutionNote != "" {
		profile := result.Person
		warnings = append(warnings, personResolvedWarning(native, ref, profile.ID, profile.Name, profile.Slug))
	}
	return succeed(native, internal, contextPersonValue(result, native), warnings, wantJSON, stdout, stderr)
}

// contextCaseVerb answers `context case` natively.
func contextCaseVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := strings.TrimSpace(v.pos(0))
	id, err := parseStrictInt(ref)
	if err != nil {
		return contextIDFailure(native, internal, ref, "label.table.dossier", wantJSON, stdout, stderr) //nolint:misspell // internal table label key
	}
	result, err := native.db.ContextCase(context.Background(), id, contextOptionsOf(native))
	if err != nil {
		return caseFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, contextCaseValue(result, native), nil, wantJSON, stdout, stderr)
}

// caseFailure maps a case resolution error of the store to its catalogue refusal.
func caseFailure(native nativeRead, internal string, id int64, err error, wantJSON bool, stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrCaseNotFound) {
		reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
			core.StringParam("nom", native.rt.tr.T("label.table.dossier")), core.IntParam("id", id)) //nolint:misspell // internal param name
		return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// --- channel ---

// channelAttachMembersLeaf is `channel attach-members`.
func channelAttachMembersLeaf() verbDecl {
	return verbDecl{
		internal: "canal membres-rattacher", //nolint:misspell // internal command name, translated at the boundary
		decl:     channelAttachMembersDecl(), native: channelAttachMembersVerb,
	}
}

// channelListLeaf is `channel list`.
func channelListLeaf() verbDecl {
	return verbDecl{
		internal: "canal lister", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--type", dest: "type", kind: optChoice, choices: store.ChannelTypes, help: "arg.channel list.type"},
			{flag: "--search", dest: "cherche", kind: optText, help: "arg.canal lister.cherche"}, //nolint:misspell // internal dest name
			{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"},                  //nolint:misspell // internal dest name
		}},
		native: channelListVerb,
	}
}

// channelReactiveLeaf is `channel reactive`.
func channelReactiveLeaf() verbDecl {
	return verbDecl{
		internal: "canal reactifs", //nolint:misspell // internal command name, translated at the boundary
		native:   channelReactiveVerb,
	}
}

// channelListVerb answers `channel list` natively.
func channelListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.ChannelList(context.Background(), store.ChannelListOptions{
		Type: textOptPtr(v, "type"), Search: textOptPtr(v, "cherche"), Limit: v.limitPtr("limite"), //nolint:misspell // internal dest names
		Location: native.rt.loc, Now: nowISO(native),
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Channels))
	for i, line := range result.Channels {
		values[i] = channelLineValue(line)
	}
	data := objectOf(
		fld("canaux", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	var warnings []string
	if result.Truncated {
		warnings = append(warnings, native.rt.tr.T("msg.services_canal.list_truncated", //nolint:misspell // internal message key
			core.IntParam("shown", int64(len(result.Channels))), core.IntParam("total", int64(result.Total))))
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// channelReactiveVerb answers `channel reactive` natively (the read form; setting the mode is a write).
func channelReactiveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.ReactiveChannelList(context.Background(), nowISO(native), native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Channels))
	for i, line := range result.Channels {
		values[i] = reactiveChannelValue(line)
	}
	data := objectOf(fld("canaux", core.ListValue(values))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// --- exchanges ---

// --- mail (delegated: the reference always reads at the source connector) ---

// mailCreateLeaf is `mail create`.
func mailCreateLeaf() verbDecl {
	return verbDecl{
		internal: "mail creer", //nolint:misspell // internal command name, translated at the boundary
		decl:     mailCreateDecl(), native: mailCreateVerb,
	}
}

// mailDedupeLeaf is `mail dedupe`.
func mailDedupeLeaf() verbDecl {
	return verbDecl{internal: "mail dedoublonner", //nolint:misspell // internal command name, translated at the boundary
		decl: mailDedupeDecl(), native: mailDedupeVerb}
}

// mailForwardLeaf is `mail forward`.
func mailForwardLeaf() verbDecl {
	return verbDecl{
		internal: "mail transferer", //nolint:misspell // internal command name, translated at the boundary
		decl:     mailForwardDecl(), native: mailForwardVerb,
	}
}

// mailRefetchBodiesLeaf is `mail refetch-bodies`.
func mailRefetchBodiesLeaf() verbDecl {
	return verbDecl{ //nolint:misspell // internal command name, translated at the boundary
		internal: "mail relire-corps", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: refetchOptions("arg.mail relire-corps", false)}, native: mailRefetchBodiesVerb,
	}
}

// mailReplyLeaf is `mail reply`.
func mailReplyLeaf() verbDecl {
	return verbDecl{
		internal: "mail repondre", //nolint:misspell // internal command name, translated at the boundary
		decl:     mailReplyDecl(), native: mailReplyVerb,
	}
}

// mailSearchLeaf is `mail search`.
func mailSearchLeaf() verbDecl {
	return verbDecl{ //nolint:misspell // internal command name, translated at the boundary
		internal: "mail chercher", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "query", required: true, help: "arg.requete"}}, // the name the reference cites
			options: append([]optDecl{{flag: "--max", dest: "max", kind: optInt, help: "arg.mail search.max"}},
				mailFilterOptions()...),
		},
		native: mailSearchVerb,
	}
}

// mailThreadLeaf is `mail thread`.
func mailThreadLeaf() verbDecl {
	return verbDecl{ //nolint:misspell // internal command name, translated at the boundary
		internal: "mail fil", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--message", dest: "message", kind: optInt, required: true, help: "arg.mail fil.message"},
		}},
		native: mailThreadVerb,
	}
}
