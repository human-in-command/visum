// A re-read must give the same text, or the mail looks modified at the source.

package m365

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// The blanks that Go's \s does not cover: anySpace, and blank, the same without the line feed.
const (
	anySpace = `[\t-\r\x1c-\x20\x{85}\p{Z}]`
	blank    = `[\t\x0b-\r\x1c-\x20\x{85}\p{Z}]`
)

const (
	softBreak = "\x00"
	bullet    = "\x01"
	bulletEnd = "\x02"
)

var (
	structureMarks  = regexp.MustCompile(`[\x00-\x02]`)
	muteBlocks      = regexp.MustCompile(`(?is)<style\b.*?</style\s*>|<script\b.*?</script\s*>|<head\b.*?</head\s*>`)
	emojiTag        = regexp.MustCompile(`(?i)<emoji\b([^>]*)>(?:\s*</emoji\s*>)?`)
	emojiAttribute  = regexp.MustCompile(`(?i)\b(alt|title)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	lineBreakTag    = regexp.MustCompile(`(?i)<br\b[^>]*>`)
	listItemTag     = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	listItemEndTag  = regexp.MustCompile(`(?i)</li\s*>`)
	blockTag        = regexp.MustCompile(`(?i)</?(?:p|div|li|h[1-6]|tr|table|ul|ol|blockquote|pre|hr)\b[^>]*>`)
	anyTag          = regexp.MustCompile(`<[^>]+>`)
	spaceRun        = regexp.MustCompile(anySpace + `+`)
	blankRun        = regexp.MustCompile(blank + `+`)
	emptyLineBlock  = regexp.MustCompile(`^` + blank + `*\x{a0}` + blank + `*$`)
	spacedMark      = regexp.MustCompile(` *([\n\x00-\x02]) *`)
	emptyItem       = regexp.MustCompile(`\x01[\x00\n]*\x02`)
	itemStart       = regexp.MustCompile(`\x01[\x00\n]*`)
	edges           = regexp.MustCompile(`[\x00\x02]+`)
	spacedLineBreak = regexp.MustCompile(` *\n *`)
	emptyLines      = regexp.MustCompile(`\n{3,}`)
	pastedImage     = regexp.MustCompile(`(?is)<img\b[^>]*?\ssrc\s*=\s*["']cid:([^"']+)["'][^>]*>`)
)

type graphBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

func (b graphBody) isHTML() bool {
	return b.ContentType == "" || strings.EqualFold(b.ContentType, "html")
}

func (b graphBody) text() string {
	if b.isHTML() {
		return wire.TruncateRunes(plainText(b.Content), core.SourceBodyMaxRunes)
	}
	return wire.TruncateRunes(cleanLines(b.Content), core.SourceBodyMaxRunes)
}

func bodyCandidates(body graphBody) []string {
	candidates := []string{body.text()}
	if !body.isHTML() {
		return candidates
	}
	var shown []graphAttachment
	for _, found := range pastedImage.FindAllStringSubmatch(body.Content, -1) {
		shown = append(shown, graphAttachment{ContentID: found[1], Inline: true})
	}
	if len(shown) == 0 {
		return candidates
	}
	marked, _ := markPastedImages(body.Content, shown)
	if text := (graphBody{ContentType: body.ContentType, Content: marked}).text(); text != candidates[0] {
		candidates = append(candidates, text)
	}
	return candidates
}

func decideMailBody(stored string, body graphBody) (string, string) {
	candidates := bodyCandidates(body)
	if slices.Contains(candidates, stored) {
		return core.RefetchUnchanged, ""
	}
	for _, text := range candidates {
		if core.SameBody(stored, text) {
			return core.RefetchRewritten, text
		}
	}
	return core.RefetchModified, ""
}

func plainText(source string) string {
	t := structureMarks.ReplaceAllString(source, "")
	t = wire.MarkHiddenHTML(t, m365InlineTagText)
	t = muteBlocks.ReplaceAllString(t, " ")
	t = emojiTag.ReplaceAllStringFunc(t, emojiText)
	t = spaceRun.ReplaceAllString(t, " ")
	t = lineBreakTag.ReplaceAllString(t, "\n")
	t = listItemTag.ReplaceAllString(t, softBreak+bullet)
	t = listItemEndTag.ReplaceAllString(t, bulletEnd)
	t = blockTag.ReplaceAllString(t, softBreak)
	t = anyTag.ReplaceAllString(t, " ")
	t = core.UnescapeHTML(t)
	t = emptyLineBlocks(t)
	t = blankRun.ReplaceAllString(t, " ")
	t = spacedMark.ReplaceAllString(t, "${1}")
	t = emptyItem.ReplaceAllString(t, softBreak)
	t = itemStart.ReplaceAllString(t, "- ")
	t = edges.ReplaceAllString(t, softBreak)
	t = strings.ReplaceAll(t, "\n"+softBreak, "\n")
	return cleanLines(strings.ReplaceAll(t, softBreak, "\n"))
}

func emojiText(tag string) string {
	return emojiAttrsText(emojiTag.FindStringSubmatch(tag)[1])
}

func emojiAttrsText(rawAttrs string) string {
	attributes := map[string]string{}
	for _, found := range emojiAttribute.FindAllStringSubmatch(rawAttrs, -1) {
		attributes[strings.ToLower(found[1])] = cmp.Or(found[2], found[3])
	}
	if attributes["alt"] != "" {
		return attributes["alt"]
	}
	if attributes["title"] != "" {
		return "[" + attributes["title"] + "]"
	}
	return ""
}

func m365InlineTagText(name, attrs string) string {
	if name == "emoji" {
		return emojiAttrsText(attrs)
	}
	return ""
}

func emptyLineBlocks(text string) string {
	parts := strings.Split(text, softBreak)
	for i := 1; i < len(parts)-1; i++ {
		if emptyLineBlock.MatchString(parts[i]) {
			parts[i] = "\n"
		}
	}
	return strings.Join(parts, softBreak)
}

func cleanLines(text string) string {
	t := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	t = blankRun.ReplaceAllString(t, " ")
	t = spacedLineBreak.ReplaceAllString(t, "\n")
	return strings.TrimSpace(emptyLines.ReplaceAllString(t, "\n\n"))
}

func markPastedImages(source string, attachments []graphAttachment) (string, []core.SourceFile) {
	inline := map[string]graphAttachment{}
	for _, attachment := range attachments {
		cid := strings.TrimSpace(strings.Trim(attachment.ContentID, "<>"))
		if _, known := inline[cid]; cid != "" && attachment.Inline && !known {
			inline[cid] = attachment
		}
	}
	numbers, images := map[string]int{}, []core.SourceFile{}
	marked := pastedImage.ReplaceAllStringFunc(source, func(tag string) string {
		cid := strings.TrimSpace(pastedImage.FindStringSubmatch(tag)[1])
		attachment, known := inline[cid]
		if !known {
			return tag
		}
		if numbers[cid] == 0 {
			numbers[cid] = len(numbers) + 1
			image := attachment.file()
			image.Name = cmp.Or(image.Name, fmt.Sprintf("image-%d", numbers[cid]))
			images = append(images, image)
		}
		return fmt.Sprintf(" [image %d] ", numbers[cid])
	})
	return marked, images
}
