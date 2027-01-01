package core

import (
	"strings"
	"testing"
)

func validProposal() StyleProposal {
	address := "tu"
	register := "familier"
	trust := "moyenne"
	return StyleProposal{
		Person: "fixture-person", HasPerson: true,
		AddressForm: &address, Register: &register, Trust: &trust,
		Examples: []string{"a short example"}, HasExamples: true, ExamplesValid: true,
	}
}

func TestValidateStyleProposalOK(t *testing.T) {
	tr := mustTranslator(t, "en")
	ok, errorsList := ValidateStyleProposal(validProposal(), tr)
	if !ok || len(errorsList) != 0 {
		t.Fatalf("a plain proposal passes: %v", errorsList)
	}
}

func TestValidateStyleProposalRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	noPerson := validProposal()
	noPerson.HasPerson = false
	noPerson.Person = ""
	if ok, _ := ValidateStyleProposal(noPerson, tr); ok {
		t.Fatal("the person is required")
	}
	badEnum := validProposal()
	bad := "shouty"
	badEnum.AddressForm = &bad
	badEnum.ExtraFields = []string{"couleur"}
	ok, errorsList := ValidateStyleProposal(badEnum, tr)
	if ok || len(errorsList) < 2 {
		t.Fatalf("enums out of range and unknown fields are refused: %v", errorsList)
	}
	exclusive := validProposal()
	channelType := "chat_1a1"
	channel := "fixture channel"
	exclusive.ChannelType = &channelType
	exclusive.Channel = &channel
	if ok, _ := ValidateStyleProposal(exclusive, tr); ok {
		t.Fatal("channel and channel type are exclusive")
	}
	badType := validProposal()
	oddType := "carrier-pigeon"
	badType.ChannelType = &oddType
	if ok, _ := ValidateStyleProposal(badType, tr); ok {
		t.Fatal("an unknown channel type is refused")
	}
	empty := StyleProposal{Person: "fixture-person", HasPerson: true}
	if ok, _ := ValidateStyleProposal(empty, tr); ok {
		t.Fatal("a proposal with no informative field is refused")
	}
}

func TestValidateStyleProposalExamplesAndLengths(t *testing.T) {
	tr := mustTranslator(t, "en")
	tooMany := validProposal()
	tooMany.Examples = make([]string, 11)
	for i := range tooMany.Examples {
		tooMany.Examples[i] = "example"
	}
	if ok, _ := ValidateStyleProposal(tooMany, tr); ok {
		t.Fatal("more than ten examples is refused")
	}
	blank := validProposal()
	blank.Examples = []string{"   "}
	if ok, _ := ValidateStyleProposal(blank, tr); ok {
		t.Fatal("a blank example is refused")
	}
	long := validProposal()
	longOpening := strings.Repeat("x", 121)
	long.Opening = &longOpening
	ok, errorsList := ValidateStyleProposal(long, tr)
	if ok {
		t.Fatal("an opening past its bound is refused")
	}
	found := false
	for _, message := range errorsList {
		if strings.Contains(message, "121") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the refusal names the length: %v", errorsList)
	}
}

func TestNormalizeAndCompareStyleValues(t *testing.T) {
	prop := validProposal()
	opening := "  Dear fixture reader  "
	prop.Opening = &opening
	values := NormalizeStyleProposal(prop)
	if values.AddressForm != "tu" || values.Opening == nil || *values.Opening != "Dear fixture reader" {
		t.Fatalf("normalization trims and fills: %+v", values)
	}
	if values.Examples == nil || !strings.Contains(*values.Examples, "a short example") {
		t.Fatalf("examples normalize to JSON text: %+v", values.Examples)
	}
	line := StyleLine{
		AddressForm: "tu", Register: "familier", Length: StyleUnknown, Emojis: StyleUnknown,
		Opening: values.Opening, Examples: []string{"a short example"}, Trust: "moyenne",
	}
	if !SameStyleValues(line, values) {
		t.Fatal("the same values compare equal")
	}
	line.AddressForm = "vous"
	if SameStyleValues(line, values) {
		t.Fatal("a differing field compares unequal")
	}
	empty := NormalizeStyleProposal(StyleProposal{})
	if empty.AddressForm != StyleUnknown || empty.Trust != StyleTrustLow || empty.Examples != nil {
		t.Fatalf("defaults: %+v", empty)
	}
}

func TestParseStyleCorrectionsAndAddressFromFact(t *testing.T) {
	tr := mustTranslator(t, "en")
	corrections, err := ParseStyleCorrections([]string{
		"tutoiement=vous", "exemples=[\"one example\", \"two\"]", "notes=  kept as written ",
	}, tr)
	if err != nil {
		t.Fatal(err)
	}
	if corrections.AddressForm == nil || *corrections.AddressForm != "vous" || len(corrections.Examples) != 2 {
		t.Fatalf("corrections parse: %+v", corrections)
	}
	pipe, err := ParseStyleCorrections([]string{"exemples=one part | two parts"}, tr)
	if err != nil || len(pipe.Examples) != 2 || pipe.Examples[1] != "two parts" {
		t.Fatalf("pipe examples: %+v err %v", pipe, err)
	}
	if _, err := ParseStyleCorrections([]string{"no-equals"}, tr); err == nil {
		t.Fatal("an item without = is refused")
	}
	if _, err := ParseStyleCorrections([]string{"confidence=high"}, tr); err == nil {
		t.Fatal("an unknown correction field is refused")
	} else {
		wantList := "address_form, register, length, emojis, opening, closing, language, notes, examples, trust"
		if !strings.Contains(err.Error(), `unknown field "confidence"`) || !strings.Contains(err.Error(), wantList) {
			t.Fatalf("unknown field refusal = %q, want field name and English list %q", err.Error(), wantList)
		}
		if strings.Contains(err.Error(), "tutoiement") || strings.Contains(err.Error(), "confiance") {
			t.Fatalf("unknown field refusal leaks French names: %q", err.Error())
		}
	}
	if _, err := ParseStyleCorrections([]string{"exemples=[bad json"}, tr); err == nil {
		t.Fatal("unreadable JSON examples are refused")
	}
	if got := AddressFormFromFact("on se tutoie, tu sais"); got != "tu" {
		t.Fatalf("informal fact: %s", got)
	}
	if got := AddressFormFromFact("vous pouvez y aller"); got != "vous" {
		t.Fatalf("formal fact: %s", got)
	}
	if got := AddressFormFromFact("tu ou vous selon les jours"); got != "variable" {
		t.Fatalf("both facts: %s", got)
	}
	if got := AddressFormFromFact("nothing usable"); got != StyleUnknown {
		t.Fatalf("neither fact: %s", got)
	}
}

func TestStyleValidationText(t *testing.T) {
	tr := mustTranslator(t, "en")
	opening := "Dear fixture reader,"
	line := StyleToValidateLine{
		ID: 4, ChannelScope: "all channels", AddressForm: "tu", Register: StyleUnknown,
		Length: "courte", Emojis: "jamais", Opening: &opening,
		Examples: []string{"first example", "second example", "third example"}, Trust: "moyenne",
	}
	text := StyleValidationText("Fixture Person", "all topics", []StyleToValidateLine{line}, tr)
	if !strings.Contains(text, "#4") || !strings.Contains(text, "first example") {
		t.Fatalf("the text names the line and an example: %s", text)
	}
	if strings.Contains(text, "third") {
		t.Fatalf("only two examples are quoted: %s", text)
	}
	if !strings.Contains(text, "Dear fixture reader") {
		t.Fatalf("the opening is quoted: %s", text)
	}
}
