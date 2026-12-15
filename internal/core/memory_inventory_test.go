// Pure unit tests of the contact inventory (ported from the `inventaire` cases of the Python
// suite): sender kinds, aggregation in both directions, the one-to-one fallback, volumes,
// status tags, filtering, sorting and the summary counts.
package core

import "testing"

func invMsg(id, channelID int64, channelType string, author int64, sender string, known, fromOwner bool, received string) InventoryMessage {
	return InventoryMessage{ID: id, ChannelID: channelID, ChannelType: channelType, AuthorPersonID: author,
		Sender: sender, SenderKnown: known, FromOwner: fromOwner, ReceivedAt: received}
}

func TestSenderKinds(t *testing.T) {
	if got := SenderKindOf(SenderAgent, true, true); got != SenderKindAgent {
		t.Fatalf("an agent message is never the owner: %q", got)
	}
	if got := SenderKindOf(SenderPresumedAgent, true, true); got != SenderKindAgent {
		t.Fatalf("a presumed agent message either: %q", got)
	}
	if got := SenderKindOf(SenderOwner, true, false); got != SenderKindOwner {
		t.Fatalf("the stored owner sender: %q", got)
	}
	if got := SenderKindOf("", false, true); got != SenderKindOwner {
		t.Fatalf("the NULL sender falls back to de_titulaire: %q", got)
	}
	if got := SenderKindOf(SenderOther, true, false); got != SenderKindOther {
		t.Fatalf("someone else: %q", got)
	}
	if fam, ok := ChannelFamily(ChannelTypeTeam); !ok || fam != FamilyGroup {
		t.Fatalf("a team channel is a group: %q %v", fam, ok)
	}
	if _, ok := ChannelFamily("notes"); ok {
		t.Fatal("notes are outside the inventory")
	}
}

func TestDecideOneToOneFallback(t *testing.T) {
	if pid, reason := DecideOneToOneFallback([]int64{0, 7, 7}, 1, nil, 1); pid != 7 || reason != "" {
		t.Fatalf("one other author: %d %q", pid, reason)
	}
	if _, reason := DecideOneToOneFallback([]int64{1}, 1, nil, 1); reason != "aucun_auteur_autrui" {
		t.Fatalf("only the owner wrote: %q", reason)
	}
	if _, reason := DecideOneToOneFallback([]int64{7, 8}, 1, nil, 1); reason != "plusieurs_auteurs" {
		t.Fatalf("two authors: %q", reason)
	}
	if _, reason := DecideOneToOneFallback([]int64{7}, 1, nil, 2); reason != "plusieurs_membres_libres" {
		t.Fatalf("two free members: %q", reason)
	}
	if _, reason := DecideOneToOneFallback([]int64{7}, 1, []int64{7}, 1); reason != "auteur_deja_membre" {
		t.Fatalf("already attached: %q", reason)
	}
}

func TestAggregateInventoryBothDirections(t *testing.T) {
	const owner = int64(1)
	messages := []InventoryMessage{
		// contact 7 writes a mail to the owner
		invMsg(10, 100, ChannelTypeMail, 7, SenderOther, true, false, "2026-10-01T09:00:00Z"),
		// the owner mails 7 and 8 (8 twice in the list: deduped)
		invMsg(11, 101, ChannelTypeMail, 1, SenderOwner, true, true, "2026-10-02T09:00:00Z"),
		// contact 7 in a group chat writes, and the owner answers the group (7 and 8 and the owner)
		invMsg(12, 102, ChannelTypeGroupChat, 7, SenderOther, true, false, "2026-10-03T09:00:00Z"),
		invMsg(13, 102, ChannelTypeGroupChat, 1, SenderOwner, true, true, "2026-10-04T09:00:00Z"),
		// an agent message never counts
		invMsg(14, 102, ChannelTypeGroupChat, 7, SenderAgent, true, true, "2026-10-05T09:00:00Z"),
		// the owner's own mail with no known recipient attributes to nobody
		invMsg(15, 103, ChannelTypeMail, 1, SenderOwner, true, true, "2026-10-06T09:00:00Z"),
		// notes are outside the inventory
		invMsg(16, 104, "notes", 7, SenderOther, true, false, "2026-10-07T09:00:00Z"),
	}
	messages[0].TopicID, messages[0].TopicKnown = 5, true
	messages[1].CaseID, messages[1].CaseKnown = 9, true
	recipients := map[int64][]int64{11: {7, 8, 7}}
	members := map[int64][]int64{102: {1, 7, 8}}
	agg := AggregateInventory(messages, recipients, members, owner, nil, nil)

	e7 := agg[7]
	if e7 == nil {
		t.Fatal("contact 7 is aggregated")
	}
	if e7.ReceivedMail != 1 || e7.ReceivedGroup != 1 || e7.SentMail != 1 || e7.SentGroups != 1 {
		t.Fatalf("counts: %+v", e7)
	}
	if e7.Volume() != 4 {
		t.Fatalf("volume: %d", e7.Volume())
	}
	if !e7.HasFirst || e7.First != "2026-10-01T09:00:00Z" || e7.Last != "2026-10-04T09:00:00Z" {
		t.Fatalf("span: %q .. %q", e7.First, e7.Last)
	}
	if e7.TopicCounts[5] != 1 || e7.CaseCounts[9] != 1 {
		t.Fatalf("topic and case counts: %v %v", e7.TopicCounts, e7.CaseCounts)
	}
	e8 := agg[8]
	if e8 == nil || e8.SentMail != 1 || e8.SentGroups != 1 {
		t.Fatalf("contact 8 only receives: %+v", e8)
	}
	if _, present := agg[owner]; present {
		t.Fatal("the owner is never a contact")
	}
}

func TestAggregateInventoryOneToOneFallbackAndUnattached(t *testing.T) {
	const owner = int64(1)
	messages := []InventoryMessage{
		// 7 writes in a one-to-one chat with no attached member: the fallback finds 7
		invMsg(20, 200, ChannelTypeChat1a1, 7, SenderOther, true, false, "2026-10-01T09:00:00Z"),
		invMsg(21, 200, ChannelTypeChat1a1, 1, SenderOwner, true, true, "2026-10-02T09:00:00Z"),
		// a one-to-one chat where only the owner wrote: unattached, reason recorded
		invMsg(22, 201, ChannelTypeChat1a1, 1, SenderOwner, true, true, "2026-10-03T09:00:00Z"),
		invMsg(23, 201, ChannelTypeChat1a1, 1, SenderOwner, true, true, "2026-10-04T09:00:00Z"),
	}
	unattached := map[int64]*UnattachedChannel{}
	agg := AggregateInventory(messages, nil, map[int64][]int64{}, owner, nil, unattached)
	if agg[7] == nil || agg[7].ReceivedChat != 1 || agg[7].SentChat != 1 {
		t.Fatalf("the fallback attributes both ways: %+v", agg[7])
	}
	line := unattached[201]
	if line == nil || line.Messages != 2 || line.Reason != "aucun_auteur_autrui" {
		t.Fatalf("unattached channel: %+v", line)
	}
	// an attached member wins over the fallback
	members := map[int64][]int64{200: {1, 8}}
	agg = AggregateInventory(messages, nil, members, owner, nil, nil)
	if agg[8] == nil || agg[8].SentChat != 1 {
		t.Fatalf("the attached member is the interlocutor: %+v", agg[8])
	}
}

func TestInventoryStatusesFilterSortSummary(t *testing.T) {
	tags := InventoryStatuses(false, "a_qualifier", true, "aucun", false, false)
	wantTags := []string{"jamais_presente", "sans_fiche", "style_non_valide", "sans_mandat", "a_qualifier"}
	if len(tags) != len(wantTags) {
		t.Fatalf("got %v", tags)
	}
	for i := range wantTags {
		if tags[i] != wantTags[i] {
			t.Fatalf("got %v want %v", tags, wantTags)
		}
	}
	if got := InventoryStatuses(true, "", false, "valide", true, true); len(got) != 1 || got[0] != "a_qualifier" {
		t.Fatalf("no trust level at all still qualifies: %v", got)
	}
	if got := InventoryStatuses(true, "haute", true, "valide", true, true); len(got) != 0 {
		t.Fatalf("a full card carries no tag: %v", got)
	}

	rows := []InventoryRow{
		{PersonID: 1, Name: "Zoe Example", Volume: 2, LastISO: "2026-10-02T00:00:00Z", ReceivedTotal: 2, Statuses: []string{"sans_mandat"}},
		{PersonID: 2, Name: "amy Example", Volume: 9, LastISO: "2026-10-01T00:00:00Z", SentTotal: 9, Statuses: []string{"sans_fiche"}},
		{PersonID: 3, Name: "Bob Example", Volume: 9, LastISO: "2026-10-05T00:00:00Z", ReceivedTotal: 1, SentTotal: 1, Statuses: []string{"sans_mandat", "a_qualifier"}},
	}
	filtered := FilterInventoryRows(rows, "sans_mandat", 0)
	if len(filtered) != 2 {
		t.Fatalf("filter by status: %v", filtered)
	}
	if got := FilterInventoryRows(rows, "", 3); len(got) != 2 {
		t.Fatalf("filter by volume: %v", got)
	}
	byVolume := SortInventoryRows(rows, "volume")
	if byVolume[0].PersonID != 3 || byVolume[1].PersonID != 2 || byVolume[2].PersonID != 1 {
		t.Fatalf("volume then recency: %v", byVolume)
	}
	byRecent := SortInventoryRows(rows, "recent")
	if byRecent[0].PersonID != 3 || byRecent[2].PersonID != 2 {
		t.Fatalf("most recent first: %v", byRecent)
	}
	byName := SortInventoryRows(rows, "nom")
	if byName[0].PersonID != 2 || byName[2].PersonID != 1 {
		t.Fatalf("by name, case aside: %v", byName)
	}
	summary := SummarizeInventory(rows)
	if summary.Contacts != 3 || summary.NoMandate != 2 || summary.NoCard != 1 || summary.WroteToOwner != 2 || summary.OwnerWrote != 2 {
		t.Fatalf("summary: %+v", summary)
	}
}
