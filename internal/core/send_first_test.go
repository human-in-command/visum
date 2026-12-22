// Tests of a first message: the answer of its dry run and of its send, its own refusals, and the calls a conversation
// not created yet would take.

//nolint:misspell // the internal keys and values are French, as Python keeps them
package core

import (
	"reflect"
	"strings"
	"testing"
)

func firstSummary(html *string) FirstSendSummary {
	return FirstSendSummary{Mode: SendMode{Send: SendProposal, Mark: MarkMarquee}, DefaultMark: MarkMarquee,
		TargetKind: TargetChat, MarkedText: "Hi", Refusals: []Refusal{}, People: "Daniel Okafor", Channel: "Daniel",
		HTML: html}
}

func TestFirstSendSummaryValue(t *testing.T) {
	tr := mustTranslator(t, "en")
	html := "<p>Hi</p>"
	keys := FirstSendSummaryValue(firstSummary(&html), tr).Object.Keys()
	want := []string{"marque_calculee", "autorise", "simule", "mode", "voie", "marque", "marque_defaut",
		"marque_surchargee", "type_cible", "texte_final", "taille_texte", "refus", "explication_mode", "personne", "canal",
		"nouveau_chat", "preflight", "taille_html_octets", "limite_html_octets", "html", "html_teams"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys %v", keys)
	}
	plain := firstSummary(nil)
	plain.Plain, plain.Limit = true, 160
	creation := ObjectValue(NewOrderedObject(Field{Key: "personne", Value: StringValue("Daniel Okafor")}))
	plain.Creation = &creation
	value := FirstSendSummaryValue(plain, tr)
	keys = value.Object.Keys()
	if keys[17] != "limite" || keys[18] != "creation_du_chat" || len(keys) != 19 {
		t.Errorf("plain keys %v", keys)
	}
	if preflight, _ := value.Object.Get("preflight"); !strings.HasPrefix(preflight.Text, "missing") {
		t.Errorf("no pre-flight reads as missing: %q", preflight.Text)
	}
}

func TestFirstSendDoneValue(t *testing.T) {
	tr := mustTranslator(t, "en")
	html := "<p>Hi</p>"
	value := FirstSendDoneValue(firstSummary(&html), FirstSendDone{SendID: 9, ProposalID: 4, ChannelID: 2,
		MessageRef: "m-1", Status: 201, Approval: "-", Journal: "/j", Commitment: true}, tr)
	keys := value.Object.Keys()
	tail := keys[len(keys)-12:]
	want := []string{"envoye", "envoi_id", "proposition_id", "ref_message", "http", "canal_id", "chat", "parole",
		"journal", "compte_rendu", "html", "a_noter"}
	if !reflect.DeepEqual(tail, want) {
		t.Fatalf("tail %v", tail)
	}
	if chat, _ := value.Object.Get("chat"); chat.Kind != ValueNull {
		t.Errorf("an existing chat has no created id: %v", chat.Kind)
	}
	if note, _ := value.Object.Get("a_noter"); !strings.Contains(note.Text, "ID") {
		t.Errorf("a first message names no message: %q", note.Text)
	}
}

func TestFirstSendRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	if got := FirstSendRefusals(FirstSendChecks{PairTarget: &ChatTarget{User: "u"}}, tr); len(got) != 0 {
		t.Fatalf("nothing to refuse: %+v", got)
	}
	send := int64(12)
	got := FirstSendRefusals(FirstSendChecks{PairTarget: &ChatTarget{Refusal: "no account"},
		GroupRefusals: []string{"a", "b"}, UncertainSend: &send}, tr)
	for _, r := range got {
		if !r.RuleFirst {
			t.Errorf("rule before reason: %+v", r)
		}
	}
	if len(got) != 3 || got[0].Code != CodeCannotCreateChat || got[2].Code != CodeUncertainSendInChat ||
		!strings.Contains(got[2].Reason, "#12") {
		t.Fatalf("refusals %+v", got)
	}
	if code, _ := SendRefusalValue(got[2]).Object.Get("code"); code.Text != "envoi_incertain" {
		t.Errorf("internal code %q", code.Text)
	}
}

func TestPlannedPairCalls(t *testing.T) {
	tr := mustTranslator(t, "en")
	if calls := PlannedPairCalls(ChatTarget{}, "pseudo:1", tr); len(calls.List) != 0 {
		t.Fatalf("no account, no call: %v", calls.List)
	}
	calls := PlannedPairCalls(ChatTarget{User: "daniel@x", By: "mail"}, "pseudo:1", tr)
	if len(calls.List) != 4 {
		t.Fatalf("calls %v", calls.List)
	}
	members, _ := calls.List[0].Object.Get("membres")
	if members.List[1].Text != "daniel@x (mail)" {
		t.Errorf("invited %q", members.List[1].Text)
	}
	if base, _ := calls.List[3].Object.Get("base"); !strings.Contains(base.Text, "pseudo:1") {
		t.Errorf("base %q", base.Text)
	}
}

func TestPlannedGroupCalls(t *testing.T) {
	tr := mustTranslator(t, "en")
	targets := GroupTargets{Targets: []ChatTarget{{Name: "A", User: "a@x", By: "mail"}, {Name: "B", User: "b@x",
		By: "mail"}}}
	if calls := PlannedGroupCalls(GroupTargets{Refusals: []string{"x"}}, "g", "", "", tr); len(calls.List) != 0 {
		t.Fatalf("a refused group plans nothing: %v", calls.List)
	}
	calls := PlannedGroupCalls(targets, "g", "", "", tr)
	if len(calls.List) != 4 {
		t.Fatalf("calls %v", calls.List)
	}
	if topic, _ := calls.List[0].Object.Get("topic"); topic.Kind != ValueNull {
		t.Errorf("no title is null: %v", topic.Kind)
	}
	again := PlannedGroupCalls(targets, "g", "Title", "19:abc", tr)
	if len(again.List) != 3 {
		t.Fatalf("an already created group is not created again: %v", again.List)
	}
	if path, _ := again.List[0].Object.Get("chemin"); path.Text != "/chats/19:abc/members" {
		t.Errorf("path %q", path.Text)
	}
}

func TestFirstSendReportSummary(t *testing.T) {
	tr := mustTranslator(t, "en")
	if got := FirstSendReportSummary(7, tr); got != "Automatic send #7" {
		t.Errorf("summary %q", got)
	}
	refused := "refuse"
	got := SendProposalRefusals(SendProposalCheck{Proposal: ProposalDecision{Present: true, Answer: &refused},
		FirstMessage: true}, tr)
	if len(got) != 1 || !strings.Contains(got[0].Reason, "refused by the owner") {
		t.Errorf("refusals %+v", got)
	}
}
