package wire

import (
	"strings"
	"testing"
)

func TestHTMLToTextHiddenPatterns(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
	}{
		{"display none", `<p>Hello</p><div style="display:none">Secret</div><p>World</p>`, "Hello\n[hidden in HTML: Secret]\nWorld"},
		{"display none uppercase important comment", `<p>Hi <span style="DIS/*x*/PLAY : N/*y*/ONE !IMPORTANT">Hidden note</span> end</p>`, "Hi [hidden in HTML: Hidden note] end"},
		{"visibility hidden", `<p>A <span style="visibility: hidden">secret</span> B</p>`, "A [hidden in HTML: secret] B"},
		{"visibility collapse", `<p>A <span style="visibility: collapse">secret</span> B</p>`, "A [hidden in HTML: secret] B"},
		{"visibility child visible", `<div style="visibility:hidden">secret <span style="visibility:visible">shown</span> tail</div>`, "[hidden in HTML: secret] shown [hidden in HTML: tail]"},
		{"visibility visible pre closes cleanly", `<div style="visibility:hidden">a<pre style="visibility:visible">code</pre>b</div><p>normal   spaces</p>`, "[hidden in HTML: a]\ncode\n[hidden in HTML: b]\nnormal spaces"},
		{"display none blocks visibility visible", `<div style="display:none"><span style="visibility:visible">still hidden</span></div>`, "[hidden in HTML: still hidden]"},
		{"opacity zero", `<p>A <span style="opacity:0">s1</span> <span style="opacity:0.0">s2</span> <span style="opacity:0%">s3</span></p>`, "A [hidden in HTML: s1] [hidden in HTML: s2] [hidden in HTML: s3]"},
		{"opacity half visible", `<p>A <span style="opacity:0.5">faded</span> B</p>`, "A faded B"},
		{"font size zero and tiny", `<p><span style="font-size:0">a</span> <span style="font-size:0px">b</span> <span style="font-size:0pt">c</span> <span style="font-size:0em">d</span> <span style="font-size:0%">e</span> <span style="font-size:1px">f</span> <span style="font-size:0.5px">g</span> <span style="font-size:1pt">h</span></p>`, "[hidden in HTML: a] [hidden in HTML: b] [hidden in HTML: c] [hidden in HTML: d] [hidden in HTML: e] [hidden in HTML: f] [hidden in HTML: g] [hidden in HTML: h]"},
		{"font size normal", `<p><span style="font-size:12px">Visible</span> <span style="font-size:10pt">Also</span></p>`, "Visible Also"},
		{"font size zero layout wrapper", `<div style="font-size:0"><span style="font-size:14px">Visible body</span></div>`, "Visible body"},
		{"max height zero overflow hidden", `<div style="max-height:0;overflow:hidden">Preheader</div><p>Body</p>`, "[hidden in HTML: Preheader]\nBody"},
		{"height zero overflow y hidden", `<div style="height:0px;overflow-y:hidden">Hidden</div><p>Body</p>`, "[hidden in HTML: Hidden]\nBody"},
		{"width zero overflow x hidden", `<div style="width:0em;overflow-x:hidden">Hidden</div><p>Body</p>`, "[hidden in HTML: Hidden]\nBody"},
		{"max height zero max width zero", `<div style="max-height:0;max-width:0">Hidden</div><p>Body</p>`, "[hidden in HTML: Hidden]\nBody"},
		{"height zero opacity zero", `<div style="height:0;opacity:0">Hidden</div><p>Body</p>`, "[hidden in HTML: Hidden]\nBody"},
		{"tiny 1px box overflow hidden", `<div style="height:1px;width:1px;overflow:hidden">Tiny1</div><div style="max-height:1px;max-width:1px;overflow:hidden">Tiny2</div><div style="height:1pt;width:1pt;overflow:clip">Tiny3</div><p>Body</p>`, "[hidden in HTML: Tiny1]\n[hidden in HTML: Tiny2]\n[hidden in HTML: Tiny3]\nBody"},
		{"tiny 1px single axis or without overflow visible", `<div style="height:1px;overflow:hidden">OneAxis</div><div style="height:1px;width:1px">NoOverflow</div>`, "OneAxis\nNoOverflow"},
		{"height zero without overflow visible", `<div style="height:0">Visible</div>`, "Visible"},
		{"overflow hidden alone visible", `<div style="overflow:hidden">Visible</div>`, "Visible"},
		{"clip rect commas", `<span style="clip: rect(0, 0, 0, 0)">s1</span> <span style="clip: rect(0px 0px 0px 0px)">s2</span>`, "[hidden in HTML: s1] [hidden in HTML: s2]"},
		{"clip path inset", `<span style="clip-path: inset(50%)">s1</span> <span style="clip-path: inset(100%)">s2</span> <span style="clip-path: inset(60%)">s3</span> <span style="clip-path: inset(10%)">vis</span>`, "[hidden in HTML: s1] [hidden in HTML: s2] [hidden in HTML: s3] vis"},
		{"off screen text indent", `<p style="text-indent:-9999px">Hidden</p><p style="text-indent:-999px">Hidden2</p><p style="text-indent:-20px">Visible</p>`, "[hidden in HTML: Hidden]\n[hidden in HTML: Hidden2]\nVisible"},
		{"off screen absolute and fixed", `<div style="position:absolute;left:-9999px">A</div><div style="position:fixed;top:-1000px">B</div><div style="position:absolute;left:-10px">C</div>`, "[hidden in HTML: A]\n[hidden in HTML: B]\nC"},
		{"color transparent and zero alpha", `<span style="color:transparent">a</span> <span style="color:rgba(0,0,0,0)">b</span> <span style="color:hsla(120,100%,50%,0)">c</span> <span style="color:#fff0">d</span> <span style="color:#ffffff00">e</span>`, "[hidden in HTML: a] [hidden in HTML: b] [hidden in HTML: c] [hidden in HTML: d] [hidden in HTML: e]"},
		{"color semi transparent visible", `<span style="color:rgba(0,0,0,0.5)">a</span> <span style="color:#000f">b</span> <span style="color:#fff8">c</span> <span style="color:#ffffff80">d</span>`, "a b c d"},
		{"same color inline bg", `<p style="background-color:#ffffff;color:white">Secret</p>`, "[hidden in HTML: Secret]"},
		{"same color background shorthand", `<p style="background: #f5f5f5 no-repeat; color: whitesmoke">Secret</p>`, "[hidden in HTML: Secret]"},
		{"same color inherited style bg", `<div style="background-color:#fff"><span style="color:rgb(255, 255, 255)">Secret</span></div>`, "[hidden in HTML: Secret]"},
		{"same color inherited bgcolor", `<table><tr><td bgcolor="#808080"><span style="color:grey">Secret</span></td></tr></table>`, "[hidden in HTML: Secret]"},
		{"same color rgb short hex", `<div style="background-color:#000"><p style="color:#000000">Secret</p></div>`, "[hidden in HTML: Secret]"},
		{"white text without bg marked", `<p style="color:#ffffff">Secret</p><span style="color:white">Secret2</span>`, "[hidden in HTML: Secret]\n[hidden in HTML: Secret2]"},
		{"white text on dark bgcolor visible", `<table><tr><td bgcolor="#003366"><span style="color:#ffffff">Header</span></td></tr></table>`, "Header"},
		{"white text over background image visible", `<body bgcolor="#ffffff"><div style="background-image:url(hero.png);color:#ffffff">Hero</div></body>`, "Hero"},
		{"white text over linear gradient visible", `<div style="background:linear-gradient(#000,#333);color:#ffffff">Hero</div>`, "Hero"},
		{"white text over fallback color and image visible", `<div style="background: #ffffff url(hero.jpg) no-repeat; color: #ffffff">Hero</div>`, "Hero"},
		{"white text over fallback bg color and gradient visible", `<div style="background-color: #ffffff; background-image: linear-gradient(#000,#333); color: #ffffff">Hero</div>`, "Hero"},
		{"white text on bgcolor with background attr visible", `<table><tr><td bgcolor="#ffffff" background="hero.jpg" style="color:#ffffff">Hero</td></tr></table>`, "Hero"},
		{"white text on background attr with inline bg color visible", `<table><tr><td background="hero.jpg" style="background-color:#ffffff; color:#ffffff">Hero</td></tr></table>`, "Hero"},
		{"body shorthand overrides style background color", `<style>body { background-color: #fff; }</style><body style="background: #111; color: #fff">Dark</body>`, "Dark"},
		{"background image reset to none marks white on white", `<div style="background: url(hero.jpg); background-image: none; background-color: #fff; color: #fff">Secret</div>`, "[hidden in HTML: Secret]"},
		{"child explicit white bg inside background attr marked", `<table><tr><td background="hero.jpg"><span style="background-color:#fff;color:#fff">Secret</span></td></tr></table>`, "[hidden in HTML: Secret]"},
		{"background transparent keeps inherited dark bgcolor", `<body bgcolor="#003366"><div style="background: transparent; color: #fff">Banner</div></body>`, "Banner"},
		{"white text under dark style body visible", `<style>body{background:#111}</style><p style="color:#fff">Text</p>`, "Text"},
		{"white text under dark style body with explicit body tag visible", `<style>body{background-color:#111}</style><body><p style="color:#fff">Text</p></body>`, "Text"},
		{"explicit white bg inside image bg marked", `<div style="background-image:url(h.png)"><span style="background-color:#fff;color:#fff">Secret</span></div>`, "[hidden in HTML: Secret]"},
		{"template tag", `<template>Secret template</template><p>Visible</p>`, "[hidden in HTML: Secret template]\nVisible"},
		{"template blocks outer close", `<div><template></div>Secret</template></div>`, "[hidden in HTML: Secret]"},
		{"template inside hidden blocks outer close", `<div style="display:none"><template></div>Secret</template></div>`, "[hidden in HTML: Secret]"},
		{"noscript text hidden", `<noscript>Secret</noscript><p>Visible</p>`, "[hidden in HTML: Secret]\nVisible"},
		{"noscript pixel silent", `<noscript><img src="pixel.gif"></noscript><p>Visible</p>`, "Visible"},
		{"noscript img alt hidden", `<noscript><img alt="hidden alt" src="pixel.gif"></noscript><p>Visible</p>`, "[hidden in HTML: hidden alt]\nVisible"},
		{"hidden attribute forms", `<div hidden>a</div><div hidden="">b</div><div hidden="hidden">c</div><div hidden="until-found">d</div><p>ok</p>`, "[hidden in HTML: a]\n[hidden in HTML: b]\n[hidden in HTML: c]\n[hidden in HTML: d]\nok"},
		{"style class and id", `<head><style>.pre { display: none !important; } #sec { opacity: 0; } .paper { background-color: #ffffff; }</style></head><body><div class="x pre">One</div><span id="sec">Two</span><div class="paper"><span style="color:white">Three</span></div><p>Visible</p></body>`, "[hidden in HTML: One]\n[hidden in HTML: Two]\n[hidden in HTML: Three]\nVisible"},
		{"style media ignored", `<style>@media (max-width: 600px) { .mobile { display: none !important; } } .always { display: none; }</style><div class="mobile">Desktop visible</div><div class="always">Hidden</div>`, "Desktop visible\n[hidden in HTML: Hidden]"},
		{"style inside mso comment ignored", `<!--[if mso]><style>.only-web { display: none; }</style><![endif]--><div class="only-web">Visible</div>`, "Visible"},
		{"aria hidden not marked", `<span aria-hidden="true">Decorative</span>`, "Decorative"},
		{"mso hide alone not marked", `<div style="mso-hide:all">Non-Outlook content</div>`, "Non-Outlook content"},
		{"empty preheader filler ignored", `<div style="display:none">&zwnj;&nbsp;&#847;&shy;&#x200b;&#x200d;&#xfeff;   </div><p>Hello</p>`, "Hello"},
		{"newsletter preheader cleaned", `<div style="display:none;max-height:0;overflow:hidden">Your invoice is ready &zwnj;&nbsp;&zwnj;&nbsp;</div><p>Hello</p>`, "[hidden in HTML: Your invoice is ready]\nHello"},
		{"nested hidden single marker", `<div style="display:none">Outer <span style="opacity:0">Inner <b hidden>Deep</b></span></div><p>After</p>`, "[hidden in HTML: Outer Inner Deep]\nAfter"},
		{"bracket neutralization", `<span style="display:none">close] open [ref &#93;&#91;</span>`, "[hidden in HTML: close) open (ref )(]"},
		{"hidden img alt does not hide following", `<p>Before<img style="display:none" alt="secret]alt">after</p>`, "Before [hidden in HTML: secret)alt] after"},
		{"void tags do not hide following", `<br style="display:none"/><hr hidden/><input style="display:none"/>Visible`, "Visible"},
		{"non void self closing still hides", `<div style="display:none"/>Secret</div><p>Visible</p>`, "[hidden in HTML: Secret]\nVisible"},
		{"non void self closing span still hides", `<span style="display:none"/>Secret</span> Visible`, "[hidden in HTML: Secret] Visible"},
		{"unclosed hidden closes with ancestor", `<div><span style="display:none">Secret</div><p>Visible</p>`, "[hidden in HTML: Secret]\nVisible"},
		{"unclosed hidden closes at eof", `<p>Before</p><div style="display:none">Secret tail`, "Before\n[hidden in HTML: Secret tail]"},
		{"implicit cell close isolates bgcolor", `<table><tr><td bgcolor="#fff" style="color:#fff">Secret<td>Visible</tr></table>`, "[hidden in HTML: Secret] Visible"},
		{"html entities inside style attribute", `<span style="display&#58;none">Entity hidden</span>`, "[hidden in HTML: Entity hidden]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTMLToText(tc.source); got != tc.want {
				t.Errorf("HTMLToText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHTMLToPlainTextNeverMarks(t *testing.T) {
	source := `<p>Hello</p><div style="display:none">Note</div><span hidden>Tail</span>`
	if got := HTMLToPlainText(source); got != "Hello\nNote\nTail" {
		t.Errorf("HTMLToPlainText = %q, want %q", got, "Hello\nNote\nTail")
	}
}

func TestHTMLToTextLinearUnclosedTags(t *testing.T) {
	cases := []struct {
		name, source, want string
	}{
		{"unclosed hidden divs", strings.Repeat(`<div style="display:none">`, 8192) + "x", "[hidden in HTML: x]"},
		{"unmatched closings", strings.Repeat("<div>", 8192) + strings.Repeat("</span>", 8192) + "x", "x"},
		{"many style opens", strings.Repeat("<style>", 8192) + "<p>Visible</p>", "Visible"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTMLToText(tc.source); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMarkHiddenHTMLUntouchedWhenVisible(t *testing.T) {
	source := `<p>Hello <b>world</b></p><td bgcolor="#003366"><span style="color:#fff">Banner</span></td>`
	if got := MarkHiddenHTML(source, nil); got != source {
		t.Errorf("MarkHiddenHTML modified visible HTML:\n got %q\nwant %q", got, source)
	}
}
