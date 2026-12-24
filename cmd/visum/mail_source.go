// The native `mail search` and `mail thread` commands (ported from `cmd_chercher` and `cmd_fil` of
// `assistant/services_mail.py`, issue #478): both read at the source connector, read-only. The
// purely local failures (unknown message, a thread the base never knew) are answered first, as the
// reference answers them before its connector; unknown or trial-locked connectors and missing
// abilities are refused natively by name.

package main

import (
	"context"
	"errors"
	"io"
	"math"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// mailFiltersOf reads the routing options of the source mail reads (the reference's mail filters).
func mailFiltersOf(v *leafValues) core.AccountFilter {
	return core.AccountFilter{
		Space:     v.text("espace"),      //nolint:misspell // internal dest name
		Category:  v.choice("categorie"), //nolint:misspell // internal dest name and stored values
		Account:   v.text("compte"),      //nolint:misspell // internal dest name
		Tool:      v.text("outil"),       //nolint:misspell // internal dest name
		Connector: v.text("connecteur"),  //nolint:misspell // internal dest name
	}
}

// mailFilterOptions are the routing options every source mail read declares.
func mailFilterOptions() []optDecl {
	return []optDecl{
		{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
		{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest names
		{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
		{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
		{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                            //nolint:misspell // internal dest name
	}
}

// searchMaxOfArg is the --max of `mail search`: the reference's `args.get("max") or 20`, so a
// missing or zero value reads 20. The int64 is bounds-checked before the int cast.
func searchMaxOfArg(v *leafValues) int {
	if n, ok := v.intValue("max"); ok && n != 0 {
		if n > math.MaxInt32 {
			return math.MaxInt32
		}
		if n < math.MinInt32 {
			return math.MinInt32
		}
		return int(n)
	}
	return 20
}

// mailSearchVerb answers `mail search` natively: the search runs at every source account the filters keep that
// searches mails (#646), the hits merged newest first and capped by --max, each one naming its account and shown
// as a one-line source preview (secrets masked), never a whole body.
func mailSearchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	targets, err := sourceReadTargets(ctx, native, mailFiltersOf(v))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	limit := searchMaxOfArg(v)
	anyoneSealed, err := native.db.AnyoneSealed(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	var reads core.AccountReads
	var hits []core.SearchHit
	accounts := []core.Value{}
	providers := []string{}
	lacking, leftOut := "", false
	for _, target := range targets {
		conn, err := openTrialConnector(ctx, native, target.Provider, target.Account)
		if err != nil {
			reads.Fail(targetSlug(target), err)
			continue
		}
		searcher, ok := conn.(core.ConnectorMailSearch)
		if !ok {
			if lacking == "" {
				lacking = target.Provider
			}
			continue
		}
		found, err := searcher.SearchMail(ctx, v.pos(0), core.SourceSearchAsk(limit, anyoneSealed))
		if err != nil {
			reads.Fail(targetSlug(target), err)
			continue
		}
		found, sealed, err := unsealedSourceMails(ctx, native, found)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		leftOut = leftOut || sealed
		reads.Succeed()
		accounts = append(accounts, core.StringValue(targetSlug(target)))
		if !slices.Contains(providers, target.Provider) {
			providers = append(providers, target.Provider)
		}
		for i := range found {
			hits = append(hits, core.SearchHit{Account: targetSlug(target), Provider: target.Provider, Message: found[i]})
		}
	}
	if reads.NoneCapable() && lacking != "" {
		return mailCapabilityFailure(native, internal, lacking, "chercher_mails", //nolint:misspell // capability key
			wantJSON, stdout, stderr)
	}
	if err := reads.Failure(native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	hits = core.MergeSearchHits(hits, limit)
	results := make([]core.Value, len(hits))
	for i := range hits {
		preview := sourcePreviewValue(ctx, native, &hits[i].Message, false).Object
		preview.Set("compte", core.StringValue(hits[i].Account)) //nolint:misspell // internal key, translated at the boundary
		preview.Set("connecteur", core.StringValue(hits[i].Provider))
		results[i] = core.ObjectValue(preview)
	}
	// one connector name for the whole answer only when every account read shares it
	connector := core.NullValue()
	if len(providers) == 1 {
		connector = core.StringValue(providers[0])
	}
	data := objectOf(
		fld("requete", core.StringValue(v.pos(0))), //nolint:misspell // internal key, translated at the boundary
		fld("connecteur", connector),
		fld("comptes", core.ListValue(accounts)),  //nolint:misspell // internal key, translated at the boundary
		fld("resultats", core.ListValue(results)), //nolint:misspell // internal key, translated at the boundary
	)
	warnings := accountReadWarnings(native, reads)
	if leftOut {
		warnings = append(warnings, native.rt.tr.T("msg.services_mail.sealed_left_out")) //nolint:misspell // message key
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// mailCapabilityFailure is the refusal of a connector without the asked ability
// (`registre.capacite`): a non-retryable refusal naming the connector and the ability in words.
func mailCapabilityFailure(native nativeRead, internal, provider, ability string, wantJSON bool,
	stdout, stderr io.Writer) int {
	reason := core.CapabilityMissingReason(provider, ability, native.rt.tr)
	return failCode(native, internal, core.CodeUnsupportedCapability, reason, wantJSON, stdout, stderr)
}

// mailSourceOfChannel resolves which connector and account read one channel's mails
// (`connecteurs.source_du_canal`): the channel's own account, else the default source. An account
// nothing designates is an error, never a read at someone else's.
func mailSourceOfChannel(ctx context.Context, native nativeRead, channel *store.PreflightChannel) (core.SourceChoice, error) {
	return resolveChannelSource(ctx, native, channel.System, channel.AccountID)
}

// mailThreadVerb answers `mail thread` natively: the whole thread of one known mail, read at its
// channel's source, each message shown whole (body, recipients, attachments).
func mailThreadVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	id, _ := v.intValue("message") // required, already validated by the parser
	row, err := native.db.MailThreadMessage(ctx, id)
	if err != nil {
		return mailThreadLookupFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	channel, err := native.db.PreflightChannelOf(ctx, row.ChannelID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if channel == nil || channel.Type != core.ChannelMail {
		reason := native.rt.tr.T("msg.services_mail.not_a_mail", core.IntParam("id", id), //nolint:misspell // message key
			core.StringParam("type", channelTypeOf(channel)))
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	if row.MessageRef == "" {
		return failUsage(native, internal, native.rt.tr.T("msg.services_mail.no_remote_id_reply", //nolint:misspell // message key
			core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	if row.ConversationRef == "" {
		return failUsage(native, internal, native.rt.tr.T("msg.services_mail.no_known_thread", //nolint:misspell // message key
			core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	choice, err := mailSourceOfChannel(ctx, native, channel)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	conn, err := openTrialConnector(ctx, native, choice.Provider, choice.Account)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	reader, ok := conn.(core.ConnectorConversations)
	if !ok {
		return mailCapabilityFailure(native, internal, choice.Provider, "lire_conversation", //nolint:misspell // capability key
			wantJSON, stdout, stderr)
	}
	read, err := reader.ReadConversation(ctx, core.ChatQuery{Ref: row.ConversationRef})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	read, sealed, err := unsealedSourceMails(ctx, native, read)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	var warnings []string
	if sealed {
		warnings = []string{native.rt.tr.T("msg.services_mail.sealed_left_out")} //nolint:misspell // message key
	}
	messages := make([]core.Value, len(read))
	for i := range read {
		messages[i] = sourcePreviewValue(ctx, native, &read[i], true)
	}
	data := objectOf(
		fld("message", core.IntValue(id)),
		fld("connecteur", core.StringValue(channel.System)),
		fld("messages", core.ListValue(messages)),
	)
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// mailThreadLookupFailure answers a missing message row with the reference's refusal.
func mailThreadLookupFailure(native nativeRead, internal string, id int64, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrMessageNotFound) {
		reason := native.rt.tr.T("msg.services_envoi.message_not_found", core.IntParam("id", id))  //nolint:misspell // message key
		return failCode(native, internal, "message_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// channelTypeOf is the type of a channel, "" for a row that is not there.
func channelTypeOf(channel *store.PreflightChannel) string {
	if channel == nil {
		return ""
	}
	return channel.Type
}

// sourcePreviewValue is `_apercu_source`: one message read at the source, as `mail search` and
// `mail thread` show it. Without entire, a one-line excerpt of a masked body; with it, the whole
// body, the recipients and the attachments — a provider that only says the mail has some shows the
// ones already known here, else a note, never an empty list.
func sourcePreviewValue(ctx context.Context, native nativeRead, m *core.SourceMessage, entire bool) core.Value {
	local, err := native.db.MessageIDByRef(ctx, m.Ref)
	if err != nil {
		local = nil
	}
	obj := core.NewOrderedObject(
		fld("message_id", int64PtrValue(local)),
		fld("ref_message", core.StringValue(m.Ref)),                               //nolint:misspell // internal key, translated at the boundary
		fld("ref_conversation", nullableTextValue(nilIfEmpty(m.ConversationRef))), //nolint:misspell // internal key
		fld("auteur", nullableTextValue(nilIfEmpty(m.Author.Name))),               //nolint:misspell // internal key
		fld("mail", nullableTextValue(nilIfEmpty(m.Author.Mail))),
		fld("recu_le", nullableTextValue(nilIfEmpty(m.ReceivedAt))), //nolint:misspell // internal key
		fld("objet", nullableTextValue(nilIfEmpty(m.Subject))),      //nolint:misspell // internal key
	)
	if !entire {
		obj.Set("extrait", core.StringValue(core.PreviewText(core.MaskSecrets(m.Body), 220))) //nolint:misspell // internal key; 220 is the reference's excerpt length
		return core.ObjectValue(obj)
	}
	obj.Set("corps_texte", core.StringValue(m.Body))              //nolint:misspell // internal key, translated at the boundary
	obj.Set("destinataires", sourceRecipientsValue(m.Recipients)) //nolint:misspell // internal key, translated at the boundary
	appendThreadPieces(ctx, native, &obj, m, local)
	return core.ObjectValue(obj)
}

// appendThreadPieces is `_pieces_du_fil`: the attachments of one message read in its thread. A
// provider that only says the mail has some shows the ones already known here, else a note; never
// an empty list.
func appendThreadPieces(ctx context.Context, native nativeRead, obj *core.OrderedObject,
	m *core.SourceMessage, local *int64) {
	knownCount := len(m.Attachments) + len(m.Images)
	if !core.AttachmentsToList(m.HasAttachments, knownCount) {
		obj.Set("pieces", sourceFilesValue(m.Attachments)) //nolint:misspell // internal key, translated at the boundary
		return
	}
	if local == nil {
		obj.Set("pieces", core.NullValue())                                                                            //nolint:misspell // internal key, translated at the boundary
		obj.Set("pieces_non_listees", core.StringValue(native.rt.tr.T("msg.services_mail.attachments_not_collected"))) //nolint:misspell // internal key

		return
	}
	known, err := native.db.KnownThreadPieces(ctx, *local)
	if err != nil || len(known) == 0 {
		obj.Set("pieces", core.NullValue())                                                                          //nolint:misspell // internal key, translated at the boundary
		obj.Set("pieces_non_listees", core.StringValue(native.rt.tr.M("msg.services_memoire.attachments_not_listed", //nolint:misspell // internal key
			core.IntParam("id", *local))))
		return
	}
	values := make([]core.Value, len(known))
	for i, piece := range known {
		values[i] = objectOf(
			fld("id", core.IntValue(piece.ID)),
			fld("nom", nullableTextValue(piece.Name)),  //nolint:misspell // internal key
			fld("type", nullableTextValue(piece.Type)), //nolint:misspell // internal key
			fld("taille", int64PtrValue(piece.Size)),   //nolint:misspell // internal key
		)
	}
	obj.Set("pieces", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
}

// sourceFilesValue is a list of source attachments, with the reference's keys, null when the
// source named none.
func sourceFilesValue(files []core.SourceFile) core.Value {
	if len(files) == 0 {
		return core.NullValue()
	}
	values := make([]core.Value, len(files))
	for i, file := range files {
		values[i] = objectOf(
			fld("id", core.StringValue(file.ID)),
			fld("nom", nullableTextValue(nilIfEmpty(file.Name))), //nolint:misspell // internal key
			fld("type", core.StringValue(file.Type)),
			fld("taille", core.IntValue(file.Size)), //nolint:misspell // internal key
		)
	}
	return core.ListValue(values)
}

// recipientsValue is the recipients of a source mail, "" names kept as null, none as null.
func sourceRecipientsValue(recipients []core.SourceRecipient) core.Value {
	if len(recipients) == 0 {
		return core.NullValue()
	}
	values := make([]core.Value, len(recipients))
	for i, r := range recipients {
		values[i] = objectOf(
			fld("nom", nullableTextValue(nilIfEmpty(r.Name))), //nolint:misspell // internal key
			fld("mail", nullableTextValue(nilIfEmpty(r.Mail))),
		)
	}
	return core.ListValue(values)
}
