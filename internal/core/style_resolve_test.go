package core

import (
	"strings"
	"testing"
)

func styleLineFixture(id int64, status string) StyleLine {
	return StyleLine{ID: id, Status: status, AddressForm: StyleUnknown, Register: StyleUnknown,
		Length: StyleUnknown, Emojis: StyleUnknown, Trust: "haute"} //nolint:misspell // stored trust value, shared with Python
}

func TestResolveStyleNoLineAndOutOfContext(t *testing.T) {
	tr := mustTranslator(t, "en")
	resolution := ResolveStyle(nil, StyleContext{}, tr)
	if resolution.Validation != StyleValidationNone || len(resolution.UsedLines) != 0 || resolution.Reach != StyleReachNone {
		t.Fatalf("no line: %+v", resolution)
	}
	if resolution.Style.AddressForm != StyleUnknown || resolution.Style.Trust != StyleTrustLow {
		t.Fatalf("the empty style: %+v", resolution.Style)
	}
	other := styleLineFixture(1, StyleStatusValidated)
	other.PersonID = ptr(int64(9))
	other.AddressForm = "tu"
	resolution = ResolveStyle([]StyleLine{other}, StyleContext{PersonID: ptr(int64(3))}, tr)
	if resolution.Validation != StyleValidationNone {
		t.Fatalf("a line out of context is ignored: %+v", resolution)
	}
}

func TestResolveStyleSpecificityAndMerge(t *testing.T) {
	tr := mustTranslator(t, "en")
	person := ptr(int64(3))
	general := styleLineFixture(1, StyleStatusValidated)
	general.AddressForm = "tu"
	general.Register = "familier"
	general.Trust = "moyenne"
	group := styleLineFixture(2, StyleStatusValidated)
	group.GroupID = ptr(int64(8))
	group.Register = "cordial"
	group.Length = "courte"
	group.Trust = "faible"
	own := styleLineFixture(3, StyleStatusValidated)
	own.PersonID = person
	own.Length = "detaillee"
	own.Trust = "haute"
	context := StyleContext{PersonID: person, Groups: []int64{8}}
	resolution := ResolveStyle([]StyleLine{general, group, own}, context, tr)
	if resolution.Style.AddressForm != "tu" {
		t.Fatalf("the general line fills what only it knows: %+v", resolution.Style)
	}
	if resolution.Style.Register != "cordial" {
		t.Fatalf("the group line beats the general one: %+v", resolution.Style)
	}
	if resolution.Style.Length != "detaillee" {
		t.Fatalf("the person line beats the group one: %+v", resolution.Style)
	}
	if resolution.Validation != StyleValidationValidated || resolution.Reach != StyleReachOwn {
		t.Fatalf("validated, own reach: %+v", resolution)
	}
	if resolution.Style.Trust != "faible" {
		t.Fatalf("the trust is the weakest contributing one: %+v", resolution.Style)
	}
	if len(resolution.UsedLines) != 3 {
		t.Fatalf("every line contributed a field: %v", resolution.UsedLines)
	}
	if resolution.SourceFields.AddressForm == nil || *resolution.SourceFields.AddressForm != 1 {
		t.Fatalf("the source field names its line: %+v", resolution.SourceFields)
	}
	joined := strings.Join(resolution.Explanation, "\n")
	if !strings.Contains(joined, "address_form=informal_address") {
		t.Fatalf("the explanation names the taken fields: %s", joined)
	}
}

func TestResolveStyleTopicThenChannelSpecificity(t *testing.T) {
	tr := mustTranslator(t, "en")
	byChannel := styleLineFixture(1, StyleStatusValidated)
	byChannel.ChannelID = ptr(int64(5))
	byChannel.AddressForm = "vous"
	byType := styleLineFixture(2, StyleStatusValidated)
	byType.ChannelType = "chat_1a1"
	byType.AddressForm = "tu"
	byType.Register = "neutre"
	byTopic := styleLineFixture(3, StyleStatusValidated)
	byTopic.TopicID = ptr(int64(7))
	byTopic.Register = "formel"
	context := StyleContext{ChannelID: ptr(int64(5)), ChannelType: "chat_1a1", TopicID: ptr(int64(7))}
	resolution := ResolveStyle([]StyleLine{byType, byChannel, byTopic}, context, tr)
	if resolution.Style.AddressForm != "vous" {
		t.Fatalf("a precise channel beats a channel type: %+v", resolution.Style)
	}
	if resolution.Style.Register != "formel" {
		t.Fatalf("a precise topic beats the channel scopes: %+v", resolution.Style)
	}
}

func TestResolveStyleValidatedBeforeProposedWithoutMixing(t *testing.T) {
	tr := mustTranslator(t, "en")
	valid := styleLineFixture(1, StyleStatusValidated)
	valid.AddressForm = "tu"
	proposed := styleLineFixture(2, StyleStatusProposed)
	proposed.AddressForm = "vous"
	proposed.Register = "formel"
	resolution := ResolveStyle([]StyleLine{valid, proposed}, StyleContext{}, tr)
	if resolution.Validation != StyleValidationValidated || resolution.Style.Register != StyleUnknown {
		t.Fatalf("validated lines never mix with proposed ones: %+v", resolution)
	}
	for _, id := range resolution.UsedLines {
		if id == 2 {
			t.Fatal("the proposed line is not used beside a validated one")
		}
	}
	only := ResolveStyle([]StyleLine{proposed}, StyleContext{}, tr)
	if only.Validation != StyleValidationProposed || only.Style.AddressForm != "vous" {
		t.Fatalf("a proposed line alone resolves unvalidated: %+v", only)
	}
}

func TestResolveStyleRefusedClosedAndUninformativeIgnored(t *testing.T) {
	tr := mustTranslator(t, "en")
	refused := styleLineFixture(1, StyleStatusRefused)
	refused.AddressForm = "tu"
	closed := styleLineFixture(2, StyleStatusValidated)
	closed.ValidTo = "2026-01-01T00:00:00Z"
	closed.AddressForm = "tu"
	empty := styleLineFixture(3, StyleStatusValidated)
	resolution := ResolveStyle([]StyleLine{refused, closed, empty}, StyleContext{}, tr)
	if resolution.Validation != StyleValidationValidated {
		t.Fatalf("the current line still decides the validation: %+v", resolution)
	}
	if len(resolution.UsedLines) != 0 {
		t.Fatalf("a line without a field is not used: %v", resolution.UsedLines)
	}
	if resolution.Reach != StyleReachDefault {
		t.Fatalf("no contributing person or group: reach %q", resolution.Reach)
	}
	joined := strings.Join(resolution.Explanation, "\n")
	if !strings.Contains(joined, "no line provides it") && !strings.Contains(joined, "nothing more") {
		t.Fatalf("the explanation says what is missing: %s", joined)
	}
}

func TestResolveStyleTieNewestAndScopeDescription(t *testing.T) {
	tr := mustTranslator(t, "en")
	older := styleLineFixture(1, StyleStatusValidated)
	older.AddressForm = "tu"
	newer := styleLineFixture(7, StyleStatusValidated)
	newer.AddressForm = "vous"
	resolution := ResolveStyle([]StyleLine{older, newer}, StyleContext{}, tr)
	if resolution.Style.AddressForm != "vous" {
		t.Fatalf("at equal specificity the newest line wins: %+v", resolution.Style)
	}
	line := styleLineFixture(1, StyleStatusValidated)
	line.PersonID = ptr(int64(4))
	description := DescribeStyleScope(line, tr)
	if !strings.Contains(description, "#4") {
		t.Fatalf("the scope names the person: %s", description)
	}
	withExamples := styleLineFixture(10, StyleStatusValidated)
	withExamples.Examples = []string{"one example"}
	below := styleLineFixture(9, StyleStatusValidated)
	below.Examples = []string{"lower example"}
	below.AddressForm = "tu"
	merged := ResolveStyle([]StyleLine{below, withExamples}, StyleContext{}, tr)
	if len(merged.Style.Examples) != 1 || merged.Style.Examples[0] != "one example" {
		t.Fatalf("the newest examples win as a whole: %+v", merged.Style)
	}
}

func TestParseStyleExamplesShapes(t *testing.T) {
	if got := ParseStyleExamples(""); len(got) != 0 {
		t.Fatalf("absent holds nothing: %v", got)
	}
	if got := ParseStyleExamples(`["a first example", "a second"]`); len(got) != 2 || got[1] != "a second" {
		t.Fatalf("a JSON list parses: %v", got)
	}
	if got := ParseStyleExamples("a plain example"); len(got) != 1 || got[0] != "a plain example" {
		t.Fatalf("unreadable text is one example: %v", got)
	}
	if got := ParseStyleExamples(`{"not": "a list"}`); len(got) != 0 {
		t.Fatalf("a JSON object holds no examples: %v", got)
	}
}

func TestResolveStyleTrustReachAndMissingExplanations(t *testing.T) {
	tr := mustTranslator(t, "en")
	groupLine := styleLineFixture(1, StyleStatusValidated)
	groupLine.GroupID = ptr(int64(4))
	groupLine.AddressForm = "vous"
	groupLine.Trust = ""
	defLine := styleLineFixture(2, StyleStatusValidated)
	defLine.Register = "neutre"
	context := StyleContext{Groups: []int64{4}}
	res := ResolveStyle([]StyleLine{defLine, groupLine}, context, tr)
	if res.Style.Trust != StyleTrustLow {
		t.Fatalf("empty trust should fall back to low, got %q", res.Style.Trust)
	}
	if res.Reach != StyleReachGroup {
		t.Fatalf("group without person should give group reach, got %q", res.Reach)
	}
	joined := strings.Join(res.Explanation, "\n")
	if !strings.Contains(joined, "notes") {
		t.Fatalf("expected missing field explanation, got %s", joined)
	}
	ownEmpty := styleLineFixture(3, StyleStatusValidated)
	ownEmpty.PersonID = ptr(int64(9))
	context.PersonID = ptr(int64(9))
	resOwn := ResolveStyle([]StyleLine{defLine, groupLine, ownEmpty}, context, tr)
	if resOwn.Reach != StyleReachGroup {
		t.Fatalf("non-contributing person line must not override group reach, got %q", resOwn.Reach)
	}
}
