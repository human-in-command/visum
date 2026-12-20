// What the tests of a pass share: a pass on the mailbox in memory, and what it must leave.

package m365

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func mailNumbers(from, to int) []testMail {
	mails := []testMail{}
	for n := from; n < to; n++ {
		mails = append(mails, mailNumber(n))
	}
	return mails
}

// collect runs one pass with pages of two mails, and gives the numbers of the mails it found.
func (b *mailbox) collect(t *testing.T, cursors core.ConnectorCursors) (core.Collection, []int) {
	t.Helper()
	read, err := b.open(t).Collect(context.Background(), core.CollectRequest{Cursors: cursors, MailLimit: 2,
		Scope: core.CollectWithoutTeams, Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range contracttest.NormalizationProblems(read) {
		t.Error(problem)
	}
	numbers := []int{}
	for _, message := range read.Messages {
		n, err := strconv.Atoi(strings.TrimPrefix(message.Ref, "m"))
		if err != nil {
			t.Fatal(err)
		}
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	return read, numbers
}

// cursorsOf are cursors as Python stores them.
func cursorsOf(t *testing.T, stored string) core.ConnectorCursors {
	t.Helper()
	var cursors core.ConnectorCursors
	if err := json.Unmarshal([]byte(stored), &cursors); err != nil {
		t.Fatal(err)
	}
	return cursors
}

func expectNumbers(t *testing.T, got []int, want ...int) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got the mails %v, want %v", got, want)
	}
}

func expectResume(t *testing.T, read core.Collection, covered, before string) {
	t.Helper()
	if got, _ := cursor[mailResume](read.Cursors, cursorResume); got != (mailResume{Covered: covered, Before: before}) {
		t.Errorf("the reading stands at %+v, want %q and %q", got, covered, before)
	}
}

func expectWarnings(t *testing.T, read core.Collection, count int) {
	t.Helper()
	if len(read.Warnings) != count {
		t.Errorf("%d warnings, want %d: %q", len(read.Warnings), count, read.Warnings)
	}
}
