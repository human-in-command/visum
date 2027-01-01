package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

var sameInEnglish = strings.Fields("absent accepted account active agenda alert_acknowledged alert_ignored " +
	"alert_resolved alert_triggered app application_id assigned assistant audit author auto auto_generated " +
	"auto_replied auto_reply bcc budget bulk cc checkpoint ci_activity client code command comment conversation " +
	"conversation_mail cordial correction decision declined delivery_report direct domain event_change event_id " +
	"fail failed flag follow forge frequent graph high ical_uid image immediate import incident_acknowledged " +
	"incident_ignored incident_resolved incident_triggered interaction invitation junk keyword link list low m365 " +
	"machine mail manual mentioned message mute ninja no none normal notResponded notes obsolete one_click " +
	"operation ordinary organizer other own_activity owner pass pattern primary push rare reaction read_report " +
	"reason relation removed reply_to reserved review_requested security_alert sender set signature source_absent " +
	"source_type space star state_change style subscribed team team_mention tentative tentativelyAccepted to " +
	"topic tracker uncertain unknown urgent variable verification watch busy free msg oof question rule ticket url " +
	"workingElsewhere")

var keptAsStored = map[string]string{
	"base":            "name of the built-in router, written as is in the configuration",
	"defaut":          "space slug",
	"canal":           "object table of a link, printed as channel by the scope reference",
	"piece":           "object table of a link, printed as attachment by the scope reference",
	"ecriture":        "channel rights, never printed",
	"mot":             "frozen urgency rule type, never printed",
	"defaut_confirme": "follow rule origin, never printed",
	"revoque":         "mandate state still printed in French",
}

func TestEveryClosedWordHasAnEnglishName(t *testing.T) {
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	values, ok := tr.NameTable(core.CategoryValues)
	if !ok {
		t.Fatal("no value table")
	}
	words := slices.Concat(core.StoredLinkTypes, core.StoredRoles, core.StoredIdentities, core.StoredStops,
		core.StoredFusionWords, core.LearningStates, core.LearningFamilies, core.CalendarShownAs,
		[]string{historyStopBudget, historyStopRateLimited, historyStopFailures, historyStopDone, builtInRouter})
	for _, word := range core.DefaultLinkTypes {
		words = append(words, word)
	}
	for word := range core.SystemLinkTypes {
		words = append(words, word)
	}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	lists := regexp.MustCompile(`CHECK\s*\([^;]*?\bIN\s*\(((?:\s*'[^'\n]*'\s*,?)+)\)`)
	quoted := regexp.MustCompile(`'([^']*)'`)
	fromSchema := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		text, err := os.ReadFile(source) //nolint:gosec // the sources of this package
		if err != nil {
			t.Fatal(err)
		}
		for _, list := range lists.FindAllStringSubmatch(string(text), -1) {
			for _, word := range quoted.FindAllStringSubmatch(list[1], -1) {
				words = append(words, word[1])
				fromSchema++
			}
		}
	}
	if fromSchema < 200 {
		t.Fatalf("only %d words read from the schema", fromSchema)
	}
	slices.Sort(words)
	for _, word := range slices.Compact(words) {
		_, named := values[word]
		_, attendee := core.AttendeeLabelWords[word]
		_, kept := keptAsStored[word]
		if word != "" && !named && !attendee && !kept && !slices.Contains(sameInEnglish, word) {
			t.Errorf("%q has no English name: add it to the values of locales/names.json", word)
		}
	}
}
