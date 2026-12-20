package m365

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// The cases of `tests/test_m365_analyse.py`: a mail read by Go must have the text Python stored.
func TestPlainTextKeepsTheStructure(t *testing.T) {
	for source, want := range map[string]string{
		"": "",
		"<p>a&nbsp;&amp;&nbsp;b &lt;c&gt; &quot;d&quot; &#39;e&#39; &eacute;</p><br>":                           `a & b <c> "d" 'e' é`,
		"<style>p{color:red}</style><p>ok</p><script>x()</script>":                                              "ok",
		"<p>Hello Nadia,</p><p>Here it is.<br>More here.</p><p>Paul</p>":                                        "Hello Nadia,\nHere it is.\nMore here.\nPaul",
		"<div>Points:</div><ul><li>first</li><li><b>second</b> point</li></ul><div>Bye</div>":                   "Points:\n- first\n- second point\nBye",
		"<div>a</div><div><br></div><div><br></div><div>b</div>":                                                "a\n\nb",
		"<p>a</p><p>&nbsp;</p><p>&nbsp;</p><p>b</p>":                                                            "a\n\nb",
		"<p>a&#1;b</p><p>&#2;c</p>":                                                                             "ab\nc",
		"a<br><br><br><br>b":                                                                                    "a\n\nb",
		"<div><div><p>a<br></p></div></div><div>b</div>":                                                        "a\nb",
		"<p>\n  one   <span>two</span>\n\n three </p>\n\n<p>four</p>":                                           "one two three\nfour",
		"<h2>Title</h2><table><tr><td>x</td><td>y</td></tr><tr><td>z</td></tr></table>":                         "Title\nx y\nz",
		"<p>Points:</p><ul><li><p>one</p></li><li><div>two</div></li></ul>":                                     "Points:\n- one\n- two",
		`<ol><li class="MsoListParagraph"><p class="x"><span>one<o:p></o:p></span></p></li><li><p>two</p></li>`: "- one\n- two",
		"<ul><li></li><li>x</li><li> <p>&nbsp;</p> </li></ul><p>end</p>":                                        "- x\nend",
		"<ul><li><br>x</li><li>a<ul><li><p>b</p></li></ul></li></ul>":                                           "- x\n- a\n- b",
		"<ul><li><p>one</p><p>more</p></li></ul>":                                                               "- one\nmore",
		`<ul><li>ok <emoji alt="👍"></emoji></li></ul>`:                                                          "- ok 👍",
		`<p><emoji id="salute" alt="🫡" title="Saluting face"></emoji></p>`:                                      "🫡",
		`<p><emoji alt='👍'></emoji><emoji alt="👍"/></p>`:                                                        "👍👍",
		`<EMOJI ALT="🎉"></EMOJI>`:                                                                               "🎉",
		`<p><emoji title="Cool"></emoji></p>`:                                                                   "[Cool]",
		`<p>a <emoji id="x"></emoji> b</p>`:                                                                     "a b",
		`<emoji alt="&lt;b&gt;"></emoji>`:                                                                       "<b>",
	} {
		if got := plainText(source); got != want {
			t.Errorf("%s\n got %q\nwant %q", source, got, want)
		}
	}
}

func TestABodyIsReadByItsKind(t *testing.T) {
	plain := graphBody{ContentType: "text", Content: "Hello,\r\n\r\n\r\n- one   <point>\r\n- two  \n\nEnd"}
	if got, want := plain.text(), "Hello,\n\n- one <point>\n- two\n\nEnd"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, kind := range []string{"html", "HTML", ""} {
		if got := (graphBody{ContentType: kind, Content: "<p>a</p><ul><li>b</li></ul>"}).text(); got != "a\n- b" {
			t.Errorf("%q: got %q", kind, got)
		}
	}
	long := graphBody{ContentType: "html", Content: "<p>" + strings.Repeat("é", core.SourceBodyMaxRunes+50) + "</p>"}
	if got := len([]rune(long.text())); got != core.SourceBodyMaxRunes {
		t.Errorf("a long body keeps %d characters", got)
	}
}

func TestPastedImagesAreMarkedOnce(t *testing.T) {
	attachments := []graphAttachment{{ID: "1", ContentID: "<a@x>", Inline: true}, {ID: "2", Name: "b.png", ContentID: "b@x", Inline: true},
		{ID: "3", Name: "file.png", ContentID: "c@x"}}
	marked, images := markPastedImages(`<img src="cid:b@x">-<img alt="i" src='cid:a@x'>-<img src="cid:b@x">-<img src="cid:c@x">`, attachments)
	if want := " [image 1] - [image 2] - [image 1] -" + `<img src="cid:c@x">`; marked != want {
		t.Errorf("got %q, want %q", marked, want)
	}
	if len(images) != 2 || images[0].ID != "2" || images[0].Name != "b.png" || images[1].ID != "1" || images[1].Name != "image-2" {
		t.Errorf("got %+v", images)
	}
}
