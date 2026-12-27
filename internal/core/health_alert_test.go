package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

var healthAlertNow = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

func degradedAccount(slug string) AccountHealth {
	return AccountHealth{Account: slug, Status: HealthStatusDegraded, Reasons: []string{HealthReasonStale},
		Fix: "visum connection --state --account " + slug}
}

func okAccount(slug string) AccountHealth {
	return AccountHealth{Account: slug, Status: HealthStatusOK, Reasons: []string{}}
}

func TestPlanHealthAlertsSendsNothingWhenEveryAccountIsOK(t *testing.T) {
	report := BuildHealthReport([]AccountHealth{okAccount("alpha")}, false)
	plan := PlanHealthAlerts(report, map[string]string{}, healthAlertNow)
	if len(plan.Send) != 0 || len(plan.Clear) != 0 {
		t.Fatalf("plan = %+v, want nothing", plan)
	}
}

func TestPlanHealthAlertsTellsADegradedAccountOnce(t *testing.T) {
	report := BuildHealthReport([]AccountHealth{degradedAccount("alpha")}, false)
	plan := PlanHealthAlerts(report, map[string]string{}, healthAlertNow)
	if len(plan.Send) != 1 || plan.Send[0].Account != "alpha" || plan.Send[0].Key != "alpha" {
		t.Fatalf("Send = %+v, want alpha once", plan.Send)
	}
	if plan.Send[0].Fix != "visum connection --state --account alpha" || len(plan.Send[0].Reasons) != 1 {
		t.Fatalf("the alert must name the reason and the fix: %+v", plan.Send[0])
	}
	recent := map[string]string{"alpha": ToUTCISO(healthAlertNow.Add(-time.Hour))}
	if again := PlanHealthAlerts(report, recent, healthAlertNow); len(again.Send) != 0 {
		t.Fatalf("an incident told an hour ago must stay quiet, got %+v", again.Send)
	}
}

func TestPlanHealthAlertsRepeatsAnOpenIncidentOnceADay(t *testing.T) {
	report := BuildHealthReport([]AccountHealth{degradedAccount("alpha")}, false)
	day := map[string]string{"alpha": ToUTCISO(healthAlertNow.Add(-HealthAlertRepeat))}
	if plan := PlanHealthAlerts(report, day, healthAlertNow); len(plan.Send) != 1 {
		t.Fatalf("a day after the last alert the incident is told again, got %+v", plan.Send)
	}
	unreadable := map[string]string{"alpha": "not a date"}
	if plan := PlanHealthAlerts(report, unreadable, healthAlertNow); len(plan.Send) != 1 {
		t.Fatalf("an unreadable mark must not silence the alert, got %+v", plan.Send)
	}
}

func TestPlanHealthAlertsDropsTheMarkWhenTheAccountIsOKAgain(t *testing.T) {
	report := BuildHealthReport([]AccountHealth{okAccount("alpha")}, false)
	marks := map[string]string{"alpha": ToUTCISO(healthAlertNow.Add(-time.Hour))}
	plan := PlanHealthAlerts(report, marks, healthAlertNow)
	if len(plan.Send) != 0 || !reflect.DeepEqual(plan.Clear, []string{"alpha"}) {
		t.Fatalf("plan = %+v, want the mark of alpha dropped and nothing sent", plan)
	}
}

func TestPlanHealthAlertsTellsANewIncidentAtOnceAfterRecovery(t *testing.T) {
	recovered := BuildHealthReport([]AccountHealth{okAccount("alpha")}, false)
	degraded := BuildHealthReport([]AccountHealth{degradedAccount("alpha")}, false)
	marks := map[string]string{"alpha": ToUTCISO(healthAlertNow.Add(-time.Hour))}
	if plan := PlanHealthAlerts(recovered, marks, healthAlertNow); !reflect.DeepEqual(plan.Clear, []string{"alpha"}) {
		t.Fatalf("Clear = %+v, want the mark of alpha dropped on recovery", plan.Clear)
	}
	if plan := PlanHealthAlerts(degraded, map[string]string{}, healthAlertNow); len(plan.Send) != 1 {
		t.Fatalf("a new incident after the account was ok again must be told at once, got %+v", plan.Send)
	}
}

func TestPlanHealthAlertsTellsARefusedSignalAndDropsItsMarkOnceBack(t *testing.T) {
	refused := BuildHealthReport([]AccountHealth{okAccount("alpha")}, true)
	plan := PlanHealthAlerts(refused, map[string]string{}, healthAlertNow)
	if len(plan.Send) != 1 || plan.Send[0].Key != HealthSignalKey {
		t.Fatalf("Send = %+v, want the refused signal", plan.Send)
	}
	back := BuildHealthReport([]AccountHealth{okAccount("alpha")}, false)
	marks := map[string]string{HealthSignalKey: ToUTCISO(healthAlertNow.Add(-time.Hour))}
	if plan := PlanHealthAlerts(back, marks, healthAlertNow); !reflect.DeepEqual(plan.Clear, []string{HealthSignalKey}) {
		t.Fatalf("Clear = %+v, want the signal mark dropped", plan.Clear)
	}
}

func TestPlanHealthAlertsDropsTheMarkOfAnAccountNoLongerSeen(t *testing.T) {
	report := BuildHealthReport([]AccountHealth{okAccount("alpha")}, false)
	marks := map[string]string{"gone": ToUTCISO(healthAlertNow.Add(-time.Hour))}
	if plan := PlanHealthAlerts(report, marks, healthAlertNow); !reflect.DeepEqual(plan.Clear, []string{"gone"}) {
		t.Fatalf("Clear = %+v, want the mark of the unknown account dropped", plan.Clear)
	}
}

func TestHealthMarksKeepOnlyTheIncidentKeys(t *testing.T) {
	rows := map[string]string{HealthMarkKey("alpha"): "2026-03-10T11:00:00Z", "phase": "adoption"}
	want := map[string]string{"alpha": "2026-03-10T11:00:00Z"}
	if got := HealthMarks(rows); !reflect.DeepEqual(got, want) {
		t.Fatalf("HealthMarks = %+v, want %+v", got, want)
	}
}

func TestUnreadableHealthAlertCarriesTheDatabaseIncident(t *testing.T) {
	item := UnreadableHealthAlert("database is locked")
	if item.Key != HealthBaseKey || item.Detail != "database is locked" {
		t.Fatalf("item = %+v", item)
	}
}

func TestHealthAlertTextStaysWithinTheBridgeLineAndKeepsTheFirstAccounts(t *testing.T) {
	tr := mustTranslator(t, "en")
	var items []HealthAlertItem
	for i := 0; i < 12; i++ {
		slug := "account-with-a-long-name-" + string(rune('a'+i))
		items = append(items, HealthAlertItem{Key: slug, Account: slug,
			Reasons: []string{HealthReasonStale, HealthReasonFailing}, Fix: "visum connection --state --account " + slug})
	}
	text := HealthAlertText(items, tr)
	if n := utf8RuneCount(text); n > wakeupSignalChars {
		t.Fatalf("alert of %d characters, want at most %d: %q", n, wakeupSignalChars, text)
	}
	if !strings.Contains(text, "account-with-a-long-name-a") || !strings.Contains(text, "more") {
		t.Fatalf("the first account is named and the rest counted: %q", text)
	}
}

func TestHealthAlertTextCutsALongDatabaseError(t *testing.T) {
	tr := mustTranslator(t, "en")
	long := strings.Repeat("disk error ", 60)
	text := HealthAlertText([]HealthAlertItem{UnreadableHealthAlert(long)}, tr)
	if n := utf8RuneCount(text); n > wakeupSignalChars {
		t.Fatalf("alert of %d characters, want at most %d", n, wakeupSignalChars)
	}
	if !strings.Contains(text, "cannot be read") {
		t.Fatalf("the incident is still named: %q", text)
	}
}

func TestUnreadableAlertIsDueOnceADay(t *testing.T) {
	if !UnreadableAlertDue("", healthAlertNow) {
		t.Fatal("no mark: the unreadable database is told")
	}
	if UnreadableAlertDue(ToUTCISO(healthAlertNow.Add(-time.Hour)), healthAlertNow) {
		t.Fatal("told an hour ago: quiet")
	}
	if !UnreadableAlertDue(ToUTCISO(healthAlertNow.Add(-HealthAlertRepeat)), healthAlertNow) {
		t.Fatal("told a day ago: told again")
	}
	if !UnreadableAlertDue("not a date", healthAlertNow) {
		t.Fatal("an unreadable mark tells again")
	}
}

func TestHealthAlertTextLocalizesPhoneAlertsAndFitsWithinBudget(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr := mustTranslator(t, lang)
		for _, code := range []string{"phone_unreachable", "phone_timeout"} {
			item := HealthAlertItem{
				Key:       "gmessages-main",
				Account:   "gmessages-main",
				Reasons:   []string{HealthReasonFailing},
				Fix:       "keep the paired phone switched on, connected to the internet, with Google Messages open on it",
				ErrorCode: code,
			}
			text := HealthAlertText([]HealthAlertItem{item}, tr)
			if n := utf8RuneCount(text); n > wakeupSignalChars {
				t.Fatalf("%s/%s: alert of %d runes, want <= %d: %q", lang, code, n, wakeupSignalChars, text)
			}
			if strings.HasSuffix(text, "…") {
				t.Fatalf("%s/%s: single phone alert should not be truncated: %q", lang, code, text)
			}
			if lang == "fr" && strings.Contains(text, "paired phone") {
				t.Fatalf("fr/%s: English fix leaked into French alert: %q", code, text)
			}
		}
	}
}

func TestHealthAlertTextTruncatesOverlongSingleClauseCleanly(t *testing.T) {
	tr := mustTranslator(t, "en")
	longSlug := "gmessages-" + strings.Repeat("word ", 50)
	text := HealthAlertText([]HealthAlertItem{{
		Key:     longSlug,
		Account: longSlug,
		Reasons: []string{HealthReasonFailing},
		Fix:     "visum connection --state",
	}}, tr)
	if n := utf8RuneCount(text); n > wakeupSignalChars {
		t.Fatalf("alert of %d runes, want <= %d: %q", n, wakeupSignalChars, text)
	}
	if !strings.HasSuffix(text, "…") || strings.Contains(text, "wor…") {
		t.Fatalf("overlong alert must end cleanly with ellipsis: %q", text)
	}
}

func utf8RuneCount(s string) int { return len([]rune(s)) }
