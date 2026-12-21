package core

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// messageKeyShape is the shape of a message key: a reason that has it was not found in the catalogue.
var messageKeyShape = regexp.MustCompile(`^[a-z_]+(\.[a-z_0-9]+)+$`)

// checkSentence checks that a text is a sentence of the catalogue, every parameter filled in.
func checkSentence(t *testing.T, name, text string) {
	t.Helper()
	if text == "" || messageKeyShape.MatchString(text) || strings.ContainsAny(text, "{}") {
		t.Errorf("%s: %q is no finished sentence", name, text)
	}
}

// checkRefusals checks the codes of some refusals, in order, that each is a public code of the catalogue, and that each
// says why.
func checkRefusals(t *testing.T, name string, got []Refusal, want ...string) {
	t.Helper()
	if codes := refusalCodes(got); !slices.Equal(codes, want) {
		t.Errorf("%s: refusals %q, want %q", name, codes, want)
	}
	for _, r := range got {
		if entry, known := Lookup(r.Code); !known || entry.Public != r.Code {
			t.Errorf("%s: %q is no public code of the catalogue", name, r.Code)
		}
		checkSentence(t, name, r.Reason)
		if r.Rule == "" {
			t.Errorf("%s: refusal %q names no rule", name, r.Code)
		}
	}
}

// TestPreflightCodesAreInTheCatalogue checks every new code: public name and exit code.
func TestPreflightCodesAreInTheCatalogue(t *testing.T) {
	guardrails := []string{
		CodePreflightMissing, CodePreflightNotConfirmed, CodePreflightAlreadyUsed, CodePreflightActionDifferent,
		CodePreflightChannelDifferent, CodePreflightSpaceDifferent, CodePreflightAccountDifferent, CodePreflightEventDifferent,
		CodePreflightMessageDifferent, CodePreflightRecipientsDifferent, CodePreflightTextDifferent,
		CodePreflightMembersDifferent, CodePreflightNotMail, CodePreflightSubjectDifferent, CodePreflightAttachmentsDifferent,
		CodePreflightMailDifferent, CodePreflightBlockingAlert, CodeCommitmentWithoutMandate, CodeUndeclaredCommitment,
		CodeAutoMailForbidden, CodeRecipientForbidden, CodeRecipientMissing, CodeInvalidRecipients, CodeBlindCopy,
		CodeAttachmentForbidden, CodeInlineImageRefused, CodeProposalNotAnEmail, CodeProposalForOtherMessage,
		CodeProposalEmailDifferent, CodeMailChannelMissing, CodeDraftMode, CodeManualMark, CodeMailUncertain,
		CodeUnreadableSourceAttachments, CodeApprovalOutsideThread, CodeApprovalAlreadyUsed, CodeCannotCreateChat,
		CodeAgendaEventCancelled, CodeAgendaOwnerOrganizes, CodeAgendaEventIsBlock, CodeAgendaNotABlock,
		CodeAgendaDecisionOpposite,
	}
	stale := []string{CodePreflightExpired, CodeConversationMoved, CodeConversationNotReread, CodeOwnerWroteConversation}
	for exit, codes := range map[int][]string{3: guardrails, 6: stale} {
		for _, code := range codes {
			if entry, known := Lookup(code); !known || entry.Public != code {
				t.Errorf("%q is no public code of the catalogue", code)
			}
			if got := ExitCode(code); got != exit {
				t.Errorf("%q exits %d, want %d", code, got, exit)
			}
		}
	}
}

// TestSealText holds the seals `preflight.hash_texte` gives to the same texts.
func TestSealText(t *testing.T) {
	const evening = "15a421e4cf7651fe408f10eb19d401b65dd0e9ae7a60c50d126500c5902d37d7"
	for _, c := range []struct{ text, want string }{
		{"", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"Good evening", evening},
		{"  Good evening \n", evening},
		{"\x1cGood evening\x1f", evening},
		{"Line one\r\nLine two\rLine three", "46c949c0b79bc3c1eef1d2970222427b7a0e8d70233d4cc2429535f0f41a0e9a"},
		{"\u00a0Caf\u00e9 \U0001f916\u3000", "57410f7c1b86cd5939c654378a86228db186af6153479f263c4db4ea9232899f"},
		{"caf\u00e9", "850f7dc43910ff890f8879c0ed26fe697c93a067ad93a7d50f466a7028a9bf4e"},
		{"cafe\u0301", "81ef060bcd98adc7824eb5c1ada83c32491b16018e11e79f00ab9d09e04b015a"},
		{"\ufeffGood evening", "293a2798d474f607074e6723e27f580498cd45a056e6b4276251108b96f06b5f"},
		{"\u200bGood evening", "f0b3fe7b6022dabbcf6c918bdd79a887e7d669050a5ea99d9f49c8d21b99d406"},
		{"a\x00b", "59b271ae1bbcb1d31d41929817f4b16fb439eb4f31520b5ad1d5ce98920a7138"},
		{SealedReactionText("\U0001f44d", false), "1d0fae5ab84747205c0b0c9339c1c515545d7247455870913332df76a5776a36"},
		{SealedReactionText("\U0001f44d", true), "731b10d5a8fd11751ac4167f26d0fb33d1988e76989d4f2ad98b738dd5f63e36"},
	} {
		if got := SealText(c.text); got != c.want {
			t.Errorf("SealText(%+q) = %s, want %s", c.text, got, c.want)
		}
	}
	if got := SealText("a\xffb"); got != "" {
		t.Errorf("a text that is not valid UTF-8 has the seal %q", got)
	}
}

// TestSealMembers holds the seals `preflight.empreinte_membres` gives to the same compositions.
func TestSealMembers(t *testing.T) {
	const (
		pair    = "af57dada4e91468fea19119d4cf41852f7143a9d564ec27e740461b0d87e7a06"
		sharpS  = "74af2df60aa246f0ff94c4ccdf84214b9af33d3dca9e079e47b9bc770b7d4c77"
		plainI  = "2183cce8ca8f05aa3322c18bd1b547d42c11757e838b84a0d4d3e4b31bf4e1e1"
		dottedI = "a39993e7c382ed4d0ab6b14d72e4442223be36b529c57128d6b7aefb82c2291b"
	)
	for _, c := range []struct {
		members []string
		want    string
	}{
		{nil, ""},
		{[]string{"", "  ", "\x1c"}, ""},
		{[]string{"b@example.com", "a@example.com"}, pair},
		{[]string{" B@Example.com ", "a@example.com", "A@EXAMPLE.COM", ""}, pair},
		{[]string{"stra\u00dfe@example.com"}, sharpS},
		{[]string{"STRASSE@example.com"}, sharpS},
		{[]string{"ida@example.com"}, plainI},
		{[]string{"\x1cida@example.com\x1f"}, plainI},
		{[]string{"\u0130da@example.com"}, dottedI},
		{[]string{"Ida (sans adresse) [account-1]", "a@example.com"}, "ff44b899b685907e135bb688b5ae0f2829189304fbbbc7e1898ff0116197ffec"},
		{[]string{"\u03a3\u03b1\u03c2@example.com"}, "2626f8cce9fb90b447cf11d16e60b10e95fa8fe5552bf592ce69106c8f5fd707"},
		{[]string{"\U0001f600@example.com", "\uff5e@example.com"}, "64ae72a751079d979c19fc7a30dd4bf4b03d4991dd9f9aba2e7802808d6879a7"},
	} {
		if got := SealMembers(c.members); got != c.want {
			t.Errorf("SealMembers(%+q) = %q, want %q", c.members, got, c.want)
		}
	}
}

func TestSameSeal(t *testing.T) {
	seal := SealText("Good evening")
	for _, c := range []struct {
		confirmed, actual string
		want              bool
	}{
		{seal, seal, true},
		{seal, SealText("good evening"), false},
		{seal, "", false},
		{"", seal, false},
		{"", "", false},
		{"None", "None", false},
		{strings.ToUpper(seal), strings.ToUpper(seal), false},
		{seal[:63], seal[:63], false},
		{seal + "0", seal + "0", false},
	} {
		if got := sameSeal(c.confirmed, c.actual); got != c.want {
			t.Errorf("sameSeal(%q, %q) = %v, want %v", c.confirmed, c.actual, got, c.want)
		}
	}
}

func TestDistinctRefusals(t *testing.T) {
	a, again := Refusal{Code: CodeModeNever, Reason: "one", Rule: "x"}, Refusal{Code: CodeModeNever, Reason: "one", Rule: "y"}
	other, code := Refusal{Code: CodeModeNever, Reason: "two"}, Refusal{Code: CodeUnknownMode, Reason: "one"}
	if got := DistinctRefusals([]Refusal{a, other}, nil, []Refusal{again, code}); !reflect.DeepEqual(got, []Refusal{a, other, code}) {
		t.Errorf("distinct refusals: %+v", got)
	}
	if got := DistinctRefusals(); got == nil || len(got) != 0 {
		t.Errorf("no refusal: %#v", got)
	}
}
