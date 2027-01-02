//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"reflect"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestRateLimitFastPathHelpers(t *testing.T) {
	if got := rateLimitSecondsKey("rapide"); got != "recul_rapide_s" {
		t.Fatalf("rateLimitSecondsKey: got %q, want recul_rapide_s", got)
	}
	if got := rateLimitUntilKey("rapide"); got != "recul_rapide_jusqua" {
		t.Fatalf("rateLimitUntilKey: got %q, want recul_rapide_jusqua", got)
	}
	cases := []struct {
		http429 int
		current int
		want    bool
	}{
		{0, 0, true},
		{-1, 0, true},
		{0, -5, true},
		{0, 30, false},
		{1, 0, false},
		{2, 60, false},
	}
	for _, tc := range cases {
		if got := shouldSkipRateLimitTx(tc.http429, tc.current); got != tc.want {
			t.Errorf("shouldSkipRateLimitTx(%d, %d) = %v, want %v", tc.http429, tc.current, got, tc.want)
		}
	}
	for raw, want := range map[string]int{"": 0, "0": 0, " 45 ": 45, "-10": 0, "abc": 0} {
		if got := parseNonNegativeInt(raw); got != want {
			t.Errorf("parseNonNegativeInt(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestIdentityCacheKeyMatchesSQLiteASCIILower(t *testing.T) {
	if got := asciiLower("already-lower@example.test"); got != "already-lower@example.test" {
		t.Fatalf("asciiLower lowercase: got %q", got)
	}
	if got := asciiLower("Alice.ÉLÈVE@Example.TEST"); got != "alice.ÉlÈve@example.test" {
		t.Fatalf("asciiLower unicode: got %q, want alice.ÉlÈve@example.test", got)
	}
	if got := asciiLower(" A@B.C "); got != " a@b.c " {
		t.Fatalf("asciiLower spaces must not trim: got %q", got)
	}
	if identityCacheKey("mail", "User@Example.TEST") != identityCacheKey("mail", "user@example.test") {
		t.Fatal("ASCII case variants must share cache key")
	}
	if identityCacheKey("mail", "a") == identityCacheKey("compte_id", "a") {
		t.Fatal("different kinds must not collide")
	}
	if identityCacheKey("mail", " a@b.test ") == identityCacheKey("mail", "a@b.test") {
		t.Fatal("spaces must not be stripped from identity key")
	}
	if identityCacheKey("mail", "É@b.test") == identityCacheKey("mail", "é@b.test") {
		t.Fatal("non-ASCII case must stay distinct like SQLite lower()")
	}
}

func TestCloneInt64PtrIsolatesValue(t *testing.T) {
	if got := cloneInt64Ptr(nil); got != nil {
		t.Fatalf("cloneInt64Ptr(nil) = %v, want nil", got)
	}
	orig := int64(42)
	cp := cloneInt64Ptr(&orig)
	if cp == nil || *cp != 42 || cp == &orig {
		t.Fatalf("cloneInt64Ptr did not return an independent copy")
	}
	*cp = 99
	if orig != 42 {
		t.Fatalf("mutating copy changed original to %d", orig)
	}
}

func TestKnownCacheHelpersAndSnapshotRestore(t *testing.T) {
	replyCases := []struct {
		fromOwner bool
		sender    string
		want      bool
	}{
		{true, core.SenderOwner, true},
		{false, core.SenderOwner, true},
		{true, core.SenderAgent, true},
		{false, core.SenderPresumedAgent, true},
		{true, "", true},
		{false, "", false},
		{true, core.SenderOther, false},
		{false, core.SenderOther, false},
	}
	for _, tc := range replyCases {
		if got := isTriageReply(tc.fromOwner, tc.sender); got != tc.want {
			t.Errorf("isTriageReply(%v, %q) = %v, want %v", tc.fromOwner, tc.sender, got, tc.want)
		}
	}

	knownFalse := knownMapFor(7, false)
	if knownFalse == nil || knownFalse[7] {
		t.Fatalf("knownMapFor(7, false) must be non-nil and false: %#v", knownFalse)
	}
	knownTrue := knownMapFor(7, true)
	if !knownTrue[7] {
		t.Fatalf("knownMapFor(7, true) must contain 7: %#v", knownTrue)
	}

	dropUnknownKnownEntries(nil)
	cache := map[int64]bool{1: true, 2: false, 3: true, 4: false}
	dropUnknownKnownEntries(cache)
	if !reflect.DeepEqual(cache, map[int64]bool{1: true, 3: true}) {
		t.Fatalf("dropUnknownKnownEntries: got %#v, want {1:true, 3:true}", cache)
	}

	id10 := int64(10)
	id20 := int64(20)
	b := &ingestBatch{
		knownCache: map[int64]bool{1: true, 2: false},
		identCache: map[string]*int64{identityCacheKey("mail", "a@example.test"): &id10},
	}
	snap := b.snapshot()
	b.knownCache[2] = true
	b.knownCache[3] = false
	b.identCache[identityCacheKey("mail", "b@example.test")] = &id20
	delete(b.identCache, identityCacheKey("mail", "a@example.test"))
	b.restore(snap)

	if !reflect.DeepEqual(b.knownCache, map[int64]bool{1: true, 2: false}) {
		t.Fatalf("knownCache after restore: got %#v", b.knownCache)
	}
	gotA, okA := b.identCache[identityCacheKey("mail", "a@example.test")]
	if !okA || gotA == nil || *gotA != 10 {
		t.Fatalf("identCache[a] after restore: got %v, %v", gotA, okA)
	}
	if _, okB := b.identCache[identityCacheKey("mail", "b@example.test")]; okB {
		t.Fatal("identCache[b] survived restore")
	}
}

func TestStoredParticipantsSQLAndClassification(t *testing.T) {
	query := storedParticipantsSQL()
	if strings.Contains(query, "owner_setting_addrs") || strings.Contains(query, ownerMessageMailsSQL) {
		t.Fatalf("storedParticipantsSQL must not inline ownerMailsSQL: %s", query)
	}
	if !strings.Contains(query, channelParticipantsSQL("?")) {
		t.Fatalf("storedParticipantsSQL must wrap channelParticipantsSQL(?): %s", query)
	}

	p1, p2, p3 := int64(1), int64(2), int64(3)
	allResolved := []storedParticipantRow{
		{personID: &p1, owner: true},
		{personID: &p2, owner: false},
		{personID: nil, unresolvedMail: ""},
	}
	if needed := unresolvedParticipantMails(allResolved); len(needed) != 0 {
		t.Fatalf("expected no unresolved mails, got %#v", needed)
	}

	mixed := []storedParticipantRow{
		{personID: &p1, owner: true},
		{personID: &p2},
		{personID: &p3},
		{personID: nil, unresolvedMail: "owner@example.test"},
		{personID: nil, unresolvedMail: "stranger@example.test"},
		{personID: nil, unresolvedMail: ""},
	}
	needed := unresolvedParticipantMails(mixed)
	wantNeeded := map[string]bool{"owner@example.test": true, "stranger@example.test": true}
	if !reflect.DeepEqual(needed, wantNeeded) {
		t.Fatalf("unresolvedParticipantMails: got %#v, want %#v", needed, wantNeeded)
	}

	got := buildStoredParticipants(mixed, map[int64]bool{3: true}, map[string]bool{"owner@example.test": true})
	want := []sealedParticipant{
		{Owner: true, Sealed: false},
		{Owner: false, Sealed: false},
		{Owner: false, Sealed: true},
		{Owner: true, Sealed: false},
		{Owner: false, Sealed: false},
		{Owner: false, Sealed: false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildStoredParticipants:\n got %#v\nwant %#v", got, want)
	}

	gotUnsealed := buildStoredParticipants(mixed, map[int64]bool{}, map[string]bool{"owner@example.test": true})
	if gotUnsealed[2].Sealed {
		t.Fatal("expected unsealed when sealed map is empty")
	}
}
