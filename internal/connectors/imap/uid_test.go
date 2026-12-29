package imap

import (
	"slices"
	"testing"
)

func TestSplitRef(t *testing.T) {
	cases := []struct {
		ref           string
		defaultFolder string
		wantFolder    string
		wantUID       string
	}{
		{"INBOX:42", "Fallback", "INBOX", "42"},
		{"  Archive:101  ", "Fallback", "Archive", "101"},
		{":7", "INBOX", "INBOX", "7"},
		{"Team:Projects:99", "INBOX", "Team:Projects", "99"},
		{"123", "Sent", "Sent", "123"},
		{"  123  ", "Sent", "Sent", "123"},
	}
	for _, tc := range cases {
		folder, uid := SplitRef(tc.ref, tc.defaultFolder)
		if folder != tc.wantFolder || uid != tc.wantUID {
			t.Fatalf("SplitRef(%q, %q) = (%q, %q), want (%q, %q)", tc.ref, tc.defaultFolder, folder, uid, tc.wantFolder, tc.wantUID)
		}
	}
}

func TestVersionedFolderAndSplitFolderVersion(t *testing.T) {
	if got := VersionedFolder("INBOX", ""); got != "INBOX" {
		t.Fatalf("empty version: got %q", got)
	}
	versioned := VersionedFolder("INBOX", "42")
	if versioned != "INBOX;UIDVALIDITY=42" {
		t.Fatalf("versioned folder: got %q", versioned)
	}
	folder, version := SplitFolderVersion(versioned)
	if folder != "INBOX" || version != "42" {
		t.Fatalf("SplitFolderVersion(%q) = (%q, %q)", versioned, folder, version)
	}
	plainFolder, plainVersion := SplitFolderVersion("Archive")
	if plainFolder != "Archive" || plainVersion != "" {
		t.Fatalf("plain folder split: (%q, %q)", plainFolder, plainVersion)
	}
}

func TestIsDigitsAndIsSafeFolder(t *testing.T) {
	if !isDigits("0") || !isDigits("123456") {
		t.Fatal("expected valid digit strings")
	}
	if isDigits("") || isDigits("12a3") || isDigits("-1") || isDigits(" 1") {
		t.Fatal("expected invalid digit strings to return false")
	}
	if !isSafeFolder("INBOX") || !isSafeFolder("Bo\u00eete/Projets") {
		t.Fatal("expected valid folder names to be safe")
	}
	if isSafeFolder("") || isSafeFolder("INBOX\n") || isSafeFolder("INBOX\x00") || isSafeFolder("INBOX\x7f") {
		t.Fatal("expected empty or control-character folder names to be unsafe")
	}
}

func TestKnownUIDs(t *testing.T) {
	seen := []string{
		"123",
		"INBOX;UIDVALIDITY=7:10",
		"INBOX:11",
		"Archive;UIDVALIDITY=7:99",
		"INBOX;UIDVALIDITY=7:abc",
	}
	known, renumbered := KnownUIDs(seen, "INBOX", "7")
	if renumbered {
		t.Fatal("expected no renumbering for matching version")
	}
	if len(known) != 2 || !known[10] || !known[11] {
		t.Fatalf("unexpected known UIDs: %v", known)
	}
	known, renumbered = KnownUIDs([]string{"INBOX;UIDVALIDITY=6:10"}, "INBOX", "7")
	if !renumbered || len(known) != 0 {
		t.Fatalf("expected renumbered=true and empty map, got (%v, %v)", known, renumbered)
	}
	known, renumbered = KnownUIDs([]string{"INBOX;UIDVALIDITY=6:10"}, "INBOX", "")
	if renumbered || !known[10] {
		t.Fatalf("expected legacy match when currentVersion is empty, got (%v, %v)", known, renumbered)
	}
}

func TestUIDsToReadAndNextSeenUIDs(t *testing.T) {
	toRead, floor := UIDsToRead([]int{5, 1, 3, 2, 4}, nil, true, 2)
	if !slices.Equal(toRead, []int{4, 5}) || floor != 3 {
		t.Fatalf("initial capped: got (%v, %d), want ([4 5], 3)", toRead, floor)
	}
	toRead, floor = UIDsToRead([]int{3, 1, 2}, nil, true, 5)
	if !slices.Equal(toRead, []int{1, 2, 3}) || floor != 0 {
		t.Fatalf("initial uncapped: got (%v, %d), want ([1 2 3], 0)", toRead, floor)
	}
	toRead, floor = UIDsToRead([]int{9, 2, 7}, nil, false, 5)
	if toRead != nil || floor != 9 {
		t.Fatalf("non-initial empty known: got (%v, %d), want (nil, 9)", toRead, floor)
	}
	toRead, floor = UIDsToRead(nil, nil, false, 5)
	if toRead != nil || floor != 0 {
		t.Fatalf("empty input: got (%v, %d), want (nil, 0)", toRead, floor)
	}
	toRead, floor = UIDsToRead([]int{1, 2, 3, 4, 5, 6, 7}, map[int]bool{3: true, 5: true}, false, 2)
	if !slices.Equal(toRead, []int{4, 6}) || floor != 3 {
		t.Fatalf("incremental: got (%v, %d), want ([4 6], 3)", toRead, floor)
	}
	next := NextSeenUIDs(map[int]bool{10: true, 20: true}, []int{20, 30, 15}, 5, 3)
	if !slices.Equal(next, []int{30, 20, 15}) {
		t.Fatalf("NextSeenUIDs capped: got %v, want [30 20 15]", next)
	}
	nextAll := NextSeenUIDs(map[int]bool{10: true}, []int{20}, 5, 0)
	if !slices.Equal(nextAll, []int{20, 10, 5}) {
		t.Fatalf("NextSeenUIDs uncapped: got %v, want [20 10 5]", nextAll)
	}
}
