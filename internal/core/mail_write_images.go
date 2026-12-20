// The images in the body of a mail or of a chat message (ported from `assistant/noyau/mail.py` and
// `assistant/noyau/chat.py`): a placeholder `[image: NAME]` in the text and one `NAME=PATH` for each, PNG, JPEG or GIF
// only, known by their first bytes. The seal of each image is part of what is confirmed: it cannot change afterwards.
// Pure: texts and bytes in, refusals and HTML out.

package core

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
)

// InlineImageMax is the largest image of a body, in bytes: it is always sent in one request.
const InlineImageMax = MailDirectFileMax

// imagePlaceholderPattern finds the placeholders of the images (`_RE_REPERE`).
var imagePlaceholderPattern = ignoreCase(`\[image:[ \t]*([^\]\n]+?)[ \t]*\]`)

// imageRefusal is a refusal of the images in the body.
func imageRefusal(tr *Translator, key string, params ...Param) Refusal {
	return Refusal{Code: CodeInlineImageRefused, RuleFirst: true, Rule: tr.T("msg.mail.rule_inline_images"), Reason: tr.T(key, params...)}
}

// ImagePlaceholders is the names of the placeholders of a text, in order, each once (`reperes`).
func ImagePlaceholders(text string) []string {
	names := []string{}
	for _, match := range imagePlaceholderPattern.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(names, match[1]) {
			names = append(names, match[1])
		}
	}
	return names
}

// InlineOption is one image given for a placeholder.
type InlineOption struct {
	Name string
	Path string
}

// ParseInlineOptions reads the `NAME=PATH` options (`lire_inline`). One that does not read, or a name given twice, is
// refused.
func ParseInlineOptions(values []string, tr *Translator) ([]InlineOption, []Refusal) {
	options, refusals := []InlineOption{}, []Refusal{}
	for _, value := range values {
		name, file, ok := strings.Cut(value, "=")
		name, file = strings.TrimFunc(name, searchSpace), strings.TrimFunc(file, searchSpace)
		switch {
		case !ok || name == "" || file == "" || strings.ContainsAny(name, "]\n"):
			refusals = append(refusals, imageRefusal(tr, "msg.mail.inline_syntax", StringParam("valeur", value)))
		case slices.ContainsFunc(options, func(o InlineOption) bool { return o.Name == name }):
			refusals = append(refusals, imageRefusal(tr, "msg.mail.inline_duplicate", StringParam("nom", name)))
		default:
			options = append(options, InlineOption{Name: name, Path: file})
		}
	}
	return options, refusals
}

// PlaceholderRefusals refuses a placeholder without its image, and an image without its placeholder
// (`controler_reperes`).
func PlaceholderRefusals(text string, names []string, tr *Translator) []Refusal {
	placeholders, refusals := ImagePlaceholders(text), []Refusal{}
	for _, name := range placeholders {
		if !slices.Contains(names, name) {
			refusals = append(refusals, imageRefusal(tr, "msg.mail.placeholder_without_inline", StringParam("nom", name)))
		}
	}
	for _, name := range names {
		if !slices.Contains(placeholders, name) {
			refusals = append(refusals, imageRefusal(tr, "msg.mail.inline_without_placeholder", StringParam("nom", name)))
		}
	}
	return refusals
}

// ImageType is the media type of a PNG, JPEG or GIF image, read from its first bytes, "" for anything else
// (`type_image`).
func ImageType(content []byte) string {
	for _, kind := range []struct{ media, magic string }{
		{"image/png", "\x89PNG\r\n\x1a\n"}, {"image/jpeg", "\xff\xd8\xff"}, {"image/gif", "GIF87a"}, {"image/gif", "GIF89a"},
	} {
		if bytes.HasPrefix(content, []byte(kind.magic)) {
			return kind.media
		}
	}
	return ""
}

// ImageRefusals refuses an image of the body for its type or its size (`controler_image`).
func ImageRefusals(name string, content []byte, tr *Translator) []Refusal {
	param := StringParam("nom", name)
	if ImageType(content) == "" {
		return []Refusal{imageRefusal(tr, "msg.mail.inline_not_image", param)}
	}
	if size := int64(len(content)); size > InlineImageMax {
		return []Refusal{imageRefusal(tr, "msg.mail.inline_too_big", param, IntParam("taille", size), IntParam("max", InlineImageMax))}
	}
	return []Refusal{}
}

// ImageContentID is the content id of an image, drawn from its name and its seal: the same at the confirmation and at
// the send (`cid_image`). It is "" when the image has no seal, and then the image is no image of the body.
func ImageContentID(name, seal string) string {
	if !isSeal(seal) {
		return ""
	}
	digest := sealOf(name + "|" + seal)
	if digest == "" {
		return ""
	}
	return "img-" + digest[:16] + "@inline"
}

// BodyImage is an image of a body and the address the HTML calls it by.
type BodyImage struct {
	Name   string
	Source string
}

// MailImageSource is the address of an image in the body of a mail.
func MailImageSource(contentID string) string { return "cid:" + contentID }

// HostedImageSource is the address of the nth image, from one, hosted with a chat message (`source_hebergee`).
func HostedImageSource(n int) string { return "../hostedContents/" + strconv.Itoa(n) + "/$value" }

// HostedImages numbers the images of a chat message in their order (`images_hebergees`).
func HostedImages(names []string) []BodyImage {
	out := make([]BodyImage, len(names))
	for i, name := range names {
		out[i] = BodyImage{Name: name, Source: HostedImageSource(i + 1)}
	}
	return out
}

// htmlEscaper escapes a text as Python's `html.escape` does: a placeholder is searched in HTML under that form.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

// EmbedImages replaces each placeholder of an escaped HTML body by its image (`html_avec_images`). A placeholder no
// image answers to stays as it is written.
func EmbedImages(html string, images []BodyImage) string {
	byName := make(map[string]BodyImage, len(images))
	for _, image := range images {
		byName[htmlEscaper.Replace(image.Name)] = image
	}
	var out strings.Builder
	last := 0
	for _, at := range imagePlaceholderPattern.FindAllStringSubmatchIndex(html, -1) {
		image, known := byName[html[at[2]:at[3]]]
		if !known {
			continue
		}
		out.WriteString(html[last:at[0]])
		out.WriteString(`<img src="` + htmlEscaper.Replace(image.Source) + `" alt="` + htmlEscaper.Replace(image.Name) + `">`)
		last = at[1]
	}
	out.WriteString(html[last:])
	return out.String()
}

// inlineFiles is the images of the body among some files.
func inlineFiles(files []MailFile) []MailFile {
	out := []MailFile{}
	for _, f := range files {
		if f.IsInline() {
			out = append(out, f)
		}
	}
	return out
}

// SealedImageRefusals refuses a message whose images are not the ones sealed at the confirmation
// (`verifier_images_scellees`): name, size and content. Attachments are left aside on both sides.
func SealedImageRefusals(confirmed, actual []MailFile, tr *Translator) []Refusal {
	gaps := CompareSealedFiles(inlineFiles(confirmed), inlineFiles(actual), tr)
	if len(gaps) == 0 {
		return []Refusal{}
	}
	return []Refusal{preflightRefusal(CodePreflightAttachmentsDifferent,
		tr.T("mail.images_differentes", StringParam("ecarts", strings.Join(gaps, tr.ListSeparator()))))} //nolint:misspell // name shared with Python
}

// CompareDraftImages is how the images of the draft read back differ from the announced ones (`comparer_images`). The
// other images of the draft, the ones of a signature for instance, are left aside.
func CompareDraftImages(announced, draft []MailFile, tr *Translator) []string {
	gaps := []string{}
	for _, image := range announced {
		name := StringParam("nom", image.Name)
		found := false
		for _, seen := range draft {
			if image.ContentID == "" || strings.Trim(seen.ContentID, "<>") != image.ContentID {
				continue
			}
			found = true
			if !compatibleSizes(image.Size, seen.Size) {
				gaps = append(gaps, tr.T("msg.mail.size_differs", name, IntParam("annoncee", image.Size), IntParam("brouillon", seen.Size)))
			}
		}
		if !found {
			gaps = append(gaps, tr.T("msg.mail.inline_missing_in_draft", name))
		}
	}
	return gaps
}

// PostedImagesGap tells that a posted message shows fewer images than it was sent with (`ecart_images_postees`), "" when
// there is nothing to tell. Seen is nil when the message could not be read again. Nothing is ever sent twice.
func PostedImagesGap(sent int, seen *int, tr *Translator) string {
	switch {
	case sent <= 0:
		return ""
	case seen == nil:
		return tr.T("msg.chat.images_not_reread", IntParam("n", int64(sent)))
	case *seen < sent:
		return tr.T("msg.chat.images_missing_after_send", IntParam("n", int64(sent)), IntParam("vues", int64(*seen)))
	default:
		return ""
	}
}
