// The inline images of the native `send` (ported from `inspecter_images_message`, `html_avec_images`,
// `images_pour_connecteur` and `relecture_images` of `assistant/services_envoi.py`): `--inline NAME=PATH` answers an
// `[image: NAME]` placeholder of the text, each file checked as an image of a mail is, then numbered for the hosted
// contents of the chat message. A connector without chat images, and a mail, refuse any image. The images must be the
// ones sealed at the confirmation of the pre-flight; after the send, the posted message is read back for them, a gap
// being a warning and never a second send.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"os"

	"github.com/human-in-command/visum/internal/core"
)

// inspectImages reads the inline images of the send and answers their refusals (`inspecter_images_message`, then the
// refusal of an image in a mail). The images that passed are kept with their contents.
func (r *sendRun) inspectImages(c *sendCheck) []core.Refusal {
	values := r.v.all("inline")
	if len(values) == 0 {
		return nil
	}
	tr := r.native.rt.tr
	home, _ := os.UserHomeDir()
	forbidden := mailForbiddenExtensions(r.native.conf)
	options, refusals := core.ParseInlineOptions(values, tr)
	images := []core.InspectedAttachment{}
	contents := map[string][]byte{}
	for _, option := range options {
		item, content, failed := inspectLocalAttachment(option.Path, forbidden, false, home, tr)
		if len(failed) == 0 {
			failed = core.ImageRefusals(option.Name, content, tr)
		}
		if len(failed) > 0 {
			refusals = append(refusals, failed...)
			continue
		}
		item.Name, item.MIME = option.Name, core.ImageType(content)
		item.ContentID = core.ImageContentID(option.Name, item.Seal)
		images = append(images, item)
		contents[option.Name] = content
	}
	caps := r.connector.Capabilities()
	if len(images) > 0 && (caps.PlainTextOnly || !caps.ChatImages) {
		refusals = append(refusals, core.ChatInlineUnsupportedRefusal(cmp.Or(caps.Label, caps.Source), tr))
	}
	c.images, c.imageContents = core.NumberHostedImages(images), contents
	if len(c.images) > 0 && c.target == core.TargetMail {
		refusals = append(refusals, core.Refusal{Code: core.CodeInlineImageRefused, RuleFirst: true,
			Rule: tr.T("msg.mail.rule_inline_images"), Reason: tr.M("msg.services_envoi.inline_mail_use_mail_commands")})
	}
	return refusals
}

// sealedImageRefusals refuses images other than the ones sealed at the confirmation of the pre-flight
// (`verifier_images_scellees`). The stored files were read when the pre-flight was chosen.
func (r *sendRun) sealedImageRefusals(c *sendCheck) []core.Refusal {
	sealed, _ := core.ParseMailFilesJSON(r.declared.Attachments)
	return core.SealedImageRefusals(sealed, core.ToMailFiles(c.images), r.native.rt.tr)
}

// outgoingImages are the images the connector hosts with the message (`images_pour_connecteur`), in their order.
func outgoingImages(c *sendCheck) []core.OutgoingFile {
	if len(c.images) == 0 {
		return nil
	}
	out := make([]core.OutgoingFile, len(c.images))
	for i, image := range c.images {
		out[i] = core.OutgoingFile{Name: image.Name, Type: image.MIME, ContentID: image.TemporaryID,
			Content: c.imageContents[image.Name]}
	}
	return out
}

// imagesCheck is what the posted message shows of the images (`relecture_images`), nil for a send without image. A
// gap is a warning.
func (r *sendRun) imagesCheck(c *sendCheck, receipt core.WriteReceipt) *core.Value {
	if len(c.images) == 0 {
		return nil
	}
	check, gap := core.PostedImagesCheck(len(c.images), receipt.HostedImages, r.native.rt.tr)
	if gap != "" {
		r.warnings = append(r.warnings, gap)
	}
	return &check
}
