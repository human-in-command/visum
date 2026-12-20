package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// contentLines renders findings as `code@position excerpt`, a blocking one with `!`.
func contentLines(findings []ContentFinding) []string {
	lines := []string{}
	for _, f := range findings {
		blocking := ""
		if f.Blocking {
			blocking = "!"
		}
		lines = append(lines, fmt.Sprintf("%s@%d%s %s", f.Code, f.Position, blocking, f.Excerpt))
	}
	return lines
}

// TestCheckContent holds the answers of `controler_contenu` on the same texts.
func TestCheckContent(t *testing.T) {
	for _, c := range []struct {
		title, text, target, mark string
		want                      []string
	}{
		{"escape", "Bonjour Nadia,\\nJe reviens vers toi demain.", "teams", "", []string{"literal_escape@14! Bonjour Nadia,\\nJe reviens vers toi de…"}},
		{"escape", "Col 1\\tCol 2", "teams", "", []string{"literal_escape@5! Col 1\\tCol 2"}},
		{"escape", "Line 1\\r\\nLine 2", "teams", "", []string{"literal_escape@6! Line 1\\r\\nLine 2", "literal_escape@8! Line 1\\r\\nLine 2"}},
		{"escape", "He said \\\"yes\\\" yesterday.", "teams", "", []string{"literal_escape@8! He said \\\"yes\\\" yesterday.", "literal_escape@13! He said \\\"yes\\\" yesterday."}},
		{"escape", "It\\'s ready for Marc.", "teams", "", []string{"literal_escape@2! It\\'s ready for Marc."}},
		{"escape", "Caf\\u00e9 demain matin ?", "teams", "", []string{"literal_escape@3! Caf\\u00e9 demain matin ?"}},
		{"escape", "Été prêt 👍 fin\\tici", "teams", "", []string{"literal_escape@14! Été prêt 👍 fin\\tici"}},
		{"escape allowed", "In Python, split lines with `\\n` and tabs with `\\t`.", "teams", "", []string{"unrendered_markup@28 …hon, split lines with `\\n` and tabs with `\\t`."}},
		{"escape allowed", "Here is the snippet:\n```python\nprint(\"one\\ntwo\\t!\")\n```\nLet me know.", "teams", "", []string{"unrendered_markup@21 Here is the snippet: ```python print(\"one\\ntwo…"}},
		{"escape allowed", "The report is saved in C:\\new\\temp\\report.txt for Daniel.", "teams", "", []string{}},
		{"escape allowed", "Shared folder: \\\\fileserver\\team\\new_notes\\summary.docx", "teams", "", []string{}},
		{"escape allowed", "Config folder: %LOCALAPPDATA%\\temp\\notes.txt", "teams", "", []string{}},
		{"escape allowed", "Escaped stars \\*not italic\\* and \\_not bold\\_.", "teams", "", []string{}},
		{"escape allowed", "See https://example.com/a\\nb for this.", "teams", "", []string{}},
		{"escape allowed", "Clean message for Nadia.\nReal newline, no problem.", "teams", "", []string{}},
		{"placeholder", "Hi {name}, thanks for the update.", "teams", "", []string{"unfilled_placeholder@3! Hi {name}, thanks for the updat…"}},
		{"placeholder", "Bonjour {{first_name}}, merci pour le retour.", "teams", "", []string{"unfilled_placeholder@8! Bonjour {{first_name}}, merci pour le retour…"}},
		{"placeholder", "Hi <NAME>, please see the attached slides.", "teams", "", []string{"unfilled_placeholder@3! Hi <NAME>, please see the attac…"}},
		{"placeholder", "Bonjour <FIRST_NAME>, on se voit demain.", "teams", "", []string{"unfilled_placeholder@8! Bonjour <FIRST_NAME>, on se voit demain."}},
		{"placeholder", "Budget confirmed for [TO COMPLETE].", "teams", "", []string{"unfilled_placeholder@21! Budget confirmed for [TO COMPLETE]."}},
		{"placeholder", "Merci de valider le point [À COMPLÉTER] avant jeudi.", "teams", "", []string{"unfilled_placeholder@26! …i de valider le point [À COMPLÉTER] avant jeudi."}},
		{"placeholder", "Date retenue : [A COMPLETER].", "teams", "", []string{"unfilled_placeholder@15! Date retenue : [A COMPLETER]."}},
		{"placeholder", "On confirme le montant [À CONFIRMER] avec Claire.", "teams", "", []string{"unfilled_placeholder@23! …n confirme le montant [À CONFIRMER] avec Claire."}},
		{"placeholder", "Please add [INSERT LINK] before sending.", "teams", "", []string{"unfilled_placeholder@11! Please add [INSERT LINK] before sending."}},
		{"placeholder", "Contact: [YOUR NAME] from the team.", "teams", "", []string{"unfilled_placeholder@9! Contact: [YOUR NAME] from the team."}},
		{"placeholder", "Bonjour [PRÉNOM], bien reçu.", "teams", "", []string{"unfilled_placeholder@8! Bonjour [PRÉNOM], bien reçu."}},
		{"placeholder", "Réunion prévue le [DATE] avec Paul.", "teams", "", []string{"unfilled_placeholder@18! Réunion prévue le [DATE] avec Paul."}},
		{"placeholder", "Draft for Daniel: TODO add the final numbers.", "teams", "", []string{"unfilled_placeholder@18! Draft for Daniel: TODO add the final numbers…"}},
		{"placeholder", "Schedule is TBD for next week.", "teams", "", []string{"unfilled_placeholder@12! Schedule is TBD for next week."}},
		{"placeholder", "FIXME check the figure with Sofia.", "teams", "", []string{"unfilled_placeholder@0! FIXME check the figure with…"}},
		{"placeholder", "See <to complete> for details.", "teams", "", []string{"unfilled_placeholder@4! See <to complete> for details."}},
		{"placeholder", "Voir <à compléter> avant demain.", "teams", "", []string{"unfilled_placeholder@5! Voir <à compléter> avant demain."}},
		{"placeholder", "Merci {votre prénom} pour tout.", "teams", "", []string{"unfilled_placeholder@6! Merci {votre prénom} pour tout."}},
		{"placeholder", "{to confirm} then {name} then XXX.", "teams", "", []string{"unfilled_placeholder@0! {to confirm} then {name} then XXX.", "unfilled_placeholder@18! {to confirm} then {name} then XXX.", "unfilled_placeholder@30! …irm} then {name} then XXX."}},
		{"placeholder", "Path /{id} is open.", "teams", "", []string{"unfilled_placeholder@6! Path /{id} is open."}},
		{"placeholder", "[nom du client] not known, [nom de la société] neither.", "teams", "", []string{"unfilled_placeholder@27! …du client] not known, [nom de la société] neither."}},
		{"placeholder", "Two {{ full name }} and {full_name}.", "teams", "", []string{"unfilled_placeholder@4! Two {{ full name }} and {full_name}.", "unfilled_placeholder@24! …o {{ full name }} and {full_name}."}},
		{"placeholder allowed", "Hi Marc,\n\nHere is the chart:\n[image: chart.png]\n\nThanks.", "mail_html", "", []string{}},
		{"placeholder allowed", "Updated graph: [IMAGE:  kofi.gif ] ready for review.", "mail_html", "", []string{}},
		{"placeholder allowed", "[Bloc assistant] Focus block for Priya.", "mail_html", "", []string{}},
		{"placeholder allowed", "🤖 Assistant\nBonjour Claire, je reviens vers toi.", "mail_html", "", []string{}},
		{"placeholder allowed", "The payload is {\"status\": \"ok\", \"count\": 3} as expected.", "mail_html", "", []string{}},
		{"placeholder allowed", "Allowed values are {1, 2, 3} or empty {}.", "mail_html", "", []string{}},
		{"placeholder allowed", "Endpoint path is users/{userId}/messages in the API.", "mail_html", "", []string{}},
		{"placeholder allowed", "Template syntax uses `{name}` and `[TO COMPLETE]` inside backticks.", "mail_html", "", []string{"unrendered_markup@21 Template syntax uses `{name}` and `[TO COMPLETE]` i…"}},
		{"placeholder allowed", "```\nHi {name}, TODO fill <DATE>\n```", "mail_html", "", []string{"unrendered_markup@0 ``` Hi {name}, TODO fill…"}},
		{"placeholder allowed", "See the [date](https://example.com/calendar) for details.", "mail_html", "", []string{}},
		{"placeholder allowed", "Send to <nadia@example.com> or check <https://example.com>.", "mail_html", "", []string{}},
		{"placeholder allowed", "Je note ça dans ma todo list pour demain.", "mail_html", "", []string{}},
		{"placeholder allowed", "Triple {{{x}}} braces, ATODO and TODOS.", "mail_html", "", []string{"unfilled_placeholder@8! Triple {{{x}}} braces, ATODO and TO…"}},
		{"every letter i", "See [L\u0130NK] here", "teams", "", []string{"unfilled_placeholder@4! See [L\u0130NK] here"}},
		{"every letter i", "Voir [l\u0131en] ici", "teams", "", []string{"unfilled_placeholder@5! Voir [l\u0131en] ici"}},
		{"every letter i", "Meet at [t\u0130me] then", "teams", "", []string{"unfilled_placeholder@8! Meet at [t\u0130me] then"}},
		{"every letter i", "Budget {to f\u0131ll} now", "teams", "", []string{"unfilled_placeholder@7! Budget {to f\u0131ll} now"}},
		{"every letter i", "Hi <\u0130NSERT name> there", "teams", "", []string{"unfilled_placeholder@3! Hi <\u0130NSERT name> there"}},
		{"every letter i", "[\u0130NSERT] it", "teams", "", []string{"unfilled_placeholder@0! [\u0130NSERT] it"}},
		{"every letter i", "Say [pr\u00c9nom] now", "teams", "", []string{"unfilled_placeholder@4! Say [pr\u00c9nom] now"}},
		{"every letter i", "Hi <D\u0130V>x</d\u0131v>", "teams", "", []string{"unrendered_markup@3 Hi <D\u0130V>x</d\u0131v>"}},
		{"every letter i", "Open [x](MA\u0130LTO:a@example.com)", "plain_text", "", []string{"unrendered_markup@5 Open [x](MA\u0130LTO:a@example.com)"}},
		{"every letter i", "See [lynk] here", "teams", "", []string{}},
		{"own mark", "[Assistant]\nBonjour Henri, bien reçu.", "teams", "[Assistant]", []string{}},
		{"own mark missing", "[name]\nBonjour Henri, bien reçu.", "teams", "", []string{"unfilled_placeholder@0! [name] Bonjour Henri, bien r…"}},
		{"own mark placeholder", "[name]\nBonjour Henri, bien reçu.", "teams", " [name] ", []string{}},
		{"markup chat", "## Summary\n\nHi Nadia, **bold** and *italic* and [site](https://example.com).\n\n> Quoted point\n\n| A | B |\n|---|---|\n| 1 | 2 |", "teams", "", []string{}},
		{"markup chat", "Line one<BR>Line two<DIV>test</DIV>", "teams", "", []string{"unrendered_markup@8 Line one<BR>Line two<DIV>test</DIV…"}},
		{"markup chat", "Hi <b>Nadia</b>", "teams", "", []string{"unrendered_markup@3 Hi <b>Nadia</b>"}},
		{"markup chat", "Check `config.ini` please.", "teams", "", []string{"unrendered_markup@6 Check `config.ini` please."}},
		{"markup chat", "```\nsome code\n```", "teams", "", []string{"unrendered_markup@0 ``` some code ```"}},
		{"markup chat", "This is __bold__ text.", "teams", "", []string{"unrendered_markup@8 This is __bold__ text."}},
		{"markup chat", "This is ~~old~~ text.", "teams", "", []string{"unrendered_markup@8 This is ~~old~~ text."}},
		{"markup chat", "snake__case__name and __ spaced __ and ~~ spaced ~~.", "teams", "", []string{}},
		{"markup mail", "Hi Daniel,\n\nHere is the **summary** with *emphasis* and [link](https://example.com):\n- first item\n- second item\n\nThanks.", "mail_html", "", []string{}},
		{"markup mail", "Hi <br>Daniel", "mail_html", "", []string{"unrendered_markup@3 Hi <br>Daniel"}},
		{"markup mail", "## Section title\nBody text.", "mail_html", "", []string{"unrendered_markup@0 ## Section title Body text…"}},
		{"markup mail", "| Col1 | Col2 |\n|---|---|\n| 1 | 2 |", "mail_html", "", []string{"unrendered_markup@0 | Col1 | Col2 | |---|---| | 1 | 2 |"}},
		{"markup mail", "> Quoted line in mail", "mail_html", "", []string{"unrendered_markup@0 > Quoted line in mail"}},
		{"markup mail", "Run `visum state` now.", "mail_html", "", []string{"unrendered_markup@4 Run `visum state` now."}},
		{"markup mail", "This is __bold__ and ~~struck~~.", "mail_html", "", []string{"unrendered_markup@8 This is __bold__ and ~~struck~~.", "unrendered_markup@21 This is __bold__ and ~~struck~~."}},
		{"markup plain", "Hi **Paul**", "plain_text", "", []string{"unrendered_markup@3 Hi **Paul**"}},
		{"markup plain", "See *important* note", "plain_text", "", []string{"unrendered_markup@4 See *important* note"}},
		{"markup plain", "Open [report](https://example.com)", "plain_text", "", []string{"unrendered_markup@5 Open [report](https://example.com)"}},
		{"markup plain", "Hi <p>Paul</p>", "plain_text", "", []string{"unrendered_markup@3 Hi <p>Paul</p>"}},
		{"markup plain", "## Heading\nText", "plain_text", "", []string{"unrendered_markup@0 ## Heading Text"}},
		{"markup plain", "Use `flag` here.", "plain_text", "", []string{"unrendered_markup@4 Use `flag` here."}},
		{"markup plain", "Bonjour Paul, bien reçu merci.", "plain_text", "", []string{}},
		{"markup plain", "2 * 3 * 4 is 24, not 2*3*4.", "plain_text", "", []string{}},
		{"markup plain", "**a** then *b*", "plain_text", "", []string{"unrendered_markup@0 **a** then *b*", "unrendered_markup@11 **a** then *b*"}},
		{"unknown target", "Use `flag` and **bold**.", "fax", "", []string{"unrendered_markup@4 Use `flag` and **bold**."}},
		{"truncated", "Bonjour Nadia (je confirme demain", "teams", "", []string{"truncated_text@14 Bonjour Nadia (je confirme demain"}},
		{"truncated", "Voici les détails [voir pièce jointe", "teams", "", []string{"truncated_text@18 Voici les détails [voir pièce jointe"}},
		{"truncated", "Marc a dit \"on valide demain", "teams", "", []string{"truncated_text@11 Marc a dit \"on valide demain"}},
		{"truncated", "Il a répondu « on regarde", "teams", "", []string{"truncated_text@13 Il a répondu « on regarde"}},
		{"truncated", "Bonjour Claire,", "teams", "", []string{"truncated_text@14 Bonjour Claire,"}},
		{"truncated", "Point validé ;", "teams", "", []string{"truncated_text@13 Point validé ;"}},
		{"truncated", "I will send the document to", "teams", "", []string{"truncated_text@25 …ill send the document to"}},
		{"truncated", "Je reviens vers toi avec", "teams", "", []string{"truncated_text@20 Je reviens vers toi avec"}},
		{"truncated", "Je transmets le dossier à", "teams", "", []string{"truncated_text@24 …transmets le dossier à"}},
		{"truncated", "On regarde ensemble l'", "teams", "", []string{"truncated_text@20 On regarde ensemble l'"}},
		{"truncated", "Closed ) first ( then", "teams", "", []string{"truncated_text@7 Closed ) first ( then"}},
		{"truncated", "One ( two [ three", "teams", "", []string{"truncated_text@4 One ( two [ three"}},
		{"not truncated", "Oui ça marche pour moi, à demain :)", "teams", "", []string{}},
		{"not truncated", "Super merci ;-)", "teams", "", []string{}},
		{"not truncated", "1) Premier point\n2) Deuxième point", "teams", "", []string{}},
		{"not truncated", "The screen is 15\" wide and works well.", "teams", "", []string{}},
		{"not truncated", "L'équipe n'a pas d'objection, c'est validé.", "teams", "", []string{}},
		{"not truncated", "Don't worry, it's already done.", "teams", "", []string{}},
		{"not truncated", "Bonjour Marc, voici [image: chart.png] pour la réunion.", "teams", "", []string{}},
		{"not truncated", "Use `foo(` inside code without closing it.", "teams", "", []string{"unrendered_markup@4 Use `foo(` inside code without c…"}},
		{"not truncated", "Ok", "teams", "", []string{}},
		{"not truncated", "to", "teams", "", []string{}},
		{"not truncated", "   \n\t ", "teams", "", []string{}},
		{"order", "Hi {name}\\nSee <b>this</b> and", "teams", "", []string{"unfilled_placeholder@3! Hi {name}\\nSee <b>this</b> and", "literal_escape@9! Hi {name}\\nSee <b>this</b> and", "unrendered_markup@15 Hi {name}\\nSee <b>this</b> and", "truncated_text@27 …ame}\\nSee <b>this</b> and"}},
	} {
		if got := contentLines(CheckContent(c.text, c.target, c.mark)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q\n got %q\nwant %q", c.title, c.text, got, c.want)
		}
	}
}

// TestContentExcerptHidesSecrets checks that an excerpt never holds a secret of the text.
func TestContentExcerptHidesSecrets(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{`The password: hunter2secret99 is for {name} only.`, "…•••• is for {name} only."},
		{`The password: hunter2secret99\n is here for now.`, "…sword: •••• is here for now."},
		{`password: hunter2secret99 {name}`, "…word: •••• {name}"},
		{`Token: abc12345 then password: xyz98765 for {name} now and then`, "…assword: •••• for {name} now and then"},
	} {
		findings := CheckContent(c.text, ContentTargetChat, "")
		if len(findings) == 0 {
			t.Errorf("%q: no finding", c.text)
			continue
		}
		if findings[0].Excerpt != c.want {
			t.Errorf("%q: excerpt %q, want %q", c.text, findings[0].Excerpt, c.want)
		}
		for _, secret := range []string{"hunter2", "secret99", "abc12345", "xyz98765", "98765"} {
			if strings.Contains(findings[0].Excerpt, secret) {
				t.Errorf("%q: excerpt shows %q", c.text, secret)
			}
		}
	}
}

func TestSecretSpans(t *testing.T) {
	for _, c := range []struct {
		text string
		want []span
	}{
		{"nothing here", []span{}},
		{"", []span{}},
		{"é password: abc12345", []span{{12, 20}}},
		{"password: aaa111 password: bbb222 end", []span{{10, 16}, {27, 33}}},
	} {
		if got := secretSpans(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("secretSpans(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

func TestContentTargetFor(t *testing.T) {
	for _, c := range []struct {
		channel string
		plain   bool
		want    string
	}{
		{ChannelTypeChat1a1, false, ContentTargetChat},
		{ChannelTypeGroupChat, true, ContentTargetChat},
		{ChannelNotes, false, ContentTargetChat},
		{"", false, ContentTargetChat},
		{ChannelMail, false, ContentTargetMail},
		{ChannelMail, true, ContentTargetPlain},
	} {
		if got := ContentTargetFor(c.channel, c.plain); got != c.want {
			t.Errorf("ContentTargetFor(%q, %v) = %q, want %q", c.channel, c.plain, got, c.want)
		}
	}
}

func TestContentOverrides(t *testing.T) {
	for _, c := range []struct{ given, codes, unknown []string }{
		{nil, []string{}, []string{}},
		{[]string{"", " , "}, []string{}, []string{}},
		{[]string{"unfilled_placeholder, literal_escape", "literal_escape"}, []string{"literal_escape", "unfilled_placeholder"}, []string{}},
		{[]string{"literal_escape", "bogus", "truncated_text", "bogus"}, []string{"literal_escape"}, []string{"bogus", "truncated_text"}},
		{[]string{"all"}, []string{}, []string{"all"}},
		{[]string{"LITERAL_ESCAPE"}, []string{}, []string{"LITERAL_ESCAPE"}},
	} {
		codes, unknown := ContentOverrides(c.given)
		if !reflect.DeepEqual(codes, c.codes) || !reflect.DeepEqual(unknown, c.unknown) {
			t.Errorf("ContentOverrides(%q) = %q, %q, want %q, %q", c.given, codes, unknown, c.codes, c.unknown)
		}
	}
}

// TestContentBlocks checks that only a blocking code named for itself stops blocking, and what the refusal says.
func TestContentBlocks(t *testing.T) {
	tr := mustTranslator(t, "en")
	findings := CheckContent(`Hi {name}\nSee <b>this</b> and \t`, ContentTargetChat, "")
	codesOf := func(list []ContentFinding) []string {
		codes := []string{}
		for _, f := range list {
			codes = append(codes, f.Code)
		}
		return codes
	}
	for _, c := range []struct{ overridden, remaining, used []string }{
		{nil, []string{ContentUnfilled, ContentLiteralEscape, ContentLiteralEscape}, []string{}},
		{[]string{ContentLiteralEscape}, []string{ContentUnfilled}, []string{ContentLiteralEscape}},
		{[]string{ContentTruncated, ContentUnrenderedMarkup, "bogus"}, []string{ContentUnfilled, ContentLiteralEscape, ContentLiteralEscape}, []string{}},
		{[]string{ContentUnfilled, ContentLiteralEscape}, []string{}, []string{ContentLiteralEscape, ContentUnfilled}},
	} {
		remaining, used := SplitContentBlocks(findings, c.overridden)
		if !reflect.DeepEqual(codesOf(remaining), c.remaining) || !reflect.DeepEqual(used, c.used) {
			t.Errorf("SplitContentBlocks(%q) = %q, %q, want %q, %q", c.overridden, codesOf(remaining), used, c.remaining, c.used)
		}
		if refusals := ContentRefusals(remaining, tr); len(refusals) != len(c.remaining) {
			t.Errorf("overriding %q leaves %d refusals, want %d", c.overridden, len(refusals), len(c.remaining))
		}
	}
	remaining, _ := SplitContentBlocks(CheckContent("Hi {name}", ContentTargetChat, ""), nil)
	excerpt, position := "Hi {name}", 3
	want := []Refusal{{Code: "contenu_bloque:unfilled_placeholder",
		Reason: "content check [unfilled_placeholder] at 3 (blocking): \"Hi {name}\" (fix the draft, or pass --despite-content unfilled_placeholder to confirm anyway)",
		Rule:   "content check", Excerpt: &excerpt, Position: &position}}
	if got := ContentRefusals(remaining, tr); !reflect.DeepEqual(got, want) {
		t.Errorf("ContentRefusals = %+v, want %+v", got, want)
	}
	if code := ContentRefusals(remaining, tr)[0].Code; ExitCode(code) != 3 {
		t.Errorf("exit of %q = %d, want 3", code, ExitCode(code))
	}
	if got := ContentBlockedReason(remaining, tr); !strings.Contains(got, "unfilled_placeholder @3 (Hi {name})") {
		t.Errorf("ContentBlockedReason = %q", got)
	}
}

// TestContentBlockedReasonIsShort checks that the sentence cites five defects at most, and every code.
func TestContentBlockedReasonIsShort(t *testing.T) {
	tr := mustTranslator(t, "en")
	findings := CheckContent(`{a} {b} {c} {d} {e} {f} \n`, ContentTargetChat, "")
	if len(findings) != 7 {
		t.Fatalf("%d findings, want 7", len(findings))
	}
	reason := ContentBlockedReason(findings, tr)
	if n := strings.Count(reason, " @"); n != 5 {
		t.Errorf("%d defects cited, want 5: %q", n, reason)
	}
	if !strings.Contains(reason, "literal_escape, unfilled_placeholder") {
		t.Errorf("codes missing from %q", reason)
	}
}

func TestContentWarnings(t *testing.T) {
	tr := mustTranslator(t, "en")
	findings := CheckContent("Hi {name} and <b>you</b>", ContentTargetChat, "")
	if got := ContentWarnings(findings, false, tr); len(got) != 1 || !strings.Contains(got[0], "unrendered_markup") {
		t.Errorf("warnings = %q", got)
	}
	if got := ContentWarnings(findings, true, tr); len(got) != 2 || !strings.Contains(got[0], "unfilled_placeholder") {
		t.Errorf("warnings with the blocking ones = %q", got)
	}
	if got := ContentWarnings(nil, true, tr); len(got) != 0 {
		t.Errorf("warnings of nothing = %q", got)
	}
}

// TestContentRefusalsAreSpelledAsPythonSpellsThem checks the refusals of the envelope: the finding as subcode of the
// internal name, its excerpt and its position after the rule; the error itself under the public code with its subcode.
func TestContentRefusalsAreSpelledAsPythonSpellsThem(t *testing.T) {
	tr := mustTranslator(t, "en")
	remaining, _ := SplitContentBlocks(CheckContent(`a\n {x}`, ContentTargetChat, ""), nil)
	refusals := ContentRefusals(remaining, tr)
	if len(refusals) != 2 {
		t.Fatalf("%d refusals, want 2: %+v", len(refusals), refusals)
	}
	raw, err := json.Marshal(refusals[0])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"code":"contenu_bloque:` + remaining[0].Code + `","reason":` + strconv.Quote(refusals[0].Reason) +
		`,"rule":"content check","excerpt":` + strconv.Quote(*refusals[0].Excerpt) + `,"position":` + strconv.Itoa(*refusals[0].Position) + `}`
	if string(raw) != want {
		t.Errorf("refusal = %s\nwant      %s", raw, want)
	}
	block := NewRefusals(refusals...).Block()
	if block.Code != CodeContentBlocked || block.Subcode != remaining[0].Code || block.Exit != ExitGuardrail || block.Reason != refusals[0].Reason {
		t.Errorf("error = %+v", block)
	}
	plain, _ := json.Marshal(Refusal{Code: CodePreflightExpired, Reason: "r", Rule: "x"})
	if strings.Contains(string(plain), "excerpt") || strings.Contains(string(plain), "position") {
		t.Errorf("a refusal without a place carries one: %s", plain)
	}
}
