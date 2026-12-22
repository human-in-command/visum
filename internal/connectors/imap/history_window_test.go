package imap

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// renderArgs joins the words of IMAP arguments as the command line reads them: a raw word as it is, a string
// argument (such as a folder name) by its value.
func renderArgs(args []imapArg) string {
	words := make([]string, 0, len(args))
	for _, arg := range args {
		if arg.isRaw {
			words = append(words, arg.raw)
		} else {
			words = append(words, arg.value)
		}
	}
	return strings.Join(words, " ")
}

func mustUTC(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return at.UTC()
}

func TestWindowSearchCrossesMidnightInUTC(t *testing.T) {
	// 23:30 on the 1st at +01:00 is 22:30 UTC on the 1st: the day is taken in UTC, then widened by one day each side
	from := mustUTC(t, "2026-03-01T23:30:00+01:00")
	to := mustUTC(t, "2026-03-02T00:30:00Z")
	got := renderArgs(windowSearchArgs(from, to))
	want := "SINCE 28-Feb-2026 BEFORE 4-Mar-2026"
	if got != want {
		t.Fatalf("search = %q, want %q", got, want)
	}
}

func TestWindowSearchOfOneDayKeepsItsDays(t *testing.T) {
	from := mustUTC(t, "2026-01-09T00:00:00Z")
	to := mustUTC(t, "2026-01-09T23:59:59Z")
	got := renderArgs(windowSearchArgs(from, to))
	// IMAP dates are not zero-padded: "8-Jan-2026", never "08-Jan-2026"
	if want := "SINCE 8-Jan-2026 BEFORE 11-Jan-2026"; got != want {
		t.Fatalf("search = %q, want %q", got, want)
	}
}

func TestWindowBoundsReadUTCAndRefuseAnEmptyOrder(t *testing.T) {
	from, to, err := windowBounds("2026-01-01T02:00:00+02:00", "2026-01-02T00:00:00Z")
	if err != nil {
		t.Fatalf("windowBounds: %v", err)
	}
	if !from.Equal(mustUTC(t, "2026-01-01T00:00:00Z")) || !to.Equal(mustUTC(t, "2026-01-02T00:00:00Z")) {
		t.Fatalf("bounds = %s .. %s, want UTC midnight to midnight", from, to)
	}
	if _, _, err := windowBounds("2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z"); err == nil {
		t.Fatal("a window ending before it starts must be refused")
	}
	if _, _, err := windowBounds("not a date", "2026-01-01T00:00:00Z"); err == nil {
		t.Fatal("an unreadable instant must be refused")
	}
}

func TestMessageInWindowIsExactAndInclusive(t *testing.T) {
	from := mustUTC(t, "2026-01-02T00:00:00Z")
	to := mustUTC(t, "2026-01-03T12:00:00Z")
	cases := map[string]bool{
		"01-Jan-2026 23:59:59 +0000": false, // the day-granular search returns it, the instant is before the window
		"02-Jan-2026 00:00:00 +0000": true,  // the start is inside
		"03-Jan-2026 12:00:00 +0000": true,  // the end is inside
		"03-Jan-2026 12:00:01 +0000": false, // one second after the end
		"03-Jan-2026 13:00:00 +0100": true,  // 12:00 UTC, the offset is honored
		" 2-Jan-2026 01:00:00 +0000": true,  // a space-padded day is read
	}
	for internal, want := range cases {
		if got := messageInWindow(internal, "", from, to); got != want {
			t.Errorf("messageInWindow(%q) = %v, want %v", internal, got, want)
		}
	}
}

func TestMessageInWindowFallsBackOnTheReceivedDate(t *testing.T) {
	from := mustUTC(t, "2026-01-02T00:00:00Z")
	to := mustUTC(t, "2026-01-03T12:00:00Z")
	// no readable INTERNALDATE: the received date decides
	if !messageInWindow("", "2026-01-02T10:00:00Z", from, to) {
		t.Error("a mail received inside the window must be kept when its INTERNALDATE is unreadable")
	}
	if messageInWindow("not an internal date", "2025-12-31T10:00:00Z", from, to) {
		t.Error("a mail received before the window must be dropped")
	}
	// neither date reads: the mail is kept, never dropped in silence
	if !messageInWindow("", "", from, to) {
		t.Error("a mail that neither date reads must be kept")
	}
}

func TestPeekResponseRefusedFetchIsAnErrorAndOnlyAnExpungedMailIsSkipped(t *testing.T) {
	fetched := []imapLine{{
		text:     `* 7 FETCH (UID 42 INTERNALDATE "02-Jan-2026 10:00:00 +0000" BODY[] {5}`,
		literals: [][]byte{[]byte("hello")},
	}}
	raw, internal, _, err := peekResponse("OK", fetched)
	if err != nil || string(raw) != "hello" || internal != "02-Jan-2026 10:00:00 +0000" {
		t.Fatalf("peekResponse(OK) = %q, %q, %v", raw, internal, err)
	}
	// a refused fetch is retried by the caller: an error, never the skip of an expunged mail
	_, _, _, err = peekResponse("NO", fetched)
	if err == nil || errors.Is(err, errUIDStale) {
		t.Fatalf("a refused FETCH must be an error to retry, got %v", err)
	}
	// OK with no FETCH response: the mail is gone, it is the one case skipped
	if _, _, _, err := peekResponse("OK", nil); !errors.Is(err, errUIDStale) {
		t.Fatalf("OK without a FETCH response = %v, want the expunged-mail skip", err)
	}
	if _, _, _, err := peekResponse("OK", []imapLine{{text: "* 3 EXISTS"}}); !errors.Is(err, errUIDStale) {
		t.Fatalf("OK without any FETCH line = %v, want the expunged-mail skip", err)
	}
}

func TestInternalDateOfReadsTheFetchResponse(t *testing.T) {
	line := `* 7 FETCH (UID 42 INTERNALDATE "02-Jan-2026 10:00:00 +0000" BODY[] {12}`
	if got := internalDateOf(line); got != "02-Jan-2026 10:00:00 +0000" {
		t.Fatalf("internalDateOf = %q", got)
	}
	if got := internalDateOf(`* 7 FETCH (UID 42 BODY[] {12}`); got != "" {
		t.Fatalf("a response without INTERNALDATE gave %q", got)
	}
}

func TestWindowPagesResumeFromTheCursorAndEndWithDone(t *testing.T) {
	uids := []int{5, 9, 3, 12, 7, 1, 20}
	const size = 3

	page, next, done := windowPage(uids, 0, size)
	if !slices.Equal(page, []int{20, 12, 9}) || next != "9" || done {
		t.Fatalf("first page = %v next=%q done=%v", page, next, done)
	}
	cursor, err := parseWindowCursor(next)
	if err != nil {
		t.Fatalf("cursor %q: %v", next, err)
	}
	page, next, done = windowPage(uids, cursor, size)
	if !slices.Equal(page, []int{7, 5, 3}) || next != "3" || done {
		t.Fatalf("second page = %v next=%q done=%v", page, next, done)
	}
	cursor, _ = parseWindowCursor(next)
	page, next, done = windowPage(uids, cursor, size)
	if !slices.Equal(page, []int{1}) || next != "" || !done {
		t.Fatalf("last page = %v next=%q done=%v", page, next, done)
	}
	cursor, _ = parseWindowCursor("1")
	page, next, done = windowPage(uids, cursor, size)
	if len(page) != 0 || next != "" || !done {
		t.Fatalf("a window already exhausted = %v next=%q done=%v", page, next, done)
	}
}

func TestWindowCursorRefusesWhatIsNotAUID(t *testing.T) {
	if cursor, err := parseWindowCursor(""); err != nil || cursor != 0 {
		t.Fatalf("first page cursor = %d, %v", cursor, err)
	}
	for _, bad := range []string{"0", "-4", "abc", "12x", "99999999999999999999999"} {
		if _, err := parseWindowCursor(bad); err == nil {
			t.Errorf("cursor %q must be refused", bad)
		}
	}
}

func TestWindowFolderIsExaminedReadOnly(t *testing.T) {
	args := examineArgs("INBOX")
	if got := renderArgs(args); got != "EXAMINE INBOX" {
		t.Fatalf("examine = %q, want a read-only EXAMINE", got)
	}
	if args[1].value != "INBOX" || args[1].isRaw {
		t.Fatalf("the folder must travel as a quoted string, got %+v", args[1])
	}
}

func TestWindowFetchPeeksAndNeverSetsSeen(t *testing.T) {
	got := renderArgs(windowFetchArgs(42))
	if want := "UID FETCH 42 (FLAGS INTERNALDATE BODY.PEEK[])"; got != want {
		t.Fatalf("fetch = %q, want %q", got, want)
	}
	if strings.Contains(got, "RFC822") || strings.Contains(got, "BODY[]") {
		t.Fatalf("a fetch without PEEK may set \\Seen: %q", got)
	}
}

func TestWindowAnswersTheHistoryWindowAbility(t *testing.T) {
	// the same runtime type assertion the history abilities use (collection_history.go)
	var conn any = (*Adapter)(nil)
	if _, ok := conn.(core.ConnectorHistoryWindow); !ok {
		t.Fatal("the adapter must answer the ConnectorHistoryWindow ability")
	}
}
