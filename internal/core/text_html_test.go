// Pure unit tests for MailMarkdownHTML (`assistant/noyau/texte.py:markdown_vers_html`).

package core

import "testing"

func TestMailMarkdownHTML(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		mark string
		want string
	}{
		{"empty", "", "", ""},
		{"empty with mark", "", "🤖 Assistant", "<p><strong>🤖 Assistant</strong></p>"},
		{"paragraph and line break", "Hello,\r\nLine two  \rLine three", "", "<p>Hello,<br>Line two<br>Line three</p>"},
		{"paragraphs and list", "Intro\n\n- first\n- **bold** & <tag>\n\nOutro", "", "<p>Intro</p><ul><li>first</li><li><strong>bold</strong> &amp; &lt;tag&gt;</li></ul><p>Outro</p>"},
		{"links and escaping", "See [doc](https://example.test/a&b) and [bad](javascript:alert(1))", "<Mark>", "<p><strong>&lt;Mark&gt;</strong></p><p>See <a href=\"https://example.test/a&amp;b\">doc</a> and [bad](javascript:alert(1))</p>"},
		{"list directly after paragraph", "Items:\n- one\n- *two*", "", "<p>Items:</p><ul><li>one</li><li><em>two</em></li></ul>"},
	} {
		if got := MailMarkdownHTML(tc.text, tc.mark); got != tc.want {
			t.Errorf("%s: MailMarkdownHTML(%q, %q) = %q, want %q", tc.name, tc.text, tc.mark, got, tc.want)
		}
	}
}
