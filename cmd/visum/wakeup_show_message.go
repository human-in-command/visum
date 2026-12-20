// One message of `wakeup show` (`reveil_voir`): the short summary, then the whole text, the images, the
// attachment signals, the three messages before it and the source links.
package main

import (
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// wakeupShownMessageValue is one message, its keys in the reference's order. The text is whole, never a preview.
func wakeupShownMessageValue(m store.WakeupShownMessage, native nativeRead) core.Value {
	obj := messageSummaryObject(m.Summary, false)
	if m.Summary.FollowRule != nil {
		obj.Set("regle_suivi", followLineValue(*m.Summary.FollowRule)) //nolint:misspell // internal key, translated at the boundary
	}
	if m.Summary.SourceRead != nil {
		obj.Set("source_read", core.BoolValue(*m.Summary.SourceRead))
	}
	if len(m.Hints) > 0 {
		obj.Set("peut_etre", mergeHintsValue(m.Hints)) //nolint:misspell // internal key, translated at the boundary
	}
	setReadableBody(&obj, m.Body, m.Quote, m.Summary.ID, native)
	obj.Set("images", imagesLineValue(m.Row.Images, native))
	if m.Row.AttachNotListed {
		obj.Set("pieces_non_listees", core.StringValue(native.rt.tr.T("msg.services_memoire.attachments_not_listed", //nolint:misspell // internal key and message key
			core.IntParam("id", m.Summary.ID))))
	}
	before := make([]core.Value, len(m.Previous))
	for i, prev := range m.Previous {
		before[i] = previousMessageValue(prev, native)
	}
	obj.Set("avant", core.ListValue(before)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("liens", objectOf(               //nolint:misspell // internal key, translated at the boundary
		fld("source_message", nullableTextValue(m.Row.RefMessage)),
		fld("source_conversation", nullableTextValue(m.Row.RefConversation)),
	))
	return core.ObjectValue(obj)
}

// setReadableBody sets the text of a message and, when its quoted end was cut away, where it is.
func setReadableBody(obj *core.OrderedObject, body *string, quote *store.MessageQuoteCut, id int64, native nativeRead) {
	obj.Set("corps_texte", nullableTextValue(body)) //nolint:misspell // internal key, translated at the boundary
	if quote != nil {
		obj.Set("cite", core.StringValue(native.rt.tr.T("msg.services_etat.quoted", //nolint:misspell // internal key and message key
			core.IntParam("n", int64(quote.WordsRemoved)), core.IntParam("source", quote.SourceID),
			core.IntParam("id", id))))
	}
}

// previousMessageValue is one of the messages before a message of the wake-up.
func previousMessageValue(prev store.WakeupShownPrevious, native nativeRead) core.Value {
	author := core.NullValue()
	if prev.Label != "" {
		author = core.StringValue(prev.Label)
	}
	obj := core.NewOrderedObject(
		fld("auteur", author),                                                 //nolint:misspell // internal key, translated at the boundary
		fld("emetteur", nullableTextValue(prev.Row.Sender)),                   //nolint:misspell // internal key, translated at the boundary
		fld("recu_paris", localTextValue(prev.Row.ReceivedAt, native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
	)
	setReadableBody(&obj, prev.Body, prev.Quote, prev.Row.ID, native)
	return core.ObjectValue(obj)
}

// imagesLineValue is `ligne_images`: one command per image, null when there is none.
func imagesLineValue(images []int64, native nativeRead) core.Value {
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
	return core.StringValue(native.rt.tr.T(key, core.IntParam("n", int64(len(images))),
		core.StringParam("commandes", strings.Join(commands, ", ")))) //nolint:misspell // internal param name
}

func mergeHintsValue(hints []store.MergeHint) core.Value {
	items := make([]core.Value, len(hints))
	for i, h := range hints {
		items[i] = objectOf(
			fld("id", core.IntValue(h.ID)), fld("slug", core.StringValue(h.Slug)),
			fld("nom", core.StringValue(h.Name)),                 //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(h.Reason)),            //nolint:misspell // internal key, translated at the boundary
			fld("pour_reunir", core.StringValue(h.MergeCmd)),     //nolint:misspell // internal key, translated at the boundary
			fld("pour_ecarter", core.StringValue(h.DistinctCmd)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(items)
}
