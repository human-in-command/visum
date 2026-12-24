package core

import (
	"strings"
	"testing"
)

func reviewField(t *testing.T, item Value, key string) Value {
	t.Helper()
	if item.Kind != ValueObject {
		t.Fatalf("item is not an object: %+v", item)
	}
	value, ok := item.Object.Get(key)
	if !ok {
		t.Fatalf("item lacks %q: %+v", key, item)
	}
	return value
}

func TestWelcomeReviewListEmptyWhenNothingMeasured(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{MandatesToVerify: []int64{}, MissingCommands: nil})
	if len(items) != 0 {
		t.Fatalf("expected no review item, got %d", len(items))
	}
}

func TestWelcomeReviewListFollowToConfirm(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{FollowToConfirm: 3})
	if len(items) != 1 {
		t.Fatalf("expected one item, got %d", len(items))
	}
	item := items[0]
	if got := reviewField(t, item, "kind").Text; got != "follow_to_confirm" {
		t.Errorf("kind = %q", got)
	}
	if got := reviewField(t, item, "count").Int; got != 3 {
		t.Errorf("count = %d", got)
	}
	if got := reviewField(t, item, "command").Text; got != "visum follow list" {
		t.Errorf("command = %q", got)
	}
	if text := reviewField(t, item, "text").Text; !strings.Contains(text, "3") || !strings.Contains(text, "visum follow list") {
		t.Errorf("text does not carry the count and the command: %q", text)
	}
}

func TestWelcomeReviewListMailFieldsMissing(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{MailFieldsMissing: 7})
	if len(items) != 1 {
		t.Fatalf("expected one item, got %d", len(items))
	}
	if got := reviewField(t, items[0], "kind").Text; got != "mail_fields_missing" {
		t.Errorf("kind = %q", got)
	}
	if got := reviewField(t, items[0], "count").Int; got != 7 {
		t.Errorf("count = %d", got)
	}
	if got := reviewField(t, items[0], "command").Text; got != "visum message refetch-mail-fields --count" {
		t.Errorf("command = %q", got)
	}
}

func TestWelcomeReviewListMandatesListsIDs(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{MandatesToVerify: []int64{4, 12}})
	if len(items) != 1 {
		t.Fatalf("expected one item, got %d", len(items))
	}
	item := items[0]
	if got := reviewField(t, item, "kind").Text; got != "mandate_to_verify" {
		t.Errorf("kind = %q", got)
	}
	if got := reviewField(t, item, "count").Int; got != 2 {
		t.Errorf("count = %d", got)
	}
	ids := reviewField(t, item, "ids")
	if ids.Kind != ValueList || len(ids.List) != 2 || ids.List[0].Int != 4 || ids.List[1].Int != 12 {
		t.Errorf("ids = %+v", ids)
	}
	if got := reviewField(t, item, "command").Text; got != "visum mandate list" {
		t.Errorf("command = %q", got)
	}
	if text := reviewField(t, item, "text").Text; !strings.Contains(text, "#4, #12") {
		t.Errorf("text does not list the ids: %q", text)
	}
}

func TestWelcomeReviewListMissingCommand(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{
		MissingCommands: []ReviewCommand{{Setting: "[bridge] cmd", Program: "my-bridge"}},
	})
	if len(items) != 1 {
		t.Fatalf("expected one item, got %d", len(items))
	}
	item := items[0]
	if got := reviewField(t, item, "kind").Text; got != "command_missing" {
		t.Errorf("kind = %q", got)
	}
	if got := reviewField(t, item, "setting").Text; got != "[bridge] cmd" {
		t.Errorf("setting = %q", got)
	}
	if got := reviewField(t, item, "program").Text; got != "my-bridge" {
		t.Errorf("program = %q", got)
	}
	if text := reviewField(t, item, "text").Text; !strings.Contains(text, "my-bridge") {
		t.Errorf("text does not name the program: %q", text)
	}
}

func TestWelcomeReviewListKeepsEveryCheckInOrder(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{
		FollowToConfirm:   1,
		MailFieldsMissing: 2,
		MandatesToVerify:  []int64{9},
		MissingCommands: []ReviewCommand{
			{Setting: "[routage] commande", Program: "router-a"},
			{Setting: "[notification] commande_reveil", Program: "wake-b"},
		},
	})
	kinds := make([]string, 0, len(items))
	for _, item := range items {
		kinds = append(kinds, reviewField(t, item, "kind").Text)
	}
	want := []string{"follow_to_confirm", "mail_fields_missing", "mandate_to_verify", "command_missing", "command_missing"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
}

func TestWelcomeReviewListZeroCountsAreOmitted(t *testing.T) {
	items := WelcomeReviewList(testTranslator(t), ReviewFacts{FollowToConfirm: 0, MailFieldsMissing: 0})
	if len(items) != 0 {
		t.Fatalf("zero counts must not be listed, got %d items", len(items))
	}
}
