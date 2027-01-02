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

func TestPlainTextMarksHiddenHTML(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
	}{
		{"display none block", `<p>Hello</p><div style="display:none">Secret</div><p>World</p>`, "Hello\n[hidden in HTML: Secret]\nWorld"},
		{"visibility child override", `<div style="visibility:hidden">secret <span style="visibility:visible">shown</span> tail</div>`, "[hidden in HTML: secret] shown [hidden in HTML: tail]"},
		{"style class outside media", `<style>@media (max-width:600px){.mob{display:none}} .hid{display:none}</style><div class="mob">Shown</div><div class="hid">Hidden</div>`, "Shown\n[hidden in HTML: Hidden]"},
		{"same color inherited bgcolor", `<table><tr><td bgcolor="#ffffff"><span style="color:white">Secret</span></td></tr></table>`, "[hidden in HTML: Secret]"},
		{"white text without bg marked", `<p style="color:#ffffff">Secret</p><span style="color:white">Secret2</span>`, "[hidden in HTML: Secret]\n[hidden in HTML: Secret2]"},
		{"white on dark bgcolor visible", `<table><tr><td bgcolor="#003366"><span style="color:#ffffff">Banner</span></td></tr></table>`, "Banner"},
		{"white over background image visible", `<div style="background-image:url(hero.png);color:#ffffff">Hero</div>`, "Hero"},
		{"white over linear gradient visible", `<div style="background:linear-gradient(#000,#333);color:#ffffff">Hero</div>`, "Hero"},
		{"white over fallback color and image visible", `<div style="background: #ffffff url(hero.jpg) no-repeat; color: #ffffff">Hero</div>`, "Hero"},
		{"white over fallback bg color and gradient visible", `<div style="background-color: #ffffff; background-image: linear-gradient(#000,#333); color: #ffffff">Hero</div>`, "Hero"},
		{"white on bgcolor with background attr visible", `<table><tr><td bgcolor="#ffffff" background="hero.jpg" style="color:#ffffff">Hero</td></tr></table>`, "Hero"},
		{"white on background attr with inline bg color visible", `<table><tr><td background="hero.jpg" style="background-color:#ffffff; color:#ffffff">Hero</td></tr></table>`, "Hero"},
		{"body shorthand overrides style background color", `<style>body { background-color: #fff; }</style><body style="background: #111; color: #fff">Dark</body>`, "Dark"},
		{"background image reset to none marks white on white", `<div style="background: url(hero.jpg); background-image: none; background-color: #fff; color: #fff">Secret</div>`, "[hidden in HTML: Secret]"},
		{"child explicit white bg inside background attr marked", `<table><tr><td background="hero.jpg"><span style="background-color:#fff;color:#fff">Secret</span></td></tr></table>`, "[hidden in HTML: Secret]"},
		{"background transparent keeps inherited dark bgcolor", `<body bgcolor="#003366"><div style="background: transparent; color: #fff">Banner</div></body>`, "Banner"},
		{"white under dark style body visible", `<style>body{background:#111}</style><p style="color:#fff">Text</p>`, "Text"},
		{"explicit white bg inside image bg marked", `<div style="background-image:url(h.png)"><span style="background-color:#fff;color:#fff">Secret</span></div>`, "[hidden in HTML: Secret]"},
		{"empty preheader ignored", `<div style="display:none">&zwnj;&nbsp;&#847;&shy;</div><p>Hello</p>`, "Hello"},
		{"hidden img alt", `<img style="display:none" alt="secret]x"><p>Visible</p>`, "[hidden in HTML: secret)x]\nVisible"},
		{"teams chat with emoji and hidden span", `<p>Hi <emoji alt="👍"></emoji> <span style="opacity:0">secret</span></p>`, "Hi 👍 [hidden in HTML: secret]"},
		{"hidden emoji", `<p>Hi <emoji style="display:none" alt="🤫"></emoji> there</p>`, "Hi [hidden in HTML: 🤫] there"},
		{"hidden self closing emoji", `<p>Hi <emoji style="display:none" alt="🤫"/> there</p>`, "Hi [hidden in HTML: 🤫] there"},
		{"non void self closing still hides", `<div style="display:none"/>Secret</div><p>Visible</p>`, "[hidden in HTML: Secret]\nVisible"},
		{"template blocks outer close", `<div><template></div>Secret</template></div>`, "[hidden in HTML: Secret]"},
		{"visibility visible pre closes cleanly", `<div style="visibility:hidden">a<pre style="visibility:visible">code</pre>b</div><p>normal   spaces</p>`, "[hidden in HTML: a]\ncode\n[hidden in HTML: b]\nnormal spaces"},
		{"tiny 1px box overflow hidden", `<div style="height:1px;width:1px;overflow:hidden">Tiny</div><p>Visible</p>`, "[hidden in HTML: Tiny]\nVisible"},
		{"nested hidden no double mark", `<div style="display:none">A <span hidden>B</span></div><p>C</p>`, "[hidden in HTML: A B]\nC"},
		{"template hidden", `<template>Secret</template><p>Visible</p>`, "[hidden in HTML: Secret]\nVisible"},
		{"noscript text hidden", `<noscript>Secret</noscript><p>Visible</p>`, "[hidden in HTML: Secret]\nVisible"},
		{"noscript pixel silent", `<noscript><img src="pixel.gif"></noscript><p>Visible</p>`, "Visible"},
		{"noscript img alt hidden", `<noscript><img alt="hidden alt" src="pixel.gif"></noscript><p>Visible</p>`, "[hidden in HTML: hidden alt]\nVisible"},
		{"aria hidden not marked", `<p><span aria-hidden="true">Icon</span> Text</p>`, "Icon Text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := plainText(tc.source); got != tc.want {
				t.Errorf("plainText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHiddenHTMLInM365Callers(t *testing.T) {
	chatBody := &graphBody{ContentType: "html", Content: `<p>Ok <emoji alt="👍"></emoji><span style="display:none">hidden chat</span></p>`}
	chatText, _ := chatBody.chatText()
	if chatText != "Ok 👍 [hidden in HTML: hidden chat]" {
		t.Errorf("chatText = %q", chatText)
	}

	attMail := attachedMail([]byte("From: a@example.com\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Visible</p><div style=\"display:none\">Hidden att</div>"))
	if attMail.Body != "Visible\n[hidden in HTML: Hidden att]" {
		t.Errorf("attachedMail = %q", attMail.Body)
	}

	rawHTML := `<p>See <img src="cid:img1"></p><div style="display:none">Hidden note</div>`
	marked, _ := markPastedImages(rawHTML, []graphAttachment{{ID: "1", ContentID: "img1", Inline: true}})
	stored := (graphBody{ContentType: "html", Content: marked}).text()
	if stored != "See [image 1]\n[hidden in HTML: Hidden note]" {
		t.Errorf("stored = %q", stored)
	}
	decision, _ := decideMailBody(stored, graphBody{ContentType: "html", Content: rawHTML})
	if decision != core.RefetchUnchanged {
		t.Errorf("decideMailBody = %q, want %q", decision, core.RefetchUnchanged)
	}
}
