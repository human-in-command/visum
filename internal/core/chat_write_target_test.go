package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestNewChatRefs(t *testing.T) {
	if ref, err := NewChatRef(12); err != nil || ref != "chat-nouveau:12" {
		t.Errorf("reference %q, %v", ref, err)
	}
	if ref, err := NewGroupRef([]int64{9, 2, 9}); err != nil || ref != "chat-groupe-nouveau:2,9" {
		t.Errorf("group reference %q, %v", ref, err)
	}
	for _, id := range []int64{0, -1} {
		if ref, err := NewChatRef(id); !errors.Is(err, ErrNewChatRecipients) || ref != "" {
			t.Errorf("person %d has the reference %q, %v", id, ref, err)
		}
	}
	for _, ids := range [][]int64{nil, {2}, {2, 2}, {0, 2}, {-1, 2}} {
		if ref, err := NewGroupRef(ids); !errors.Is(err, ErrNewChatRecipients) || ref != "" {
			t.Errorf("people %v have the reference %q, %v", ids, ref, err)
		}
	}
	if id, ok := PersonOfNewChatRef("chat-nouveau:12"); id != 12 || !ok {
		t.Errorf("person %d, %v", id, ok)
	}
	if ids, ok := PeopleOfNewGroupRef("chat-groupe-nouveau:2,9"); !slices.Equal(ids, []int64{2, 9}) || !ok {
		t.Errorf("people %v, %v", ids, ok)
	}
	if !IsNewChatRef("chat-nouveau:12") || !IsNewChatRef("chat-groupe-nouveau:2,9") {
		t.Error("new chat references should be recognized by IsNewChatRef")
	}
	for _, ref := range []string{
		"", "19:abc@thread.v2", "chat-nouveau:", "chat-nouveau:0", "chat-nouveau:-1", "chat-nouveau:12\n", " chat-nouveau:12", "chat-nouveau:1 2",
		"chat-nouveau:\u0661\u0662", "chat-nouveau:9223372036854775808", "chat-nouveau:2,9", "chat-nouveau:012", "chat-groupe-nouveau:2,2",
		"chat-groupe-nouveau:9,2", "chat-groupe-nouveau:02,9", "chat-groupe-nouveau:2", "chat-groupe-nouveau:2,",
		"chat-groupe-nouveau:2,0", "chat-groupe-nouveau:2,\u0669", "chat-groupe-nouveau:2,9223372036854775808",
	} {
		if id, ok := PersonOfNewChatRef(ref); ok || id != 0 {
			t.Errorf("%q is the person %d", ref, id)
		}
		if ids, ok := PeopleOfNewGroupRef(ref); ok || ids != nil {
			t.Errorf("%q is the people %v", ref, ids)
		}
		if IsNewChatRef(ref) {
			t.Errorf("%q is not a new chat reference", ref)
		}
		if NewConversationMembers(ref, true).NewConversation {
			t.Errorf("%q opens a conversation", ref)
		}
	}
}

// TestNewConversationMembers checks that a first message goes without members only when the connector reads them again.
func TestNewConversationMembers(t *testing.T) {
	for _, ref := range []string{"chat-nouveau:12", "chat-groupe-nouveau:2,9"} {
		if !NewConversationMembers(ref, true).NewConversation {
			t.Errorf("%q opens no conversation", ref)
		}
		if got := NewConversationMembers(ref, false); got.NewConversation {
			t.Errorf("%q opens a conversation nobody reads again: %+v", ref, got)
		}
	}
}

func TestChooseExistingChat(t *testing.T) {
	owner := []int64{1}
	chats := []KnownChat{
		{ID: 10, Type: ChannelTypeChat1a1, Ref: "a", Members: []int64{1, 2}, LastActivity: "2026-10-01T00:00:00Z"},
		{ID: 11, Type: ChannelTypeChat1a1, Ref: "b", Members: []int64{2}, LastActivity: "2026-10-03T00:00:00Z"},
		{ID: 12, Type: ChannelTypeChat1a1, Ref: "c", Members: []int64{2, 1}, LastActivity: "2026-10-01T00:00:00Z"},
		{ID: 13, Type: ChannelTypeChat1a1, Ref: "d", Members: []int64{1, 2, 3}, LastActivity: "2026-10-05T00:00:00Z"},
		{ID: 14, Type: ChannelTypeGroupChat, Ref: "e", Members: []int64{1, 2}, LastActivity: "2026-10-05T00:00:00Z"},
		{ID: 15, Type: ChannelTypeChat1a1, Ref: "chat-nouveau:2", Members: []int64{1, 2}, LastActivity: "2026-10-05T00:00:00Z"},
		{ID: 16, Type: ChannelTypeChat1a1, Ref: "chat-nouveau:x", Members: []int64{1, 2}, LastActivity: "2026-10-05T00:00:00Z"},
		{ID: 17, Type: ChannelTypeGroupChat, Ref: "f", Members: []int64{1, 3, 2}},
		{ID: 18, Type: ChannelTypeGroupChat, Ref: "chat-groupe-nouveau:2,3", Members: []int64{1, 2, 3}},
	}
	if chosen, others := ChooseExistingChat(chats, 2, owner); chosen != 11 || !slices.Equal(others, []int64{12, 10}) {
		t.Errorf("chat %d, others %v", chosen, others)
	}
	if chosen, others := ChooseExistingChat(chats, 4, owner); chosen != 0 || len(others) != 0 {
		t.Errorf("chat %d of a person without any, others %v", chosen, others)
	}
	selfChats := append(chats, KnownChat{ID: 19, Type: ChannelTypeChat1a1, Ref: "wa:self", Members: []int64{1}})
	if chosen, others := ChooseExistingChat(selfChats, 1, owner); chosen != 19 || len(others) != 0 {
		t.Errorf("owner self-chat %d, others %v", chosen, others)
	}
	thirdParty := KnownChat{
		ID: 20, Type: ChannelTypeChat1a1, Ref: "sms:shortcode", Members: []int64{1},
		LastActivity: "2026-10-09T00:00:00Z", HasNonOwnerMessage: true,
	}
	if chosen, others := ChooseExistingChat([]KnownChat{thirdParty}, 1, owner); chosen != 0 || len(others) != 0 {
		t.Errorf("third-party chat taken for the owner's: %d, others %v", chosen, others)
	}
	mixed := []KnownChat{thirdParty, {ID: 19, Type: ChannelTypeChat1a1, Ref: "wa:self", Members: []int64{1}}}
	if chosen, others := ChooseExistingChat(mixed, 1, owner); chosen != 19 || len(others) != 0 {
		t.Errorf("owner self-chat beside a third-party one %d, others %v", chosen, others)
	}
	answered := []KnownChat{{ID: 21, Type: ChannelTypeChat1a1, Ref: "g", Members: []int64{1, 2}, HasNonOwnerMessage: true}}
	if chosen, _ := ChooseExistingChat(answered, 2, owner); chosen != 21 {
		t.Errorf("chat a contact wrote in %d", chosen)
	}
	if got := ExistingGroups(chats, []int64{3, 2}, owner); !slices.Equal(got, []int64{17}) {
		t.Errorf("groups %v", got)
	}
}

func TestResolveChatTarget(t *testing.T) {
	account := func(v string) PersonIdentity { return PersonIdentity{identityAccount, v} }
	mail := func(v string) PersonIdentity { return PersonIdentity{identityMail, v} }
	for _, c := range []struct {
		name             string
		identities       []PersonIdentity
		user, by         string
		refused, warning bool
	}{
		{"account", []PersonIdentity{account(" acc-1 "), mail("ida@example.com")}, "acc-1", identityAccount, false, false},
		{"account given twice", []PersonIdentity{account("acc-1"), account("acc-1")}, "acc-1", identityAccount, false, false},
		{"address", []PersonIdentity{mail("Ida@Example.com"), mail("ida@example.com")}, "ida@example.com", identityMail, false, true},
		{"account and two addresses", []PersonIdentity{account("acc-1"), mail("a@example.com"), mail("b@example.com")}, "acc-1", identityAccount, false, false},
		{"two accounts", []PersonIdentity{account("acc-1"), account("acc-2")}, "", "", true, false},
		{"two addresses", []PersonIdentity{mail("a@example.com"), mail("b@example.com")}, "", "", true, false},
		{"address that does not read", []PersonIdentity{mail("nope")}, "", "", true, false},
		{"blank identities", []PersonIdentity{account(" "), mail("")}, "", "", true, false},
		{"none", nil, "", "", true, false},
	} {
		got := ResolveChatTarget(c.identities, mustTranslator(t, "en"))
		if got.User != c.user || got.By != c.by || (got.Refusal != "") != c.refused || (got.Warning != "") != c.warning {
			t.Errorf("%s: %+v", c.name, got)
		}
		if c.refused {
			checkSentence(t, c.name, got.Refusal)
		}
	}
}

func TestResolveMessagingTarget(t *testing.T) {
	phone := func(v string) PersonIdentity { return PersonIdentity{identityPhone, v} }
	messaging := func(v string) PersonIdentity { return PersonIdentity{identityMessaging, v} }
	for _, c := range []struct {
		name, prefix string
		identities   []PersonIdentity
		user, ref    string
	}{
		{"text message", "sms", []PersonIdentity{phone("+33 6 39 98 01 02")}, "+33639980102", "sms:+33639980102"},
		{"the same number twice", "sms:", []PersonIdentity{phone("+33639980102"), phone("06 39 98 01 02")}, "+33639980102", "sms:+33639980102"},
		{"WhatsApp by phone", "wa", []PersonIdentity{phone("+33639980102")}, "33639980102@s.whatsapp.net", "wa:33639980102@s.whatsapp.net"},
		{"messaging id first", "wa", []PersonIdentity{phone("+33639980102"), messaging("wa:abc@lid"), messaging("signal:x")}, "abc@lid", "wa:abc@lid"},
		{"messaging id left aside", "sms", []PersonIdentity{messaging("sms:x"), phone("+33639980102")}, "+33639980102", "sms:+33639980102"},
		{"two messaging ids", "wa", []PersonIdentity{messaging("wa:a"), messaging("wa:b")}, "", ""},
		{"empty messaging id", "wa", []PersonIdentity{messaging("wa:")}, "", ""},
		{"two numbers", "sms", []PersonIdentity{phone("+33639980102"), phone("+33639980103")}, "", ""},
		{"number that does not read", "sms", []PersonIdentity{phone("call me")}, "", ""},
		{"no identity", "wa", nil, "", ""},
		{"no connector", "", []PersonIdentity{phone("+33639980102")}, "", ""},
		{"blank connector", " :", []PersonIdentity{phone("+33639980102")}, "", ""},
	} {
		got := ResolveMessagingTarget(c.identities, c.prefix, "33", mustTranslator(t, "en"))
		if got.User != c.user || got.Ref != c.ref || (got.Refusal == "") != (c.user != "") {
			t.Errorf("%s: %+v", c.name, got)
		}
		if got.Refusal != "" {
			checkSentence(t, c.name, got.Refusal)
		}
	}
}

func TestChooseChatAccount(t *testing.T) {
	for _, c := range []struct {
		name, requested, first string
		others                 []string
		want                   string
		refused                bool
	}{
		{"default", "", "work", []string{"home"}, "work", false},
		{"requested", " home ", "work", []string{"home"}, "home", false},
		{"requested, the default one", "work", "work", nil, "work", false},
		{"requested, does not reach them", "club", "work", []string{"home"}, "", true},
		{"one other", "", "", []string{"home", " home", ""}, "home", false},
		{"two others", "", "", []string{"home", "club"}, "", true},
		{"none", "", "", nil, "", false},
	} {
		account, refusal := ChooseChatAccount(c.requested, c.first, c.others, mustTranslator(t, "en"))
		if account != c.want || (refusal != "") != c.refused {
			t.Errorf("%s: account %q, refusal %q", c.name, account, refusal)
		}
		if c.refused {
			checkSentence(t, c.name, refusal)
		}
	}
}

func TestResolveGroupTargets(t *testing.T) {
	tr := mustTranslator(t, "en")
	person := func(id int64, name, kind, value string) PersonIdentities {
		return PersonIdentities{PersonID: id, Name: name, Identities: []PersonIdentity{{kind, value}}}
	}
	ida, lou := person(2, "Ida", identityAccount, "acc-2"), person(3, "Lou", identityMail, "lou@example.com")
	for _, c := range []struct {
		name               string
		people             []PersonIdentities
		refusals, warnings int
	}{
		{"two people", []PersonIdentities{ida, lou}, 0, 1},
		{"one person", []PersonIdentities{ida}, 1, 0},
		{"nobody", nil, 1, 0},
		{"one nobody can reach", []PersonIdentities{ida, {PersonID: 4, Name: "Eve"}}, 1, 0},
		{"the same account twice", []PersonIdentities{ida, person(4, "Eve", identityAccount, "ACC-2")}, 1, 0},
	} {
		got := ResolveGroupTargets(c.people, tr)
		if len(got.Targets) != len(c.people) || len(got.Refusals) != c.refusals || len(got.Warnings) != c.warnings {
			t.Errorf("%s: %+v", c.name, got)
		}
		checkRefusals(t, c.name, NewChatRefusals(got.Refusals, "chat", tr), slices.Repeat([]string{CodeCannotCreateChat}, min(1, c.refusals))...)
	}
}

func TestPairMemberGaps(t *testing.T) {
	tr := mustTranslator(t, "en")
	owner := ChatPerson{Name: "Me", AccountID: "acc-me", Mails: []string{"me@example.com"}}
	person := ChatPerson{Name: "Ida", AccountID: "acc-2", Mails: []string{"ida@example.com"}}
	me, ida := ChatMember{Name: "Me", AccountID: "ACC-ME"}, ChatMember{Name: "Ida", Mail: "Ida@example.com", MailCertain: true}
	eve := ChatMember{Name: "Eve", AccountID: "e1", Mail: "eve@example.com"}
	unsafe := ida
	unsafe.MailCertain = false
	for _, c := range []struct {
		name    string
		members []ChatMember
		person  ChatPerson
		want    int
	}{
		{"the two of them", []ChatMember{me, ida}, person, 0},
		{"nobody read", nil, person, 3},
		{"the owner alone", []ChatMember{me}, person, 2},
		{"the person alone", []ChatMember{ida}, person, 2},
		{"somebody else instead", []ChatMember{me, eve}, person, 2},
		{"somebody more", []ChatMember{me, ida, eve}, person, 2},
		{"address the source does not guarantee", []ChatMember{me, unsafe}, person, 2},
		{"a person nobody describes", []ChatMember{me, {}}, ChatPerson{}, 2},
		{"the owner as the person", []ChatMember{me, me}, ChatPerson{AccountID: "acc-me"}, 1},
	} {
		got := PairMemberGaps(c.members, owner, c.person, tr)
		if len(got) != c.want {
			t.Errorf("%s: %q, want %d gaps", c.name, got, c.want)
		}
		for _, text := range got {
			checkSentence(t, c.name, text)
		}
	}
	want := []string{"the target person is missing from the re-read chat", "unexpected member(s): eve@example.com (unverified address) [e1]"}
	if got := PairMemberGaps([]ChatMember{me, eve}, owner, person, tr); !slices.Equal(got, want) {
		t.Errorf("gaps %q, want %q", got, want)
	}
}

func TestGroupMemberGaps(t *testing.T) {
	tr := mustTranslator(t, "en")
	owner := ChatPerson{Name: "Me", AccountID: "acc-me"}
	recipients := []ChatPerson{{Name: "Ida", AccountID: "a1"}, {Name: "Lou", Mails: []string{"lou@example.com"}}}
	me, ida := ChatMember{AccountID: "acc-me"}, ChatMember{Name: "Ida", AccountID: "a1"}
	lou, eve := ChatMember{Name: "Lou", Mail: "lou@example.com", MailCertain: true}, ChatMember{Name: "Eve"}
	for _, c := range []struct {
		name       string
		members    []ChatMember
		recipients []ChatPerson
		want       []string
	}{
		{"all of them", []ChatMember{lou, me, ida}, recipients, nil},
		{"one twice, one missing", []ChatMember{me, ida, ida}, recipients, []string{"Ida appears 2 times in the re-read chat", "Lou is missing from the re-read chat"}},
		{"one more", []ChatMember{me, ida, lou, eve}, recipients, []string{"4 members in the chat (3 expected: the owner and 2 recipients)", "unexpected member(s): Eve"}},
	} {
		if got := GroupMemberGaps(c.members, owner, c.recipients, tr); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := GroupMemberGaps([]ChatMember{me, ida}, owner, recipients[:1], tr); len(got) != 1 {
		t.Errorf("a group for one recipient: %q", got)
	}
	if got := GroupMemberGaps(nil, owner, recipients, tr); len(got) != 4 {
		t.Errorf("a group nobody read: %q", got)
	}
}

func TestPairChatRefusalNamesTheMissingIdentity(t *testing.T) {
	tr := mustTranslator(t, "en")
	noIdentity := ResolveChatTarget(nil, tr)
	if noIdentity.Refusal == "" {
		t.Fatal("a person with no identity cannot be reached")
	}
	refusal := PairChatRefusal("Nadia Example", noIdentity, tr)
	if refusal == nil || len(refusal.Refusals) != 1 {
		t.Fatalf("expected one refusal, got %v", refusal)
	}
	got := refusal.Refusals[0]
	if got.Code != CodeCannotCreateChat {
		t.Errorf("code: %q, want %q", got.Code, CodeCannotCreateChat)
	}
	if got.Fix == nil || !strings.Contains(*got.Fix, "identifier") || !strings.Contains(*got.Fix, "connector") {
		t.Errorf("the fix names the missing identifier or connector: %+v", got.Fix)
	}
	if !strings.Contains(got.Reason, "Nadia Example") || !strings.Contains(got.Reason, "account_id") {
		t.Errorf("the reason names the person and the missing identity: %q", got.Reason)
	}
	reachable := ResolveChatTarget([]PersonIdentity{{identityAccount, "acc-1"}}, tr)
	if PairChatRefusal("Nadia Example", reachable, tr) != nil {
		t.Error("a reachable person is no refusal: the caller may offer the pre-flight")
	}
	group := NewChatRefusals([]string{"Nadia Example : " + noIdentity.Refusal}, "rule", tr)
	if len(group) != 1 || group[0].Fix == nil || !strings.Contains(*group[0].Fix, "connector") {
		t.Errorf("a group refusal carries the same remedy: %+v", group)
	}
	if got := NewChatRefusals(nil, "rule", tr); len(got) != 0 {
		t.Errorf("no sentence, no refusal: %+v", got)
	}
}

func TestExpectedPerson(t *testing.T) {
	tr := mustTranslator(t, "en")
	target := ResolveChatTarget([]PersonIdentity{{identityMail, "ida@example.com"}}, tr)
	if got := target.ExpectedPerson(); got.Name != "ida@example.com" || !slices.Equal(got.Mails, []string{"ida@example.com"}) {
		t.Errorf("expected person %+v", got)
	}
	if got := (ChatTarget{}).ExpectedPerson(); got.Name != "?" || (ChatMember{MailCertain: true}).is(got) {
		t.Errorf("nobody is somebody: %+v", got)
	}
}
