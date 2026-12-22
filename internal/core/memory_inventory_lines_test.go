// Pure unit tests of the inventory answer built from typed rows (`BuildInventory`): each line
// (volumes, span in local time, card, trust, mandates, follow rules, statuses, titles, topics,
// links), the unattached detail, the floor, the status filter, the order, the limit and the
// summary; then the style validation, the presentation reasons and the free members count.
package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// inventoryFixture is the owner (1), a contact with exchanges both ways (2) and a silent one (3):
// a mail channel (10), a one-to-one chat (11), an agent message that never counts, and an owner
// message in a one-to-one chat where nobody else wrote (12).
func inventoryFixture() InventoryFacts {
	mandate := int64(40)
	return InventoryFacts{
		OwnerID: 1,
		Messages: []InventoryMessage{
			invMsg(20, 10, ChannelTypeMail, 2, SenderOther, true, false, "2026-10-01T09:00:00Z"),
			invMsg(21, 10, ChannelTypeMail, 1, SenderOwner, true, false, "2026-10-02T09:00:00Z"),
			invMsg(22, 11, ChannelTypeChat1a1, 2, SenderOther, true, false, "2026-10-03T09:00:00Z"),
			invMsg(23, 11, ChannelTypeChat1a1, 1, SenderOwner, true, false, "2026-10-04T09:00:00Z"),
			invMsg(24, 10, ChannelTypeMail, 2, SenderAgent, true, false, "2026-10-05T09:00:00Z"),
			invMsg(25, 12, ChannelTypeChat1a1, 1, SenderOwner, true, false, "2026-10-06T09:00:00Z"),
		},
		MailRecipients: map[int64][]int64{21: {2}},
		ChannelMembers: map[int64][]int64{11: {2}},
		People: []InventoryPerson{
			{ID: 2, Slug: "acc-2", Name: "Alex Example"},
			{ID: 3, Slug: "acc-3", Name: "Blair Sample"},
		},
		ChannelTitles: map[int64]string{10: "Mail Ten", 11: "Chat Eleven", 12: "Chat Twelve"},
		HasFacts:      map[int64]bool{2: true},
		Trust:         map[int64]string{2: "haute"},
		Mandates:      map[int64][]MandateRef{2: {{Rule: 5, Send: "auto", Mark: "marquee", Mandate: &mandate}}},
		FollowUp:      map[int64][]FollowRef{2: {{Rule: 6, Level: "urgent"}}},
		PersonLinks:   map[int64][]string{2: {"one", "two", "three", "four"}},
	}
}

func intRef(n int) *int { return &n }

func TestBuildInventoryLine(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	result := BuildInventory(inventoryFixture(), InventoryView{Location: loc})
	if result.Sort != "volume" || result.MinMessages != 1 || result.Status != nil || result.Nature != nil {
		t.Fatalf("the defaults: %+v", result)
	}
	if result.Total != 1 || result.Shown != 1 || len(result.Lines) != 1 {
		t.Fatalf("one contact at the default floor: %+v", result)
	}
	line := result.Lines[0]
	if line.ID != 2 || line.Slug != "acc-2" || line.Name != "Alex Example" {
		t.Fatalf("the contact: %+v", line)
	}
	if line.Received != (InventoryReceived{Mail: 1, Chat1a1: 1, Total: 2}) || line.Sent != (InventorySent{Mail: 1, Chat1a1: 1, Total: 2}) {
		t.Fatalf("volumes both ways, the agent message aside: %+v %+v", line.Received, line.Sent)
	}
	if line.Volume != 4 || line.SentGroups != 0 {
		t.Fatalf("volume: %+v", line)
	}
	if line.First == nil || *line.First != "2026-10-01T11:00+02:00" || line.Last == nil || *line.Last != "2026-10-04T11:00+02:00" {
		t.Fatalf("the span in local time: %v %v", line.First, line.Last)
	}
	if !reflect.DeepEqual(line.Channels, map[string]int{FamilyMail: 1, FamilyChat1a1: 1, FamilyGroup: 0}) {
		t.Fatalf("channels: %v", line.Channels)
	}
	if !reflect.DeepEqual(line.ChannelTitles, []string{"Chat Eleven", "Mail Ten"}) {
		t.Fatalf("titles, sorted: %v", line.ChannelTitles)
	}
	if !reflect.DeepEqual(line.Links, []string{"one", "two", "three"}) {
		t.Fatalf("three links at most: %v", line.Links)
	}
	if !line.Card || line.Trust == nil || *line.Trust != "haute" || len(line.Mandate) != 1 || len(line.FollowUp) != 1 {
		t.Fatalf("what is known: %+v", line)
	}
	if line.Style != "aucun" || line.OwnStyle || line.PresentedToOwner {
		t.Fatalf("no style, never presented: %+v", line)
	}
	if !reflect.DeepEqual(line.PresentationReasons, []string{"never presented"}) {
		t.Fatalf("reasons: %v", line.PresentationReasons)
	}
	if !reflect.DeepEqual(line.Statuses, []string{"jamais_presente", "style_non_valide"}) {
		t.Fatalf("statuses: %v", line.Statuses)
	}
	want := UnattachedInfo{Channels: 1, OwnerMessages: 1, Detail: []UnattachedDetail{
		{Channel: 12, Title: strRef("Chat Twelve"), OwnerMessages: 1, Reason: "aucun_auteur_autrui"}}}
	if !reflect.DeepEqual(result.Unattached, want) {
		t.Fatalf("unattached: %+v", result.Unattached)
	}
}

func TestBuildInventorySilentContact(t *testing.T) {
	result := BuildInventory(inventoryFixture(), InventoryView{MinMessages: intRef(0), Sort: "nom"})
	if result.Total != 2 || result.Lines[0].ID != 2 || result.Lines[1].ID != 3 {
		t.Fatalf("floor zero, by name: %+v", result.Lines)
	}
	silent := result.Lines[1]
	if silent.First != nil || silent.Last != nil || silent.Trust != nil || silent.Card {
		t.Fatalf("no exchange, no card: %+v", silent)
	}
	if silent.Mandate == nil || len(silent.Mandate) != 0 || silent.FollowUp == nil || len(silent.FollowUp) != 0 ||
		silent.Topics == nil || silent.Links == nil || silent.ChannelTitles == nil {
		t.Fatalf("empty lists, never nil: %+v", silent)
	}
	if !reflect.DeepEqual(silent.Statuses, InventoryStatusTags) {
		t.Fatalf("every status: %v", silent.Statuses)
	}
}

func TestBuildInventoryFilterLimitSummary(t *testing.T) {
	facts := inventoryFixture()
	summary := BuildInventory(facts, InventoryView{MinMessages: intRef(0), SummaryOnly: true})
	if summary.Summary == nil || summary.Summary.Contacts != 2 || summary.Summary.NoMandate != 1 ||
		summary.Total != 2 || summary.Shown != 0 || len(summary.Lines) != 0 || summary.Lines == nil {
		t.Fatalf("summary counts without listing: %+v", summary)
	}
	if summary.Unattached.Channels != 1 {
		t.Fatalf("the summary keeps the unattached block: %+v", summary.Unattached)
	}
	filtered := BuildInventory(facts, InventoryView{MinMessages: intRef(0), Status: "sans_mandat", Nature: "humain"})
	if filtered.Total != 1 || filtered.Lines[0].ID != 3 {
		t.Fatalf("status filter: %+v", filtered.Lines)
	}
	if filtered.Status == nil || *filtered.Status != "sans_mandat" || filtered.Nature == nil || *filtered.Nature != "humain" {
		t.Fatalf("the asked status and nature echo: %+v", filtered)
	}
	cut := BuildInventory(facts, InventoryView{MinMessages: intRef(0), Limit: intRef(1)})
	if cut.Total != 2 || cut.Shown != 1 || cut.Lines[0].ID != 2 {
		t.Fatalf("limit cuts the listing, not the total: %+v", cut)
	}
	all := BuildInventory(facts, InventoryView{MinMessages: intRef(0), Limit: intRef(0)})
	if all.Shown != 2 {
		t.Fatalf("limit 0 lists all: %+v", all)
	}
}

func TestInventoryCardAndPresentation(t *testing.T) {
	facts := inventoryFixture()
	facts.HasFacts = map[int64]bool{}
	facts.Trust = map[int64]string{2: "a_qualifier"}
	facts.Presentations = map[int64][]string{2: {"rule"}}
	line := BuildInventory(facts, InventoryView{}).Lines[0]
	if line.Card || line.Trust == nil || *line.Trust != "a_qualifier" {
		t.Fatalf("a trust to qualify is no card: %+v", line)
	}
	if !line.PresentedToOwner || !reflect.DeepEqual(line.PresentationReasons, []string{"rule"}) {
		t.Fatalf("presented: %+v", line)
	}
	if !reflect.DeepEqual(line.Statuses, []string{"sans_fiche", "style_non_valide", "a_qualifier"}) {
		t.Fatalf("statuses: %v", line.Statuses)
	}
}

func TestInventoryTopics(t *testing.T) {
	entry := NewInventoryEntry()
	entry.TopicCounts = map[int64]int{1: 3, 2: 1, 9: 5}
	entry.CaseCounts = map[int64]int{1: 2}
	labels := map[int64]string{1: "budget", 2: "hiring"}
	cases := map[int64]string{1: "audit"}
	got := inventoryTopics(entry, labels, cases, []string{"budget", "zeta", "alpha", "omega"}, []string{"audit", "beta"})
	want := []string{"budget", "case: audit", "hiring", "alpha", "case: beta", "omega"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("most counted first, then by label, unknown ids skipped, six at most: %v", got)
	}
}

func TestInventoryPreviewsCut(t *testing.T) {
	long := strings.Repeat("x", 80)
	got := inventoryPreviews([]string{long}, 3)
	if len(got) != 1 || got[0] != PreviewText(long, inventoryPreviewWidth) || got[0] == long {
		t.Fatalf("a long label is cut: %q", got)
	}
	if got := inventoryPreviews(nil, 3); got == nil || len(got) != 0 {
		t.Fatalf("never nil: %v", got)
	}
}

func TestInventoryStyleValidation(t *testing.T) {
	informative := []string{"tu", "", "", ""}
	cases := []struct {
		name     string
		rows     []InventoryStyleRow
		types    []string
		want     string
		wantOwn  bool
		groupIDs map[int64]bool
	}{
		{name: "none", want: "aucun"},
		{name: "global validated", rows: []InventoryStyleRow{{Status: "valide", Enumerations: informative}}, want: "valide"},
		{name: "own validated", rows: []InventoryStyleRow{{Status: "valide", PersonID: 2, HasPerson: true, Enumerations: informative}},
			want: "valide", wantOwn: true},
		{name: "own but empty", rows: []InventoryStyleRow{{Status: "valide", PersonID: 2, HasPerson: true}}, want: "valide"},
		{name: "group validated", rows: []InventoryStyleRow{{Status: "valide", GroupID: 7, HasGroup: true, Texts: []string{"Hi"}}},
			groupIDs: map[int64]bool{7: true}, want: "valide", wantOwn: true},
		{name: "another group", rows: []InventoryStyleRow{{Status: "valide", GroupID: 8, HasGroup: true}},
			groupIDs: map[int64]bool{7: true}, want: "aucun"},
		{name: "another person", rows: []InventoryStyleRow{{Status: "valide", PersonID: 3, HasPerson: true}}, want: "aucun"},
		{name: "proposed", rows: []InventoryStyleRow{{Status: "propose", PersonID: 2, HasPerson: true}}, want: "non_validee"},
		{name: "refused", rows: []InventoryStyleRow{{Status: "refuse"}}, want: "aucun"},
		{name: "channel target", rows: []InventoryStyleRow{{Status: "valide", ChannelID: 4, HasChannel: true}}, want: "aucun"},
		{name: "topic target", rows: []InventoryStyleRow{{Status: "valide", TopicID: 4, HasTopic: true}}, want: "aucun"},
		{name: "channel type seen", rows: []InventoryStyleRow{{Status: "valide", ChannelType: ChannelTypeMail, HasChannelType: true}},
			types: []string{ChannelTypeMail}, want: "valide"},
		{name: "channel type unseen", rows: []InventoryStyleRow{{Status: "valide", ChannelType: ChannelTypeMail, HasChannelType: true}},
			types: []string{ChannelTypeChat1a1}, want: "aucun"},
	}
	for _, tc := range cases {
		got, own := inventoryStyleValidation(tc.rows, 2, tc.groupIDs, tc.types)
		if got != tc.want || own != tc.wantOwn {
			t.Errorf("%s: got %q own=%v, want %q own=%v", tc.name, got, own, tc.want, tc.wantOwn)
		}
	}
}

func TestInventoryStyleOnLine(t *testing.T) {
	facts := inventoryFixture()
	facts.Styles = []InventoryStyleRow{{Status: "valide", Enumerations: []string{"tu"}}}
	line := BuildInventory(facts, InventoryView{}).Lines[0]
	if line.Style != "valide" || line.OwnStyle {
		t.Fatalf("a default validated style: %+v", line)
	}
	// validated by default only: the status still says not validated
	if !reflect.DeepEqual(line.Statuses, []string{"jamais_presente", "style_non_valide"}) {
		t.Fatalf("statuses: %v", line.Statuses)
	}
	facts.Styles = []InventoryStyleRow{{Status: "valide", PersonID: 2, HasPerson: true, Examples: `["Hello"]`}}
	line = BuildInventory(facts, InventoryView{}).Lines[0]
	if line.Style != "valide" || !line.OwnStyle || !reflect.DeepEqual(line.Statuses, []string{"jamais_presente"}) {
		t.Fatalf("an own validated style: %+v", line)
	}
}

func TestInventoryStyleRowInformative(t *testing.T) {
	cases := []struct {
		row  InventoryStyleRow
		want bool
	}{
		{InventoryStyleRow{}, false},
		{InventoryStyleRow{Enumerations: []string{"inconnu", "", "inconnu", ""}}, false},
		{InventoryStyleRow{Enumerations: []string{"inconnu", "soutenu"}}, true},
		{InventoryStyleRow{Texts: []string{"  ", ""}}, false},
		{InventoryStyleRow{Texts: []string{"", "Regards"}}, true},
		{InventoryStyleRow{Examples: "[]"}, false},
		{InventoryStyleRow{Examples: "  "}, false},
		{InventoryStyleRow{Examples: `["Hi"]`}, true},
	}
	for i, tc := range cases {
		if got := tc.row.Informative(); got != tc.want {
			t.Errorf("case %d: got %v, want %v", i, got, tc.want)
		}
	}
}

func TestNormalizePresentationReasons(t *testing.T) {
	got := NormalizePresentationReasons(map[int64][]string{
		2: {"rule", "owner's approval (relation)", "rule", "owner's approval (relation)"},
		3: {"validated style"},
	})
	want := map[int64][]string{2: {"owner's approval (relation)", "rule"}, 3: {"validated style"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deduplicated and sorted: %v", got)
	}
}

func TestCountFreeMembers(t *testing.T) {
	members := []UnattachedMember{
		{ChannelID: 11, Mail: "Owner@Example.com"},
		{ChannelID: 11, Mail: "other@example.com"},
		{ChannelID: 12, Mail: ""},
		{ChannelID: 12, Mail: "third@example.com"},
	}
	got := CountFreeMembers(members, map[string]bool{"owner@example.com": true})
	if !reflect.DeepEqual(got, map[int64]int{11: 1, 12: 2}) {
		t.Fatalf("the owner's address aside, case ignored: %v", got)
	}
}
