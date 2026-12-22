package core

import (
	"errors"
	"strings"
	"testing"
)

func TestTextWarnings(t *testing.T) {
	tr := testTranslator(t)
	long := strings.Repeat("word ", 90)
	for _, c := range []struct {
		name, text string
		want       int
	}{
		{"a plain text", "See you at three.", 0},
		{"a disclaimer", "Hello. En tant qu'assistant, I cannot say.", 1},
		{"a language model", "I am a modèle de langage.", 1},
		{"uppercase language model", "MODÈLE DE LANGAGE.", 1},
		{"a disclaimer blocked by trailing unicode letter", "modèle de langageé", 0},
		{"a disclaimer blocked by leading unicode letter", "émodèle de langage", 0},
		{"a disclaimer blocked by underscore", "modele de langage_", 0},
		{"leading unicode letter before en tant qu", "éen tant qu'assistant, bonjour.", 0},
		{"trailing unicode letter after assistant still matches python", "en tant qu'assistanté", 1},
		{"trailing unicode letter after intelligence still matches python", "en tant qu'intelligenceé", 1},
		{"en tant qu ia with punctuation", "en tant qu'ia!", 1},
		{"en tant qu ia blocked by unicode letter", "en tant qu'iaé", 0},
		{"je suis un assistant blocked by leading unicode letter", "éje suis un assistant", 0},
		{"je suis une ia with punctuation", "je suis une ia.", 1},
		{"je suis une ia blocked by unicode letter", "je suis une iaé", 0},
		{"en tant qu does not cross newline", "en tant qu\nassistant", 0},
		{"a long single block", long, 1},
		{"a long text in lines", strings.TrimSpace(long) + "\nSecond line", 0},
	} {
		if got := TextWarnings(c.text, tr); len(got) != c.want {
			t.Errorf("%s: %d warnings %v, want %d", c.name, len(got), got, c.want)
		}
	}
}

func TestCheckMessageText(t *testing.T) {
	tr := testTranslator(t)
	if _, _, err := CheckMessageText(MessageText{Text: " \n "}, tr); err == nil {
		t.Fatal("an empty text must be refused")
	}
	text, _, err := CheckMessageText(MessageText{Text: "  Hi \r\n", Mark: "ninja"}, tr)
	if err != nil || text != "Hi" {
		t.Fatalf("text = %q, %v", text, err)
	}
	_, _, err = CheckMessageText(MessageText{Text: DefaultMarkText + " Hi", Mark: "ninja"}, tr)
	var refusals *RefusalsError
	if !errors.As(err, &refusals) || refusals.Refusals[0].Code != "marque_manuelle" {
		t.Fatalf("a text that starts with the mark of the tool is refused, got %v", err)
	}
	if _, _, err := CheckMessageText(MessageText{Text: DefaultMarkText + " Hi", Mark: MarkMarquee}, tr); err != nil {
		t.Fatalf("a marked mode lets the mark be, got %v", err)
	}
}

func TestCheckMessageContent(t *testing.T) {
	tr := testTranslator(t)
	if _, err := CheckMessageContent("Hello", ContentTargetChat, "", []string{"nothing"}, tr); err == nil {
		t.Fatal("an unknown override is an error")
	}
	_, err := CheckMessageContent("Hello \\n there", ContentTargetChat, "", nil, tr)
	var refusals *RefusalsError
	if !errors.As(err, &refusals) || !strings.HasPrefix(refusals.Refusals[0].Code, "contenu_bloque:") {
		t.Fatalf("a blocking finding is a refusal, got %v", err)
	}
	outcome, err := CheckMessageContent("Hello \\n there", ContentTargetChat, "", []string{ContentLiteralEscape}, tr)
	if err != nil || len(outcome.Used) != 1 || len(outcome.Warnings) == 0 {
		t.Fatalf("an override lets the text go with a warning, got %+v %v", outcome, err)
	}
}

func TestRenderMessage(t *testing.T) {
	tr := testTranslator(t)
	html := RenderMessage("Hello *there*", MessageDelivery{Mark: "ninja"}, tr)
	if len(html.Refusals) != 0 || html.Fields[0].Key != "html" || html.Fields[1].Key != "html_teams" ||
		html.Fields[3].Key != "limite_html_octets" {
		t.Fatalf("html rendering = %+v", html)
	}
	plain := RenderMessage("Hello", MessageDelivery{Mark: MarkMarquee, Plain: true, Limit: 10}, tr)
	if len(plain.Refusals) != 1 || plain.Refusals[0].Code != CodeMessageTooLong {
		t.Fatalf("a marked text over the limit is refused, got %+v", plain.Refusals)
	}
	if !strings.HasPrefix(plain.Fields[0].Value.Text, DefaultMarkText) {
		t.Fatalf("plain text carries the mark: %q", plain.Fields[0].Value.Text)
	}
	huge := RenderMessage(strings.Repeat("a", TeamsHTMLLimit+1), MessageDelivery{Mark: "ninja"}, tr)
	if len(huge.Refusals) != 1 {
		t.Fatalf("a message over the Teams limit is refused, got %+v", huge.Refusals)
	}
}

// TestRefusalShapeInTheEnvelope checks a refusal before the envelope translates it: the rule keeps its internal key.
func TestRefusalShapeInTheEnvelope(t *testing.T) {
	excerpt, position := "a \\n b", 2
	cases := []struct {
		name    string
		refusal Refusal
		want    string
	}{
		{"plain", Refusal{Code: "preflight_expire", Reason: "r", Rule: "x"}, `{"code": "preflight_expired", "reason": "r", "regle": "x"}`},
		{"rule first, with messages", Refusal{Code: CodeConversationMoved, Reason: "r", Rule: "x", RuleFirst: true, Messages: []string{"m1"}},
			`{"code": "discussion_a_bouge", "regle": "x", "reason": "r", "messages": ["m1"]}`},
		{"no message listed is no key", Refusal{Code: "owner_wrote", Reason: "r", RuleFirst: true}, `{"code": "owner_wrote", "regle": null, "reason": "r"}`},
		{"with its place in the text", Refusal{Code: "contenu_bloque:literal_escape", Reason: "r", Rule: "x", Excerpt: &excerpt, Position: &position},
			`{"code": "content_blocked:literal_escape", "reason": "r", "regle": "x", "excerpt": "a \\n b", "position": 2}`},
	}
	for _, c := range cases {
		got, err := PythonJSON(refusalValue(c.refusal))
		if err != nil || got != c.want {
			t.Errorf("%s: %s (%v)\nwant %s", c.name, got, err, c.want)
		}
	}
}
