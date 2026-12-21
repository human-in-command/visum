// Tests of the creation of a conversation by its first message: who each member read again is, and what a failure
// answers.

//nolint:misspell // the internal keys and values are French, as Python keeps them
package core

import (
	"errors"
	"strings"
	"testing"
)

func TestCorrespondence(t *testing.T) {
	got := Correspondence([]ChatTarget{{AccountID: "aad-1", User: "a@x", By: "mail"}, {Mail: "b@x"}}, []int64{4, 5, 6})
	if len(got) != 3 || got[0].Mail != "a@x" || got[0].AccountID != "aad-1" || got[1].Mail != "b@x" ||
		got[2].PersonID != 6 || got[2].Mail != "" {
		t.Fatalf("correspondence %+v", got)
	}
}

func TestCreatedChatMembers(t *testing.T) {
	owner := int64(1)
	phone := func(s string) string { return strings.ReplaceAll(s, " ", "") }
	in := CreatedMembersInput{
		Members: []SourcePerson{{Name: "Me", AccountID: "me"}, {Name: "A", Mail: "A@x"}, {Name: "B", AccountID: "aad-b"},
			{Name: "Known", Mail: "known@x"}, {Name: "Stranger", Mail: "s@x", MailUncertain: true}},
		Owner: SourceAccount{AccountID: "me"}, OwnerID: &owner,
		Correspondence: []ChatCorrespondence{{PersonID: 4, Mail: "a@x"}, {PersonID: 5, AccountID: "AAD-B"}},
		KnownMails:     map[string]bool{"known@x": true}, KnownRefs: map[string]bool{}, Phone: phone,
	}
	got := CreatedChatMembers(in)
	if len(got) != 4 {
		t.Fatalf("members %+v", got)
	}
	four, five := int64(4), int64(5)
	want := []*int64{&owner, &four, &five, nil}
	for i, m := range got {
		if (m.PersonID == nil) != (want[i] == nil) || (m.PersonID != nil && *m.PersonID != *want[i]) {
			t.Errorf("member %d %+v", i, m)
		}
	}
	in.Correspondence = in.Correspondence[:1]
	if pair := CreatedChatMembers(in); *pair[3].PersonID != 4 {
		t.Errorf("a conversation of two ties any other member to its person: %+v", pair[3])
	}
}

func TestCreatedChatMembersNilPhone(t *testing.T) {
	owner := int64(1)
	in := CreatedMembersInput{
		Members: []SourcePerson{
			{Name: "Me", Mail: "ME@x", Phone: "+33600000001"},
			{Name: "Other", Phone: "+33600000002"},
		},
		Owner:          SourceAccount{Addresses: []string{"me@x"}, Phones: []string{"+33600000001"}},
		OwnerID:        &owner,
		Correspondence: []ChatCorrespondence{{PersonID: 4}},
		KnownMails:     map[string]bool{},
		KnownRefs:      map[string]bool{},
	}
	got := CreatedChatMembers(in)
	if len(got) != 2 || got[0].PersonID == nil || *got[0].PersonID != owner ||
		got[1].PersonID == nil || *got[1].PersonID != 4 {
		t.Fatalf("members %+v", got)
	}
}

func TestCreatedMembersRefusal(t *testing.T) {
	tr := mustTranslator(t, "en")
	failure := &ConnectorError{Code: CodeExternal, Reason: "members differ", Gaps: []string{"one more"},
		Leftover: ConnectorLeftover{ChatRef: "19:abc"}}
	err := CreatedMembersRefusal(failure, " ; kept", tr)
	var refused *RefusalsError
	if !errors.As(err, &refused) || len(refused.Refusals) != 1 {
		t.Fatalf("refusal %v", err)
	}
	r := refused.Refusals[0]
	if r.Code != CodeUnexpectedMember || r.Reason != "members differ ; kept" || len(r.Details) != 2 ||
		r.Details[0].Value.Text != "19:abc" {
		t.Errorf("refusal %+v", r)
	}
}

func TestUncertainGroupCreation(t *testing.T) {
	tr := mustTranslator(t, "en")
	err := UncertainGroupCreation(9, "A, B", errors.New(strings.Repeat("x", 300)), tr)
	var failure *ConnectorError
	if !errors.As(err, &failure) || failure.Code != CodeWriteUncertain || !strings.Contains(failure.Reason, "#9") ||
		strings.Contains(failure.Reason, strings.Repeat("x", 201)) {
		t.Fatalf("failure %v", err)
	}
	if !strings.Contains(GroupLeftWithoutMessage("19:abc", 3, tr), "#3") {
		t.Error("the channel is named")
	}
}
