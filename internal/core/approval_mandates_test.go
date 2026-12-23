package core

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func usageReason(t *testing.T, err error) string {
	t.Helper()
	var app *AppError
	if !errors.As(err, &app) || ExitCode(app.Code) != 2 {
		t.Fatalf("expected a usage error, got %v", err)
	}
	return app.Reason
}

func TestCheckMandateOptionsRefusesAScopeWithoutSend(t *testing.T) {
	tr := approvalTestTranslator(t)
	draft := MandateLineDraft{Channel: strPtr(""), Mark: strPtr("ninja"), MarkedText: strPtr("x")}
	reason := usageReason(t, CheckMandateOptions(draft, tr))
	if !strings.HasPrefix(reason, "--channel, --mark, --marked-text:") {
		t.Fatalf("%q", reason)
	}
	draft.Send = strPtr("auto")
	if err := CheckMandateOptions(draft, tr); err != nil {
		t.Fatal(err)
	}
	if err := CheckMandateOptions(MandateLineDraft{}, tr); err != nil {
		t.Fatal(err)
	}
}

func TestParseMandateLineText(t *testing.T) {
	tr := approvalTestTranslator(t)
	draft, err := ParseMandateLineText(" canal = 3 ;; envoi=auto;marque=;canal=4", tr) //nolint:misspell // internal keys
	if err != nil {
		t.Fatal(err)
	}
	if *draft.Channel != "4" || *draft.Send != "auto" || *draft.Mark != "" || draft.Person != nil {
		t.Fatalf("%+v", draft)
	}
	reason := usageReason(t, func() error { _, err := ParseMandateLineText("canal", tr); return err }()) //nolint:misspell // internal key
	if reason != "--line: 'canal' (expected key=value;key=value)" {                                      //nolint:misspell // internal key
		t.Fatalf("%q", reason)
	}
	reason = usageReason(t, func() error { _, err := ParseMandateLineText("send=auto", tr); return err }())
	if !strings.Contains(reason, "unknown key 'send' (allowed: channel, channel-type, group, mark, marked-text, person, send, topic)") {
		t.Fatalf("%q", reason)
	}
}

func TestCheckMandateLine(t *testing.T) {
	tr := approvalTestTranslator(t)
	cases := []struct {
		draft MandateLineDraft
		want  string
	}{
		{MandateLineDraft{Person: strPtr(" "), Send: strPtr("auto")}, "person is given but empty"},
		{MandateLineDraft{ChannelType: strPtr("fax"), Send: strPtr("auto")}, "unknown channel type 'fax'"},
		{MandateLineDraft{Send: strPtr("auto")}, "automatic sending needs a scope"},
		{MandateLineDraft{}, "got None"},
		{MandateLineDraft{Send: strPtr("often")}, "got 'often'"},
		{MandateLineDraft{Send: strPtr("jamais"), Mark: strPtr("loud")}, "mark must be marquee|ninja"}, //nolint:misspell // stored values
	}
	for _, c := range cases {
		_, _, err := CheckMandateLine(c.draft, "marquee", tr)
		if reason := usageReason(t, err); !strings.Contains(reason, c.want) {
			t.Errorf("%+v: %q", c.draft, reason)
		}
	}
	send, mark, err := CheckMandateLine(MandateLineDraft{Send: strPtr("jamais"), Mark: strPtr("")}, "ninja", tr) //nolint:misspell // stored value
	if err != nil || send != "jamais" || mark != "ninja" {                                                       //nolint:misspell // stored value
		t.Fatalf("%q %q %v", send, mark, err)
	}
}

func TestMandateStateAndOriginChecks(t *testing.T) {
	tr := approvalTestTranslator(t)
	err := MandateStateError(4, MandateStateActive, []string{MandateStateProposed}, tr)
	var app *AppError
	if !errors.As(err, &app) || ExitCode(app.Code) != 6 || app.Reason != "mandate #4: state active (expected proposed)" {
		t.Fatalf("%v", err)
	}
	if !errors.As(MandateNotFoundError(9, tr), &app) || ExitCode(app.Code) != 5 {
		t.Fatalf("not found: %+v", app)
	}
	if !errors.As(MandateReviewStateError(9, MandateStateRevoked, tr), &app) || ExitCode(app.Code) != 6 {
		t.Fatalf("review: %+v", app)
	}
	if origin, err := MandateOrigin("", true, tr); err != nil || origin != MandateOriginOwner {
		t.Fatalf("%q %v", origin, err)
	}
	if origin, err := MandateOrigin("", false, tr); err != nil || origin != "assistant" {
		t.Fatalf("%q %v", origin, err)
	}
	usageReason(t, func() error { _, err := MandateOrigin(MandateOriginOwner, false, tr); return err }())
	if got := MandateReviewReason("", tr); got != "review: kept" {
		t.Fatalf("%q", got)
	}
	if got := MandateReviewReason("fine", tr); got != "review: kept — fine" {
		t.Fatalf("%q", got)
	}
	parse := func(text string) (string, error) { return HumanToUTCISO(text, time.UTC) }
	if at, err := MandateExpiry("", parse, tr); err != nil || at != nil {
		t.Fatalf("no end date: %v %v", at, err)
	}
	usageReason(t, func() error { _, err := MandateExpiry("soon", parse, tr); return err }())
	if at, err := MandateExpiry("2027-01-01T10:00", parse, tr); err != nil || *at != "2027-01-01T10:00:00Z" {
		t.Fatalf("%v %v", at, err)
	}
}

func TestTwoBackupsOfOneMinuteKeepTwoNames(t *testing.T) {
	at := time.Date(2026, 12, 16, 1, 30, 0, 0, time.UTC)
	taken := map[string]bool{}
	names := []string{}
	for range 3 {
		name := FreeBackupName(at, func(name string) bool { return taken[name] })
		taken[name] = true
		names = append(names, name)
	}
	want := []string{"assistant-20261216-0130.db", "assistant-20261216-0130_02.db", "assistant-20261216-0130_03.db"}
	if !reflect.DeepEqual(names, want) || !slices.IsSorted(names) {
		t.Fatalf("%v", names)
	}
	if got := FreeBackupName(at, func(string) bool { return true }); got != "" {
		t.Fatalf("a full minute: %q", got)
	}
	// the first copy of the day stays, the later ones of its minute leave first
	if got := BackupsToDelete(names, 1, 1); !reflect.DeepEqual(got, want[1:2]) {
		t.Fatalf("keep 1, days 1: %v", got)
	}
}

func TestBackupNameAndRotation(t *testing.T) {
	at := time.Date(2026, 12, 16, 2, 30, 59, 0, time.FixedZone("x", 3600))
	if got := BackupName(at); got != "assistant-20261216-0130.db" {
		t.Fatalf("%q", got)
	}
	for name, want := range map[string]bool{
		"assistant-20261216-0130.db": true, "assistant-20261216-0130.db.tmp": false,
		"assistant-2026121-60130.db": false, "assistant-20261216-01a0.db": false,
		"assistant-٢٠٢٦١٢١٦-0130.db": false, "notes.txt": false,
		"assistant-20261216-0130_02.db": true, "assistant-20261216-0130_2.db": false,
	} {
		if IsBackupName(name) != want {
			t.Errorf("%q", name)
		}
	}
	names := []string{"other.db", "assistant-20261210-0130.db", "assistant-20261210-0900.db",
		"assistant-20261211-0130.db", "assistant-20261212-0130.db", "assistant-20261212-1200.db",
		"assistant-20261212-1300.db"}
	got := BackupsToDelete(names, 2, 2)
	want := []string{"assistant-20261210-0130.db", "assistant-20261210-0900.db"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keep 2, days 2: %v", got)
	}
	got = BackupsToDelete(names, 2, 1)
	want = []string{"assistant-20261210-0130.db", "assistant-20261210-0900.db", "assistant-20261211-0130.db"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keep 2, days 1: %v", got)
	}
	if got := BackupsToDelete(names, 0, 0); len(got) != 6 {
		t.Fatalf("keep none: %v", got)
	}
	if got := BackupsToDelete(names, -3, 7); len(got) != 3 {
		t.Fatalf("negative keep keeps the daily firsts only: %v", got)
	}
	if got := BackupsToDelete(names, 50, 0); len(got) != 0 {
		t.Fatalf("keep more than there are: %v", got)
	}
	if BackupKeepCount(0) != BackupKeep || BackupKeepCount(3) != 3 || BackupKeepCount(-1) != -1 {
		t.Fatal("keep count")
	}
}
