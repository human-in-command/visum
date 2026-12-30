// The `--fresh` reread is read-only; a moved mail is found again by its internet message id and read ONE more time.

package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func messageFreshRead(ctx context.Context, native nativeRead, v *leafValues, internal string,
	message store.MessageSourceRow, wantJSON bool, stdout, stderr io.Writer) (*core.SourceMessage, int, bool) {
	channel, conn, code, done := attachmentSource(ctx, native, v, internal, message.ChannelID, wantJSON, stdout, stderr)
	if done {
		return nil, code, true
	}
	brut, err := readMessageAtSource(ctx, native, conn, channel, message)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	if brut == nil {
		return nil, failCode(native, internal, "message_introuvable", //nolint:misspell // internal error code
			native.rt.tr.T("msg.services_etat.not_found_in_graph"), wantJSON, stdout, stderr), true //nolint:misspell // internal message key
	}
	return brut, 0, false
}

func messageFreshShown(ctx context.Context, native nativeRead, brut core.SourceMessage, storedBody string) (
	core.Value, []string, error) {
	shown, warnings, err := shownSourceRecipients(ctx, native, []core.SourceMessage{brut})
	if err != nil {
		return core.NullValue(), nil, err
	}
	return messageFreshValue(shown[0], storedBody, native), warnings, nil
}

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
