package lark

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

type contentCase struct {
	name      string
	raw       string
	wantText  string
	wantFiles []core.SourceFile
}

func runContentCases(t *testing.T, parse func(string) (string, []core.SourceFile), cases []contentCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, files := parse(tc.raw)
			if text != tc.wantText {
				t.Fatalf("text: got %q want %q", text, tc.wantText)
			}
			if !slices.Equal(files, tc.wantFiles) {
				t.Fatalf("files: got %+v want %+v", files, tc.wantFiles)
			}
		})
	}
}

func oneFile(id, name, mediaType string) []core.SourceFile {
	return []core.SourceFile{{ID: id, Name: name, Type: mediaType}}
}

func TestParseMessageBodyRouting(t *testing.T) {
	cases := []struct {
		name      string
		msgType   string
		raw       string
		wantText  string
		wantFiles []core.SourceFile
	}{
		{"text", "text", `{"text":"hi"}`, "hi", nil},
		{"case and spaces", "  TeXt ", `{"text":"hi"}`, "hi", nil},
		{"post", "post", `{"title":"T"}`, "T", nil},
		{"file", "file", `{"file_key":"fk","file_name":"a.pdf"}`, "[file: a.pdf]", oneFile("file:fk", "a.pdf", "application/pdf")},
		{"image", "image", `{"image_key":"ik"}`, "[image]", oneFile("image:ik", "ik.png", "image/png")},
		{"audio", "audio", `{"file_key":"ak"}`, "[audio]", oneFile("file:ak", "ak.opus", "audio/opus")},
		{"media", "media", `{"file_key":"vk"}`, "[media: vk.mp4]", oneFile("file:vk", "vk.mp4", "video/mp4")},
		{"interactive", "interactive", `{"title":"Vote"}`, "[interactive: Vote]", nil},
		{"share chat", "share_chat", `{`, "[shared chat]", nil},
		{"share user", "share_user", `{`, "[shared contact]", nil},
		{"sticker", "sticker", `{`, "[sticker]", nil},
		{"unknown", " Future ", `{`, "[lark:future]", nil},
		{"empty", "", `{"text":"hi"}`, "", nil},
		{"blank", "   ", `{"text":"hi"}`, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, files := parseMessageBody(tc.msgType, tc.raw, nil)
			if text != tc.wantText || !slices.Equal(files, tc.wantFiles) {
				t.Fatalf("got %q %+v want %q %+v", text, files, tc.wantText, tc.wantFiles)
			}
		})
	}
}

func TestParseTextContent(t *testing.T) {
	mentions := []rawMention{{Key: "@_user_1", Name: "Alex Demo"}}
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", `{"text":"hello"}`, "hello"},
		{"mention", `{"text":"@_user_1 ok"}`, "@Alex Demo ok"},
		{"unicode", `{"text":"会議 é @_user_1"}`, "会議 é @Alex Demo"},
		{"missing text", `{}`, ""},
		{"invalid json falls back to raw", `raw @_user_1`, "raw @Alex Demo"},
		{"wrong text type falls back to raw", `{"text":3}`, `{"text":3}`},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseTextContent(tc.raw, mentions); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestReplaceMentionPlaceholders(t *testing.T) {
	alex := rawMention{Key: "@_user_1", Name: "Alex"}
	sam := rawMention{Key: "@_user_10", Name: "Sam"}
	cases := []struct {
		name     string
		text     string
		mentions []rawMention
		want     string
	}{
		{"no mentions", "@_user_1", nil, "@_user_1"},
		{"repeated and multiple", "@_user_1 @_user_2 @_user_1", []rawMention{alex, {Key: "@_user_2", Name: "Lou"}}, "@Alex @Lou @Alex"},
		{"longer key listed last", "@_user_1 @_user_10", []rawMention{alex, sam}, "@Alex @Sam"},
		{"longer key listed first", "@_user_1 @_user_10", []rawMention{sam, alex}, "@Alex @Sam"},
		{"name holding a placeholder", "@_user_1 @_user_2", []rawMention{{Key: "@_user_1", Name: "x @_user_2"}, {Key: "@_user_2", Name: "Lou"}}, "@x @_user_2 @Lou"},
		{"name already prefixed and padded", "@_user_1", []rawMention{{Key: " @_user_1 ", Name: " @Alex "}}, "@Alex"},
		{"blank key or name skipped", "@_user_1 text", []rawMention{{Key: " ", Name: "Ghost"}, {Key: "@_user_1", Name: " "}}, "@_user_1 text"},
		{"duplicate key keeps first", "@_user_1", []rawMention{alex, {Key: "@_user_1", Name: "Other"}}, "@Alex"},
		{"absent key", "hello", []rawMention{alex}, "hello"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replaceMentionPlaceholders(tc.text, tc.mentions); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestReplaceMentionPlaceholdersKeepsInputOrder(t *testing.T) {
	mentions := []rawMention{{Key: "@_user_1", Name: "Alex"}, {Key: "@_user_10", Name: "Sam"}}
	want := slices.Clone(mentions)
	replaceMentionPlaceholders("@_user_10", mentions)
	if !slices.Equal(mentions, want) {
		t.Fatalf("mentions were reordered: %+v", mentions)
	}
}

func TestParsePostContent(t *testing.T) {
	parse := func(raw string) (string, []core.SourceFile) {
		return parsePostContent(raw, []rawMention{{Key: "@_user_1", Name: "Alex"}})
	}
	runContentCases(t, parse, []contentCase{
		{"malformed", `{`, "[post]", nil},
		{"empty object", `{}`, "[post]", nil},
		{"title and mention", `{"title":" Plan ","content":[[{"tag":"text","text":"@_user_1 go"}]]}`, "Plan\n@Alex go", nil},
		{"empty paragraphs skipped", `{"content":[[],[{"tag":"text","text":"  "}],[{"tag":"text","text":"一"}],[{"tag":"text","text":"二"}]]}`, "一\n二", nil},
		{"nothing readable", `{"content":[[{"tag":"hr"}]]}`, "", nil},
		{"attachments only", `{"content":[[{"tag":"img","image_key":"ik"}],[{"tag":"media","file_key":"fk"}]]}`, "[post]", []core.SourceFile{
			{ID: "image:ik", Name: "ik.png", Type: "image/png"},
			{ID: "file:fk", Name: "fk", Type: "application/octet-stream"},
		}},
	})
}

func TestDecodePostBody(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantTitle string
		wantOK    bool
	}{
		{"direct content", `{"content":[]}`, "", true},
		{"direct title", `{"title":"D"}`, "D", true},
		{"en_us before zh_cn", `{"zh_cn":{"title":"Z"},"en_us":{"title":"E"}}`, "E", true},
		{"zh_cn before ja_jp", `{"ja_jp":{"title":"J"},"zh_cn":{"title":"中"}}`, "中", true},
		{"ja_jp before others", `{"aa_aa":{"title":"A"},"ja_jp":{"title":"J"}}`, "J", true},
		{"sorted fallback", `{"fr_fr":{"title":"F"},"de_de":{"title":"G"}}`, "G", true},
		{"unreadable preferred locale skipped", `{"en_us":1,"fr_fr":{"title":"F"}}`, "F", true},
		{"wrong direct content type", `{"content":"x"}`, "", false},
		{"no readable locale", `{"a":1,"b":"x"}`, "", false},
		{"empty object", `{}`, "", false},
		{"null", `null`, "", false},
		{"array", `[]`, "", false},
		{"malformed", `{"title":`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			post, ok := decodePostBody(tc.raw)
			if ok != tc.wantOK || post.Title != tc.wantTitle {
				t.Fatalf("got %q %t want %q %t", post.Title, ok, tc.wantTitle, tc.wantOK)
			}
		})
	}
}

func TestFormatPostParagraph(t *testing.T) {
	text, files := formatPostParagraph([]postTextBlock{
		{Tag: "text", Text: " see "},
		{Tag: "img", ImageKey: "ik1"},
		{Tag: "md", Text: "**x** "},
		{Tag: "img", ImageKey: "ik2"},
	})
	if text != "see **x**" {
		t.Fatalf("text: %q", text)
	}
	want := []core.SourceFile{
		{ID: "image:ik1", Name: "ik1.png", Type: "image/png"},
		{ID: "image:ik2", Name: "ik2.png", Type: "image/png"},
	}
	if !slices.Equal(files, want) {
		t.Fatalf("files: %+v", files)
	}
	if text, files := formatPostParagraph(nil); text != "" || files != nil {
		t.Fatalf("empty paragraph: %q %+v", text, files)
	}
}

func TestAppendPostBlock(t *testing.T) {
	cases := []struct {
		name     string
		block    postTextBlock
		wantText string
		wantID   string
	}{
		{"text", postTextBlock{Tag: "text", Text: "a"}, "a", ""},
		{"md padded and upper", postTextBlock{Tag: " MD ", Text: "b"}, "b", ""},
		{"link", postTextBlock{Tag: "a", Text: "Doc", Href: "https://example.test"}, "Doc (https://example.test)", ""},
		{"at name", postTextBlock{Tag: "at", UserName: "@Alex", UserID: "ou_1"}, "@Alex", ""},
		{"at id fallback", postTextBlock{Tag: "at", UserName: " ", UserID: "ou_1"}, "@ou_1", ""},
		{"at empty", postTextBlock{Tag: "at"}, "", ""},
		{"img", postTextBlock{Tag: "img", ImageKey: " ik "}, "", "image:ik"},
		{"img unsafe key", postTextBlock{Tag: "img", ImageKey: "a/b"}, "", ""},
		{"img no key", postTextBlock{Tag: "img"}, "", ""},
		{"media", postTextBlock{Tag: "media", FileKey: "fk"}, "", "file:fk"},
		{"media unsafe key", postTextBlock{Tag: "media", FileKey: "a..b"}, "", ""},
		{"emotion ignored", postTextBlock{Tag: "emotion", Text: "x"}, "", ""},
		{"code block ignored", postTextBlock{Tag: "code_block", Text: "x"}, "", ""},
		{"hr ignored", postTextBlock{Tag: "hr"}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			file, ok := appendPostBlock(&b, tc.block)
			if b.String() != tc.wantText || file.ID != tc.wantID || ok != (tc.wantID != "") {
				t.Fatalf("got %q %+v %t", b.String(), file, ok)
			}
		})
	}
}

func TestFormatPostLink(t *testing.T) {
	cases := []struct {
		name string
		text string
		href string
		want string
	}{
		{"both", " Doc ", " https://example.test ", "Doc (https://example.test)"},
		{"same", "https://example.test", "https://example.test", "https://example.test"},
		{"text only", "Doc", " ", "Doc"},
		{"href only", "", "https://example.test", "https://example.test"},
		{"neither", " ", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatPostLink(tc.text, tc.href); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestParseFileContent(t *testing.T) {
	runContentCases(t, parseFileContent, []contentCase{
		{"named", `{"file_key":" fk ","file_name":" ../Plan.PDF "}`, "[file: Plan.PDF]", oneFile("file:fk", "Plan.PDF", "application/pdf")},
		{"name defaults to key", `{"file_key":"fk"}`, "[file: fk]", oneFile("file:fk", "fk", "application/octet-stream")},
		{"missing key", `{"file_name":"a.pdf"}`, "[file]", nil},
		{"unsafe key", `{"file_key":"a b"}`, "[file]", nil},
		{"malformed", `{`, "[file]", nil},
	})
}

func TestParseImageContent(t *testing.T) {
	runContentCases(t, parseImageContent, []contentCase{
		{"key", `{"image_key":" ik "}`, "[image]", oneFile("image:ik", "ik.png", "image/png")},
		{"missing key", `{}`, "[image]", nil},
		{"unsafe key", `{"image_key":"a?b"}`, "[image]", nil},
		{"malformed", `{`, "[image]", nil},
	})
}

func TestParseAudioContent(t *testing.T) {
	runContentCases(t, parseAudioContent, []contentCase{
		{"key with duration", `{"file_key":"ak","duration":2000}`, "[audio]", oneFile("file:ak", "ak.opus", "audio/opus")},
		{"missing key", `{}`, "[audio]", nil},
		{"unsafe key", `{"file_key":"a#b"}`, "[audio]", nil},
		{"malformed", `{`, "[audio]", nil},
	})
}

func TestParseMediaContent(t *testing.T) {
	runContentCases(t, parseMediaContent, []contentCase{
		{"default name", `{"file_key":"vk"}`, "[media: vk.mp4]", oneFile("file:vk", "vk.mp4", "video/mp4")},
		{"type follows name", `{"file_key":"vk","file_name":"still.png"}`, "[media: still.png]", oneFile("file:vk", "still.png", "image/png")},
		{"no extension", `{"file_key":"vk","file_name":"clip"}`, "[media: clip]", oneFile("file:vk", "clip", "video/mp4")},
		{"missing key", `{"file_name":"a.mp4"}`, "[media]", nil},
		{"unsafe key", `{"file_key":"a/b"}`, "[media]", nil},
		{"malformed", `{`, "[media]", nil},
	})
}

func TestParseInteractiveContent(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"header wins", `{"title":"Flat","header":{"title":{"content":" Head "}}}`, "[interactive: Head]"},
		{"flat title", `{"title":" 承認 "}`, "[interactive: 承認]"},
		{"blank titles", `{"title":" ","header":{"title":{"content":""}}}`, "[interactive card]"},
		{"elements ignored", `{"elements":[{"tag":"div","text":{"tag":"lark_md","content":"x"}}]}`, "[interactive card]"},
		{"wrong title type", `{"title":{"content":"x"}}`, "[interactive card]"},
		{"malformed", `{`, "[interactive card]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseInteractiveContent(tc.raw); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestMimeFromName(t *testing.T) {
	const fallback = "application/x-fallback"
	cases := []struct {
		name string
		file string
		want string
	}{
		{"known", "a.png", "image/png"},
		{"upper case", "A.PDF", "application/pdf"},
		{"parameters dropped", "page.html", "text/html"},
		{"no extension", "README", fallback},
		{"unknown extension", "a.visumunknown", fallback},
		{"trailing dot", "a.", fallback},
		{"empty", "", fallback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mimeFromName(tc.file, fallback); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}
