package lark

import (
	"cmp"
	"encoding/json"
	"mime"
	"path/filepath"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func parseMessageBody(msgType, rawContent string, mentions []rawMention) (string, []core.SourceFile) {
	kind := strings.ToLower(strings.TrimSpace(msgType))
	switch kind {
	case "text":
		return parseTextContent(rawContent, mentions), nil
	case "post":
		return parsePostContent(rawContent, mentions)
	case "file":
		return parseFileContent(rawContent)
	case "image":
		return parseImageContent(rawContent)
	case "audio":
		return parseAudioContent(rawContent)
	case "media":
		return parseMediaContent(rawContent)
	case "interactive":
		return parseInteractiveContent(rawContent), nil
	case "share_chat":
		return "[shared chat]", nil
	case "share_user":
		return "[shared contact]", nil
	case "sticker":
		return "[sticker]", nil
	default:
		if kind == "" {
			return "", nil
		}
		return "[lark:" + kind + "]", nil
	}
}

func parseTextContent(rawContent string, mentions []rawMention) string {
	var body struct {
		Text string `json:"text"`
	}
	text := rawContent
	if json.Unmarshal([]byte(rawContent), &body) == nil {
		text = body.Text
	}
	return replaceMentionPlaceholders(text, mentions)
}

func replaceMentionPlaceholders(text string, mentions []rawMention) string {
	valid := make([]rawMention, 0, len(mentions))
	for _, m := range mentions {
		key := strings.TrimSpace(m.Key)
		name := strings.TrimSpace(m.Name)
		if key == "" || name == "" {
			continue
		}
		valid = append(valid, rawMention{Key: key, Name: "@" + strings.TrimPrefix(name, "@")})
	}
	slices.SortStableFunc(valid, func(a, b rawMention) int {
		return cmp.Compare(len(b.Key), len(a.Key))
	})
	pairs := make([]string, 0, 2*len(valid))
	for _, m := range valid {
		pairs = append(pairs, m.Key, m.Name)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

type postLocaleBody struct {
	Title   string            `json:"title"`
	Content [][]postTextBlock `json:"content"`
}

type postTextBlock struct {
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Href     string `json:"href"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	ImageKey string `json:"image_key"`
	FileKey  string `json:"file_key"`
}

func parsePostContent(rawContent string, mentions []rawMention) (string, []core.SourceFile) {
	post, ok := decodePostBody(rawContent)
	if !ok {
		return "[post]", nil
	}
	var lines []string
	if title := strings.TrimSpace(post.Title); title != "" {
		lines = append(lines, title)
	}
	var files []core.SourceFile
	for _, para := range post.Content {
		line, paraFiles := formatPostParagraph(para)
		if line != "" {
			lines = append(lines, line)
		}
		files = append(files, paraFiles...)
	}
	text := replaceMentionPlaceholders(strings.Join(lines, "\n"), mentions)
	if text == "" && len(files) > 0 {
		text = "[post]"
	}
	return text, files
}

func formatPostParagraph(para []postTextBlock) (string, []core.SourceFile) {
	var b strings.Builder
	var files []core.SourceFile
	for _, elem := range para {
		if file, ok := appendPostBlock(&b, elem); ok {
			files = append(files, file)
		}
	}
	return strings.TrimSpace(b.String()), files
}

func appendPostBlock(b *strings.Builder, elem postTextBlock) (core.SourceFile, bool) {
	switch strings.ToLower(strings.TrimSpace(elem.Tag)) {
	case "text", "md":
		b.WriteString(elem.Text)
	case "a":
		b.WriteString(formatPostLink(elem.Text, elem.Href))
	case "at":
		if label := cmp.Or(strings.TrimSpace(elem.UserName), strings.TrimSpace(elem.UserID)); label != "" {
			b.WriteString("@" + strings.TrimPrefix(label, "@"))
		}
	case "img":
		if key := strings.TrimSpace(elem.ImageKey); isValidID(key) {
			return core.SourceFile{
				ID:   "image:" + key,
				Name: wire.SafeFileName(key + ".png"),
				Type: "image/png",
			}, true
		}
	case "media":
		if key := strings.TrimSpace(elem.FileKey); isValidID(key) {
			return core.SourceFile{
				ID:   "file:" + key,
				Name: wire.SafeFileName(key),
				Type: "application/octet-stream",
			}, true
		}
	}
	return core.SourceFile{}, false
}

func formatPostLink(rawText, rawHref string) string {
	t := strings.TrimSpace(rawText)
	h := strings.TrimSpace(rawHref)
	switch {
	case t != "" && h != "" && t != h:
		return t + " (" + h + ")"
	case t != "":
		return t
	default:
		return h
	}
}

func decodePostBody(rawContent string) (postLocaleBody, bool) {
	var rawMap map[string]json.RawMessage
	if json.Unmarshal([]byte(rawContent), &rawMap) != nil || len(rawMap) == 0 {
		return postLocaleBody{}, false
	}
	if _, hasContent := rawMap["content"]; hasContent {
		var direct postLocaleBody
		if json.Unmarshal([]byte(rawContent), &direct) == nil {
			return direct, true
		}
	}
	if _, hasTitle := rawMap["title"]; hasTitle {
		var direct postLocaleBody
		if json.Unmarshal([]byte(rawContent), &direct) == nil {
			return direct, true
		}
	}
	for _, preferred := range []string{"en_us", "zh_cn", "ja_jp"} {
		if encoded, exists := rawMap[preferred]; exists {
			var locale postLocaleBody
			if json.Unmarshal(encoded, &locale) == nil {
				return locale, true
			}
		}
	}
	keys := make([]string, 0, len(rawMap))
	for k := range rawMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var locale postLocaleBody
		if json.Unmarshal(rawMap[k], &locale) == nil {
			return locale, true
		}
	}
	return postLocaleBody{}, false
}

func parseFileContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		FileKey  string `json:"file_key"`
		FileName string `json:"file_name"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[file]", nil
	}
	key := strings.TrimSpace(body.FileKey)
	if !isValidID(key) {
		return "[file]", nil
	}
	name := wire.SafeFileName(cmp.Or(strings.TrimSpace(body.FileName), key))
	file := core.SourceFile{
		ID:   "file:" + key,
		Name: name,
		Type: mimeFromName(name, "application/octet-stream"),
	}
	return "[file: " + name + "]", []core.SourceFile{file}
}

func parseImageContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		ImageKey string `json:"image_key"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[image]", nil
	}
	key := strings.TrimSpace(body.ImageKey)
	if !isValidID(key) {
		return "[image]", nil
	}
	file := core.SourceFile{
		ID:   "image:" + key,
		Name: wire.SafeFileName(key + ".png"),
		Type: "image/png",
	}
	return "[image]", []core.SourceFile{file}
}

func parseAudioContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		FileKey string `json:"file_key"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[audio]", nil
	}
	key := strings.TrimSpace(body.FileKey)
	if !isValidID(key) {
		return "[audio]", nil
	}
	file := core.SourceFile{
		ID:   "file:" + key,
		Name: wire.SafeFileName(key + ".opus"),
		Type: "audio/opus",
	}
	return "[audio]", []core.SourceFile{file}
}

func parseMediaContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		FileKey  string `json:"file_key"`
		FileName string `json:"file_name"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[media]", nil
	}
	key := strings.TrimSpace(body.FileKey)
	if !isValidID(key) {
		return "[media]", nil
	}
	name := wire.SafeFileName(cmp.Or(strings.TrimSpace(body.FileName), key+".mp4"))
	file := core.SourceFile{
		ID:   "file:" + key,
		Name: name,
		Type: mimeFromName(name, "video/mp4"),
	}
	return "[media: " + name + "]", []core.SourceFile{file}
}

func parseInteractiveContent(rawContent string) string {
	var card struct {
		Title  string `json:"title"`
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
	}
	if json.Unmarshal([]byte(rawContent), &card) == nil {
		if title := cmp.Or(strings.TrimSpace(card.Header.Title.Content), strings.TrimSpace(card.Title)); title != "" {
			return "[interactive: " + title + "]"
		}
	}
	return "[interactive card]"
}

func mimeFromName(name, fallback string) string {
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		if guessed := mime.TypeByExtension(ext); guessed != "" {
			mediaType, _, err := mime.ParseMediaType(guessed)
			if err == nil && mediaType != "" {
				return mediaType
			}
		}
	}
	return fallback
}
