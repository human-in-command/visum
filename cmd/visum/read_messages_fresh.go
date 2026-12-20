// The `message show --fresh` reading (ported from `_relire` and `_message_source` of
// `assistant/services_etat.py`, issue #485): the message is reread at its account, read-only, in
// the way the reference does it (a mail that moved is found again by its internet message id and
// read ONE more time, the moved ids taking place first). The team-channel single-message read and
// the channels of the connectors Go does not open (m365, gmail) hand the whole line to Python
// before anything else, as `attachment` does.

package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// messageFreshRead is `_relire`: the message reread at its account, as the `frais` object of the
// answer. The second answer is the exit code already written (a refusal, or the hand-over to
// Python) when the third one says the call was answered.
func messageFreshRead(ctx context.Context, native nativeRead, v *leafValues, internal string,
	message store.MessageSourceRow, storedBody string, wantJSON bool, stdout, stderr io.Writer) (core.Value, int, bool) {
	channel, conn, code, done := attachmentSource(ctx, native, v, internal, message.ChannelID, wantJSON, stdout, stderr)
	if done {
		return core.NullValue(), code, true
	}
	brut, err := readMessageAtSource(ctx, native, conn, channel, message)
	if err != nil {
		return core.NullValue(), writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	if brut == nil {
		return core.NullValue(), failCode(native, internal, "message_introuvable", //nolint:misspell // internal error code
			native.rt.tr.T("msg.services_etat.not_found_in_graph"), wantJSON, stdout, stderr), true //nolint:misspell // internal message key
	}
	return messageFreshValue(*brut, storedBody, native), 0, false
}

// messageFreshValue is the `frais` object of `_relire`: what the source says now, and whether the
// body reread is the one stored.
func messageFreshValue(brut core.SourceMessage, storedBody string, native nativeRead) core.Value {
	pieces := make([]core.Value, len(brut.Attachments))
	for i, file := range brut.Attachments {
		pieces[i] = objectOf(
			fld("id", core.StringValue(file.ID)),
			fld("nom", core.StringValue(file.Name)),  //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(file.Type)), //nolint:misspell // internal key, translated at the boundary
			fld("taille", core.IntValue(file.Size)),  //nolint:misspell // internal key, translated at the boundary
		)
	}
	images := make([]core.Value, len(brut.Images))
	for i, file := range brut.Images {
		images[i] = objectOf(
			fld("id", core.StringValue(file.ID)),
			fld("nom", core.StringValue(file.Name)),  //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(file.Type)), //nolint:misspell // internal key, translated at the boundary
			fld("taille", core.IntValue(file.Size)),  //nolint:misspell // internal key, translated at the boundary
		)
	}
	destinataires := core.NullValue() //nolint:misspell // internal key, translated at the boundary
	if brut.Recipients != nil {
		items := make([]core.Value, len(brut.Recipients))
		for i, entry := range brut.Recipients {
			items[i] = objectOf(
				fld("nom", core.StringValue(entry.Name)), //nolint:misspell // internal key, translated at the boundary
				fld("mail", core.StringValue(entry.Mail)),
				fld("role", core.StringValue(entry.Role)),
			)
		}
		destinataires = core.ListValue(items)
	}
	sansTexte := core.NullValue()
	if strings.TrimSpace(brut.Body) == "" {
		sansTexte = core.StringValue(native.rt.tr.M("msg.services_etat.no_text_source")) //nolint:misspell // internal key and message key
	}
	obj := core.NewOrderedObject(
		fld("objet", nullableTextValue(nilIfEmpty(brut.Subject))),                    //nolint:misspell // internal key, translated at the boundary
		fld("auteur", nullableTextValue(nilIfEmpty(brut.Author.Name))),               //nolint:misspell // internal key, translated at the boundary
		fld("recu_paris", localTextValue(ptrString(brut.ReceivedAt), native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
		fld("corps_texte", core.StringValue(brut.Body)),                              //nolint:misspell // internal key, translated at the boundary
		fld("pieces", core.ListValue(pieces)),                                        //nolint:misspell // internal key, translated at the boundary
		fld("images", core.ListValue(images)),                                        //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", destinataires),                                          //nolint:misspell // internal key, translated at the boundary
		fld("identique", core.BoolValue(core.SameBody(storedBody, brut.Body))),       //nolint:misspell // internal key, translated at the boundary
		fld("sans_texte", sansTexte),                                                 //nolint:misspell // internal key, translated at the boundary
	)
	if brut.Read != nil {
		obj.Set("source_read", core.BoolValue(*brut.Read))
	}
	return core.ObjectValue(obj)
}
