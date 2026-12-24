// Images in a mail or chat body: PNG, JPEG or GIF only, checked by first bytes.
// The seal of each image is confirmed and cannot change afterwards.
// Pure: texts and bytes in, refusals and HTML out.

package core

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
)

// Largest body image, in bytes: always sent in one request.
const InlineImageMax = MailDirectFileMax

var imagePlaceholderPattern = ignoreCase(`\[image:[ \t]*([^\]\n]+?)[ \t]*\]`)

func imageRefusal(tr *Translator, key string, params ...Param) Refusal {
	return Refusal{Code: CodeInlineImageRefused, RuleFirst: true, Rule: tr.T("msg.mail.rule_inline_images"), Reason: tr.T(key, params...)}
}

func ImagePlaceholders(text string) []string {
	names := []string{}
	for _, match := range imagePlaceholderPattern.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(names, match[1]) {
			names = append(names, match[1])
		}
	}
	return names
}

type InlineOption struct {
	Name string
	Path string
}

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

// Read from the first bytes, not the name; "" for any type other than PNG, JPEG or GIF.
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

// Same at the confirmation and at the send; "" when the image has no seal.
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

type BodyImage struct {
	Name   string
	Source string
}

func MailImageSource(contentID string) string { return "cid:" + contentID }

// n is 1-based.
func HostedImageSource(n int) string { return "../hostedContents/" + strconv.Itoa(n) + "/$value" }

func HostedImages(names []string) []BodyImage {
	out := make([]BodyImage, len(names))
	for i, name := range names {
		out[i] = BodyImage{Name: name, Source: HostedImageSource(i + 1)}
	}
	return out
}

// Escapes as Python's html.escape does, so placeholders are found in the same form.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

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

func inlineFiles(files []MailFile) []MailFile {
	out := []MailFile{}
	for _, f := range files {
		if f.IsInline() {
			out = append(out, f)
		}
	}
	return out
}

// Only body images are compared; attachments are left aside on both sides.
func SealedImageRefusals(confirmed, actual []MailFile, tr *Translator) []Refusal {
	gaps := CompareSealedFiles(inlineFiles(confirmed), inlineFiles(actual), tr)
	if len(gaps) == 0 {
		return []Refusal{}
	}
	return []Refusal{preflightRefusal(CodePreflightAttachmentsDifferent,
		tr.T("mail.images_differentes", StringParam("ecarts", strings.Join(gaps, tr.ListSeparator()))))} //nolint:misspell // name shared with Python
}

// Only body images are compared; a signature image on the draft is left aside.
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

// "" when nothing to tell. Seen is nil when the message cannot be read again: never resend.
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
