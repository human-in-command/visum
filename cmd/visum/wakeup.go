// The native `visum wakeup list` and `visum wakeup show` commands (from `reveil_lister` and the
// reading half of `reveil_voir` in `services_etat.py`). Both are strictly read-only in Go: listing
// reads the wake-ups and their message counts, showing reads one wake-up with its messages — the
// short summaries, the readable body (a quoted end that surely repeats an earlier mail of the
// conversation is left out, with `cite` saying so), image attachments, unlisted-attachment notes,
// the three previous messages and the source links. Unlike the Python reference, showing does not
// record the acknowledgement, and the brief blocks (mode, knowledge, required actions) stay with
// Python. `wakeup close` is delegated to Python, as are leaf `--help` lines.
package main

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// corpsMaxBytes is the kept length of a collected body (`CORPS_MAX`): at or past it, a quote is
// taken as cut short at collection.
const corpsMaxBytes = 20000

// wakeupVerbsNative are the wake-up verbs this binary answers natively.
var wakeupVerbsNative = []string{"list", "show"}

// runWakeup answers `wakeup list|show` natively and hands `wakeup close` to Python.
func runWakeup(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	group := readGroupVerb(argv[req.index+1:], before)
	if group.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if group.verb == "close" {
		return pythonDelegate(argv, stdout, stderr)
	}
	if group.missingOpt != "" {
		return writeUsage(argv, stringPointer("wakeup"),
			"argument "+group.missingOpt+": expected one argument", stdout, stderr)
	}
	if group.invalidAs != "" {
		return writeUsage(argv, stringPointer("wakeup"), invalidActorReason(group.invalidAs), stdout, stderr)
	}
	if group.verb == "" {
		if len(group.unknown) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(group.unknown), stdout, stderr)
		}
		return writeUsage(argv, stringPointer("wakeup"),
			"the following arguments are required: <verb>", stdout, stderr)
	}
	if !slices.Contains(wakeupVerbsNative, group.verb) {
		return writeUsage(argv, stringPointer("wakeup"),
			"argument <verb>: invalid choice: "+core.PythonRepr(group.verb)+" (choose from list, show, close)",
			stdout, stderr)
	}
	internal := map[string]string{"list": "reveil lister", "show": "reveil voir"}[group.verb]
	public := "wakeup " + group.verb
	spec := leafSpec{allowAll: group.verb == "list", allowLimit: group.verb == "list",
		allowFullRules: group.verb == "show"}
	tokens := argv[req.index+1:]
	parsed := parseLeaf(tokens[group.at+1:], group.globals, spec)
	if parsed.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	expected := map[string]int{"list": 0, "show": 1}[group.verb]
	names := map[string][]string{"list": {}, "show": {"number"}}[group.verb]
	extras := []string{}
	if len(parsed.positionals) > expected {
		extras = parsed.positionals[expected:]
	}
	unrecognized := append(append(append([]string{}, group.unknown...), parsed.unknown...), extras...)
	if len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	if len(parsed.positionals) < expected {
		return writeUsage(argv, stringPointer(public),
			"the following arguments are required: "+strings.Join(names[len(parsed.positionals):], ", "),
			stdout, stderr)
	}
	limit := int64(30)
	if parsed.limitSet {
		n, err := strconv.Atoi(strings.TrimSpace(parsed.limit))
		if err != nil {
			return writeUsage(argv, stringPointer(public),
				"argument --limit: invalid int value: "+core.PythonRepr(parsed.limit), stdout, stderr)
		}
		if n <= 0 {
			limit = -1
		} else {
			limit = int64(n)
		}
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	ctx := context.Background()
	if group.verb == "list" {
		return wakeupList(native, ctx, internal, parsed.all, limit, wantJSON, stdout, stderr)
	}
	return wakeupShow(native, ctx, internal, parsed.positionals[0], wantJSON, stdout, stderr)
}

// wakeupList answers `wakeup list` natively.
func wakeupList(native nativeRead, ctx context.Context, internal string, all bool, limit int64,
	wantJSON bool, stdout, stderr io.Writer) int {
	items, total, err := native.db.WakeupList(ctx, all, limit)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	truncated := int64(len(items)) < total
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(item.Wakeup.ID)},
			core.Field{Key: "le", Value: localTextValue(item.Wakeup.At, native.rt.loc)},
			core.Field{Key: "motif", Value: core.StringValue(item.Wakeup.Reason)},
			core.Field{Key: "detail", Value: nullableTextValue(item.Wakeup.Detail)},
			core.Field{Key: "pris_en_compte", Value: localTextValue(item.Wakeup.AcknowledgedAt, native.rt.loc)},
			core.Field{Key: "suite", Value: nullableTextValue(item.Wakeup.FollowUp)},
			core.Field{Key: "messages", Value: core.IntValue(item.Messages)},
		))
	}
	data := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "reveils", Value: core.ListValue(values)},
		core.Field{Key: "total", Value: core.IntValue(total)},
		core.Field{Key: "tronque", Value: core.BoolValue(truncated)},
	))
	warnings := []string{}
	if truncated {
		warnings = append(warnings, native.rt.tr.T("msg.coupure.list_truncated",
			core.IntParam("shown", int64(len(items))), core.IntParam("total", total)))
	}
	return writeSuccess(internal, core.Translate(data, native.rt.tr), warnings, native.now,
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}

// wakeupShow answers `wakeup show N` natively, read-only.
func wakeupShow(native nativeRead, ctx context.Context, internal, rawID string,
	wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	label := tr.T("msg.services_etat.wakeup_label")
	id, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
	if err != nil {
		reason := tr.T("msg.services_memoire.numeric_id_expected",
			core.StringParam("nom", label), core.StringParam("valeur", rawID))
		return writeFailure(internal, &core.AppError{Code: "usage", Reason: reason},
			native.now, native.rt.loc, tr, wantJSON, stdout, stderr)
	}
	data, found, serr := native.db.WakeupShow(ctx, id)
	if serr != nil {
		return failUsage(native, internal, serr.Error(), wantJSON, stdout, stderr)
	}
	if !found {
		reason := tr.T("msg.services_memoire.not_found",
			core.StringParam("nom", label), core.IntParam("id", id))
		return writeFailure(internal, &core.AppError{Code: "introuvable", Reason: reason},
			native.now, native.rt.loc, tr, wantJSON, stdout, stderr)
	}
	ack := data.Wakeup.AcknowledgedAt
	ackValue := localTextValue(ack, native.rt.loc)
	if ack == nil {
		ackValue = core.StringValue(core.LocalISO(native.now, native.rt.loc))
	}
	messages := make([]core.Value, len(data.Messages))
	for i, msg := range data.Messages {
		messages[i] = wakeupMessageValue(native, msg)
	}
	obj := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "reveil", Value: core.IntValue(data.Wakeup.ID)},
		core.Field{Key: "motif", Value: core.StringValue(data.Wakeup.Reason)},
		core.Field{Key: "detail", Value: nullableTextValue(data.Wakeup.Detail)},
		core.Field{Key: "le", Value: localTextValue(data.Wakeup.At, native.rt.loc)},
		core.Field{Key: "pris_en_compte_paris", Value: ackValue},
		core.Field{Key: "premier_appel", Value: core.BoolValue(ack == nil)},
		core.Field{Key: "suite", Value: nullableTextValue(data.Wakeup.FollowUp)},
		core.Field{Key: "messages", Value: core.ListValue(messages)},
	))
	return writeSuccess(internal, core.Translate(obj, tr), nil, native.now,
		native.rt.loc, tr, native.rt.lang, wantJSON, stdout, stderr)
}

// nullableIntValue is an integer value, or null when the pointer is nil.
func nullableIntValue(raw *int64) core.Value {
	if raw == nil {
		return core.NullValue()
	}
	return core.IntValue(*raw)
}

// textOrNull is the first non-empty of two nullable texts, as a value.
func textOrNull(first, second *string) core.Value {
	if first != nil && *first != "" {
		return core.StringValue(*first)
	}
	if second != nil && *second != "" {
		return core.StringValue(*second)
	}
	if first != nil {
		return core.StringValue(*first)
	}
	return core.NullValue()
}

// agentLabel is the "[agent]" label of an agent-written message, null otherwise.
func agentLabel(sender *string) core.Value {
	if sender != nil && containsStringCore(core.AgentSenders, *sender) {
		return core.StringValue("[agent]")
	}
	return core.NullValue()
}

// containsStringCore reports whether the list holds the value (the core helper is unexported).
func containsStringCore(list []string, value string) bool {
	return slices.Contains(list, value)
}

// readableBody applies the quoted cut to one body: the new part only, with the cite sentence, or
// the whole text. The second result is empty when nothing is cut.
func readableBody(native nativeRead, messageID int64, body *string, subject, channelType string,
	precedents []store.WakeupPrecedentRow) (core.Value, string) {
	if body == nil {
		return core.NullValue(), ""
	}
	text := *body
	if text == "" || channelType != "conversation_mail" {
		return core.StringValue(text), ""
	}
	prior := make([]core.QuotedPrecedent, len(precedents))
	for i, p := range precedents {
		prior[i] = core.QuotedPrecedent{ID: p.ID, Subject: deref(p.Subject), Body: deref(p.Body)}
	}
	start, sourceID, ok := core.FindQuoted(text, subject, prior, len(text) >= corpsMaxBytes)
	if !ok {
		return core.StringValue(text), ""
	}
	words := len(strings.Fields(text[start:]))
	cite := native.rt.tr.M("msg.services_etat.quoted",
		core.IntParam("n", int64(words)), core.IntParam("source", sourceID), core.IntParam("id", messageID))
	kept := strings.TrimRightFunc(text[:start], unicode.IsSpace)
	return core.StringValue(kept), cite
}

// deref is a nullable text, "" when absent.
func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// imageLine is the attachment-read commands of a message's images, or null when it has none.
func imageLine(native nativeRead, images []int64) core.Value {
	if len(images) == 0 {
		return core.NullValue()
	}
	commands := make([]string, len(images))
	for i, id := range images {
		commands[i] = native.rt.tr.M("msg.services_etat.read_attachment_cmd", core.IntParam("id", id))
	}
	key := "msg.services_etat.images_many"
	if len(images) == 1 {
		key = "msg.services_etat.images_one"
	}
	return core.StringValue(native.rt.tr.T(key,
		core.IntParam("n", int64(len(images))), core.StringParam("commandes", strings.Join(commands, ", "))))
}

// displayedAuthor is the author label of a previous message: "[agent]" for an agent message, the
// owner label for the owner's, else the stored name.
func displayedAuthor(native nativeRead, name, mail, sender *string, fromOwner bool) core.Value {
	if sender != nil && containsStringCore(core.AgentSenders, *sender) {
		return core.StringValue("[agent]")
	}
	if (sender != nil && *sender == "titulaire") || (sender == nil && fromOwner) { //nolint:misspell // stored sender value, shared with Python
		return core.StringValue(native.rt.tr.T("msg.emetteur.owner_label"))
	}
	return textOrNull(name, mail)
}

// wakeupMessageValue renders one message of a wake-up show, in the reference field order.
func wakeupMessageValue(native nativeRead, msg store.WakeupMessageRow) core.Value {
	tr := native.rt.tr
	body, cite := readableBody(native, msg.ID, msg.Body, deref(msg.Subject), msg.ChannelType, msg.Precedents)
	obj := core.NewOrderedObject(
		core.Field{Key: "id", Value: core.IntValue(msg.ID)},
		core.Field{Key: "canal", Value: nullableTextValue(msg.ChannelTitle)},
		core.Field{Key: "canal_type", Value: core.StringValue(msg.ChannelType)},
		core.Field{Key: "auteur", Value: textOrNull(msg.AuthorName, msg.AuthorMail)},
		core.Field{Key: "de_titulaire", Value: core.BoolValue(msg.FromOwner)},
		core.Field{Key: "emetteur", Value: nullableTextValue(msg.Sender)},
		core.Field{Key: "etiquette", Value: agentLabel(msg.Sender)},
		core.Field{Key: "recu_paris", Value: localTextValue(msg.ReceivedAt, native.rt.loc)},
		core.Field{Key: "objet", Value: nullableTextValue(msg.Subject)},
		core.Field{Key: "statut", Value: nullableTextValue(msg.Status)},
		core.Field{Key: "urgence", Value: nullableTextValue(msg.Urgency)},
		core.Field{Key: "pieces", Value: core.BoolValue(msg.HasAttachments)},
		core.Field{Key: "sujet_id", Value: nullableIntValue(msg.TopicID)},
		core.Field{Key: "dossier_id", Value: nullableIntValue(msg.CaseID)},
		core.Field{Key: "relance_paris", Value: localTextValue(msg.FollowUpDue, native.rt.loc)},
	)
	if msg.SourceRead != nil {
		obj.Set("source_read", core.BoolValue(*msg.SourceRead))
	}
	obj.Set("corps_texte", body)
	if cite != "" {
		obj.Set("cite", core.StringValue(cite))
	}
	obj.Set("images", imageLine(native, msg.Images))
	if msg.AttachNotListed {
		obj.Set("pieces_non_listees", core.StringValue(
			tr.M("msg.services_memoire.attachments_not_listed", core.IntParam("id", msg.ID))))
	}
	previous := make([]core.Value, len(msg.Previous))
	for i, prev := range msg.Previous {
		prevBody, prevCite := readableBody(native, msg.ID, prev.Body, deref(prev.Subject), msg.ChannelType, prev.Precedents)
		entry := core.NewOrderedObject(
			core.Field{Key: "auteur", Value: displayedAuthor(native, prev.AuthorName, prev.AuthorMail, prev.Sender, prev.FromOwner)},
			core.Field{Key: "emetteur", Value: nullableTextValue(prev.Sender)},
			core.Field{Key: "recu_paris", Value: localTextValue(prev.ReceivedAt, native.rt.loc)},
			core.Field{Key: "corps_texte", Value: prevBody},
		)
		if prevCite != "" {
			entry.Set("cite", core.StringValue(prevCite))
		}
		previous[i] = core.ObjectValue(entry)
	}
	obj.Set("avant", core.ListValue(previous))
	obj.Set("liens", core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "source_message", Value: nullableTextValue(msg.RefMessage)},
		core.Field{Key: "source_conversation", Value: nullableTextValue(msg.RefConversation)},
	)))
	return core.ObjectValue(obj)
}
