package core

import (
	"strings"
	"testing"
)

// TestMessageHTMLAsPythonWritesIt holds texts and the HTML `html_message` of Python gives them (taken from Python).
func TestMessageHTMLAsPythonWritesIt(t *testing.T) {
	for _, c := range []struct{ text, mark, markedText, want string }{
		{"Hello **bold** and *it* and a [link](https://x.test/a?b=1&c=2).", "ninja", "",
			"Hello <strong>bold</strong> and <em>it</em> and a <a href=\"https://x.test/a?b=1&amp;c=2\">link</a>.<br>"},
		{"Hello <script>alert('x')</script> & \"q\"", "ninja", "",
			"Hello &lt;script&gt;alert(&#x27;x&#x27;)&lt;/script&gt; &amp; &quot;q&quot;<br>"},
		{"[bad](javascript:alert(1)) and [ok](mailto:a@b.test)", "ninja", "",
			"[bad](javascript:alert(1)) and <a href=\"mailto:a@b.test\">ok</a><br>"},
		{"2*3*4 and snake_case_word and *x*", "ninja", "",
			"2*3*4 and snake_case_word and <em>x</em><br>"},
		{"- one\n- two\n  - nested\n    - deeper\n- three\n\ntext", "ninja", "",
			"<ul><li>one</li><li>two<ul><li>nested<ul><li>deeper</li></ul></li></ul></li><li>three</li></ul>text<br>"},
		{"# Title\n\n## Sub\n\n#### Four ##\nbody\n---\nend", "ninja", "",
			"<h1>Title</h1><h2>Sub</h2><h3>Four</h3>body<hr>end<br>"},
		{"> quoted **b**\n> second\nafter", "ninja", "",
			"<blockquote>quoted <strong>b</strong><br>second<br></blockquote>after<br>"},
		{"| a | b |\n|---|---|\n| 1 | x\\|y |\n| 2 |\nnext", "ninja", "",
			"<table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>x|y</td></tr><tr><td>2</td><td></td></tr></table>next<br>"},
		{"line one\nline two\n\nline four", "ninja", "",
			"line one<br>line two<br><br>line four<br>"},
		{"Hi there", "marquee", "",
			"<b>🤖 Assistant</b><br><br>Hi there<br>"},
		{"\n\n🤖 Assistant\nHi there", "marquee", "",
			"<b>🤖 Assistant</b><br><br>Hi there<br>"},
		{"Hi", "marquee", "[Bot] <x>",
			"<b>[Bot] &lt;x&gt;</b><br><br>Hi<br>"},
		{"", "ninja", "",
			"<br>"},
		{"a\r\nb\rc", "ninja", "",
			"a<br>b<br>c<br>"},
	} {
		mark := c.mark
		if mark == "marquee" {
			mark = MarkMarquee
		}
		if got := MessageHTML(c.text, mark, c.markedText); got != c.want {
			t.Errorf("%q (%s):\n got %q\nwant %q", c.text, c.mark, got, c.want)
		}
	}
}

func TestMarkdownNeverLetsHTMLPass(t *testing.T) {
	for _, text := range []string{"<script>x</script>", "<img src=x onerror=y>", "**<b>**", "[<i>](https://a.test/\"onclick=x)", "a\x00b"} {
		got := MarkdownHTML(text)
		for _, tag := range []string{"<script", "<img", "<b>", "<i>", "/\"onclick", "\x00"} {
			if strings.Contains(got, tag) {
				t.Errorf("%q lets %q through: %q", text, tag, got)
			}
		}
	}
	if got := MarkdownHTML("[x](javascript:alert(1)) [y](data:text/html,z) [z](ftp://a.test)"); strings.Contains(got, "<a ") {
		t.Errorf("a link under another scheme is a link: %q", got)
	}
	if got := MarkdownHTML("[x](HTTP://A.TEST) [y](MailTo:a@b.test)"); strings.Count(got, "<a href=") != 2 {
		t.Errorf("the scheme of a link is read in any case: %q", got)
	}
}

func TestTeamsSizeRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name    string
		size    int
		refused bool
		warned  bool
	}{
		{"small", 10, false, false},
		{"at the warning", TeamsHTMLWarning, false, false},
		{"beyond the warning", TeamsHTMLWarning + 1, false, true},
		{"at the limit", TeamsHTMLLimit, false, true},
		{"beyond the limit", TeamsHTMLLimit + 1, true, false},
	} {
		refusals, warning := TeamsSizeRefusals(strings.Repeat("a", c.size), tr)
		if (len(refusals) == 1) != c.refused || (warning != "") != c.warned || len(refusals) > 1 {
			t.Errorf("%s: refusals %v, warning %q", c.name, refusals, warning)
		}
		for _, r := range refusals {
			checkRefusals(t, c.name, []Refusal{r}, CodeMessageTooLong)
			if !strings.Contains(r.Reason, "28001") {
				t.Errorf("%s: the size is not told: %q", c.name, r.Reason)
			}
		}
		if warning != "" {
			checkSentence(t, c.name, warning)
		}
	}
	// the size is counted in bytes: an accent weighs two
	if refusals, _ := TeamsSizeRefusals(strings.Repeat("é", TeamsHTMLLimit/2+1), tr); len(refusals) != 1 {
		t.Error("the size of the HTML is not counted in bytes")
	}
}

func TestPlainSizeRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name  string
		text  string
		limit int
		want  bool
	}{
		{"no limit", strings.Repeat("a", 5000), 0, false},
		{"a limit nobody sets", strings.Repeat("a", 5000), -3, false},
		{"within", "abc", 3, false},
		{"beyond", "abcd", 3, true},
		{"counted in characters", "éééé", 4, false},
	} {
		refusals := PlainSizeRefusals(c.text, c.limit, tr)
		if (len(refusals) == 1) != c.want || len(refusals) > 1 {
			t.Errorf("%s: %v", c.name, refusals)
		}
		for _, r := range refusals {
			checkRefusals(t, c.name, []Refusal{r}, CodeMessageTooLong)
		}
	}
}

func TestMessageTextMark(t *testing.T) {
	for _, c := range []struct{ text, mark, markedText, want string }{
		{"Hi", MarkMarquee, "", DefaultMarkText + "\nHi"},
		{"Hi", MarkNinja, "", "Hi"},
		{DefaultMarkText + "\nHi", MarkMarquee, "", DefaultMarkText + "\nHi"},
		{"\u3000 " + DefaultMarkText + " Hi", MarkMarquee, "", "\u3000 " + DefaultMarkText + " Hi"},
		{"Hi", MarkMarquee, "[Bot]", "[Bot]\nHi"},
	} {
		if got := MessageText(c.text, c.mark, c.markedText); got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}
