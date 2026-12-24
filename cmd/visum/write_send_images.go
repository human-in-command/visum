// The images must be those sealed at the pre-flight confirmation. After the send the posted message
// is read back: a gap is a warning, never a second send.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"os"

	"github.com/human-in-command/visum/internal/core"
)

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

func (r *sendRun) sealedImageRefusals(c *sendCheck) []core.Refusal {
	sealed, _ := core.ParseMailFilesJSON(r.declared.Attachments)
	return core.SealedImageRefusals(sealed, core.ToMailFiles(c.images), r.native.rt.tr)
}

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

// nil for a send without image.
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
