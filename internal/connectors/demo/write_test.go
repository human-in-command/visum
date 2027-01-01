package demo_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

func demoWriteCalls(t *testing.T, writes demo.Writes, authorize func(action, target string) core.WriteAuthorization,
) map[string]func() (core.WriteReceipt, error) {
	t.Helper()
	ctx := context.Background()
	return map[string]func() (core.WriteReceipt, error){
		"chat": func() (core.WriteReceipt, error) {
			return writes.SendChat(ctx, authorize(core.PreflightActionMessage, "chat-daniel"),
				core.ChatMessageWrite{ChatRef: "chat-daniel", Body: "Hi"})
		},
		"owner mail": func() (core.WriteReceipt, error) {
			return writes.SendOwnerMail(ctx, authorize(core.PreflightActionMail, core.WriteOwnerMailRef),
				core.OwnerMailWrite{Subject: "Re: x", Text: "Hi"})
		},
		"reaction": func() (core.WriteReceipt, error) {
			return writes.React(ctx, authorize(core.PreflightActionReaction, "chat-daniel"),
				core.ReactionWrite{ChatRef: "chat-daniel", MessageRef: "m-1", Reaction: "like"})
		},
	}
}

func translator(t *testing.T) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func authorized(t *testing.T) func(action, target string) core.WriteAuthorization {
	t.Helper()
	return func(action, target string) core.WriteAuthorization {
		authorization, err := contracttest.Authorize(action, target)
		if err != nil {
			t.Fatal(err)
		}
		return authorization
	}
}

func TestWritesAreRecordedAsSimulated(t *testing.T) {
	for name, call := range demoWriteCalls(t, demo.NewWrites(translator(t)), authorized(t)) {
		receipt, err := call()
		if err != nil {
			t.Fatalf("%s: want a simulated write, got %v", name, err)
		}
		if !demo.IsSimulated(receipt.MessageRef) || receipt.Status != 0 {
			t.Errorf("%s: want a simulated reference and no status, got %+v", name, receipt)
		}
	}
}

func TestWritesWithoutAuthorizationAreRefused(t *testing.T) {
	none := func(string, string) core.WriteAuthorization { return core.WriteAuthorization{} }
	for name, call := range demoWriteCalls(t, demo.NewWrites(translator(t)), none) {
		receipt, err := call()
		var refused *core.RefusalsError
		if !errors.As(err, &refused) || refused.Exit() != 3 {
			t.Fatalf("%s: want a guardrail refusal (exit 3), got %v", name, err)
		}
		if receipt != (core.WriteReceipt{}) {
			t.Errorf("%s: a refused write records nothing, got %+v", name, receipt)
		}
	}
}

func TestWriteToAnotherTargetIsRefused(t *testing.T) {
	authorization := authorized(t)(core.PreflightActionMessage, "chat-daniel")
	_, err := demo.NewWrites(translator(t)).SendChat(context.Background(), authorization,
		core.ChatMessageWrite{ChatRef: "chat-delivery", Body: "Hi"})
	var refused *core.RefusalsError
	if !errors.As(err, &refused) || refused.Exit() != 3 {
		t.Fatalf("want a guardrail refusal (exit 3) for another conversation, got %v", err)
	}
}

func TestOpenChatRecordsANewSimulatedConversation(t *testing.T) {
	authorization := authorized(t)(core.PreflightActionMessage, "person:5")
	receipt, err := demo.NewWrites(translator(t)).OpenChat(context.Background(), authorization, core.NewChatWrite{
		TargetRef: "person:5", Recipients: []core.ChatTarget{{Name: "Hannah Becker", Mail: "hannah@example.com"}},
		Body: "Hi"})
	if err != nil {
		t.Fatal(err)
	}
	if !receipt.Created || !demo.IsSimulated(receipt.ChatRef) || !demo.IsSimulated(receipt.MessageRef) {
		t.Errorf("want a created conversation under simulated references, got %+v", receipt)
	}
	if len(receipt.Members) != 2 || receipt.Members[0].Mail != demo.OwnerMail ||
		receipt.Members[1].Mail != "hannah@example.com" {
		t.Errorf("want the trial owner and the recipient as members, got %+v", receipt.Members)
	}
}

func TestOpenChatKeepsTheConversationOfAPreviousAttempt(t *testing.T) {
	authorization := authorized(t)(core.PreflightActionMessage, "person:5")
	receipt, err := demo.NewWrites(translator(t)).OpenChat(context.Background(), authorization,
		core.NewChatWrite{TargetRef: "person:5", ChatRef: "chat-left", Body: "Hi"})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Created || receipt.ChatRef != "chat-left" || !strings.HasSuffix(receipt.MessageRef, ":chat-left") {
		t.Errorf("want the existing conversation kept, got %+v", receipt)
	}
}

func TestConnectorStillDeclaresNoWrite(t *testing.T) {
	connector, err := demo.Open(connectors.Environment{})
	if err != nil {
		t.Fatal(err)
	}
	if _, writes := connector.(core.ConnectorWrite); writes || connector.Capabilities().CanWrite {
		t.Error("the trial connector must declare and implement no write")
	}
}

func TestDemoMarkNeedsItsAuthorization(t *testing.T) {
	tr := translator(t)
	connector, err := demo.Open(connectors.Environment{Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	marks, ok := connector.(core.ConnectorMarks)
	if !ok {
		t.Fatal("the demo connector marks")
	}
	mark := core.MarkWrite{MessageRef: "m-1", Kind: core.MarkFlag}
	for name, authorization := range map[string]core.WriteAuthorization{
		"none":         {},
		"other action": authorized(t)(core.PreflightActionMail, "m-1"),
	} {
		_, err := marks.SetMark(context.Background(), authorization, mark)
		var refusal *core.RefusalsError
		if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
			t.Errorf("%s: %v", name, err)
		}
	}
	authorization, err := core.AuthorizeMark(1, demo.Name, "m-1", tr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := marks.SetMark(context.Background(), authorization, mark); err != nil {
		t.Errorf("refused: %v", err)
	}
}

func TestCalendarWriteIsRecordedAsSimulated(t *testing.T) {
	writes := demo.NewWrites(translator(t))
	start, end := "2026-04-02T09:00:00Z", "2026-04-02T10:00:00Z"
	shown, topic, teams := "tentative", "Focus slot", true
	block := core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields:    core.CalendarFields{Subject: &topic, Start: &start, End: &end, ShownAs: &shown},
	}
	receipt, err := writes.WriteCalendar(context.Background(),
		authorized(t)(core.PreflightActionAgenda, core.WriteCalendarRef("")), block)
	if err != nil || !demo.IsSimulated(receipt.EventRef) || receipt.Status != 0 || receipt.Event == nil {
		t.Fatalf("want a simulated reference and event, got %+v, %v", receipt, err)
	}
	ev := receipt.Event
	if ev.Ref != receipt.EventRef || ev.Subject != core.BlockSubject(topic) || ev.Start != start || ev.End != end ||
		!ev.OwnerOrganizes || ev.OrganizerName != demo.OwnerName || ev.OrganizerMail != demo.OwnerMail ||
		ev.OwnerAnswer != "organizer" || ev.ShownAs != shown || ev.Online || ev.AgendaID != "" ||
		ev.Signature == "" || len(ev.Attendees) != 0 {
		t.Errorf("block event: %+v", ev)
	}

	meetingTopic := "Project sync"
	meeting := core.CalendarWrite{
		Operation: core.CalendarMeeting,
		Fields: core.CalendarFields{
			Subject: &meetingTopic, Start: &start, End: &end, Teams: &teams,
			Invitees: []core.CalendarInvitee{
				{Address: "Daniel.Okafor@brightwater-foods.example", Role: core.InviteeRequired},
				{Address: "priya.raman@larkspur.example", Role: core.InviteeOptional},
			},
		},
	}
	receipt, err = writes.WriteCalendar(context.Background(),
		authorized(t)(core.PreflightActionAgenda, core.WriteCalendarRef("")), meeting)
	if err != nil || !demo.IsSimulated(receipt.EventRef) || receipt.Event == nil {
		t.Fatalf("meeting receipt: %+v, %v", receipt, err)
	}
	ev = receipt.Event
	if ev.Ref != receipt.EventRef || ev.Subject != meetingTopic || !ev.OwnerOrganizes ||
		ev.OwnerAnswer != "organizer" || ev.ShownAs != "busy" || !ev.Online || len(ev.Attendees) != 2 ||
		ev.Attendees[0] != (core.SourceAttendee{Mail: "daniel.okafor@brightwater-foods.example", Role: core.InviteeRequired}) ||
		ev.Attendees[1] != (core.SourceAttendee{Mail: "priya.raman@larkspur.example", Role: core.InviteeOptional}) {
		t.Errorf("meeting event: %+v", ev)
	}

	for _, op := range []string{core.CalendarReply, core.CalendarModify, core.CalendarDelete} {
		existing := core.CalendarWrite{Operation: op, EventRef: "demo-ev-1"}
		receipt, err = writes.WriteCalendar(context.Background(),
			authorized(t)(core.PreflightActionAgenda, core.WriteCalendarRef("demo-ev-1")), existing)
		if err != nil || !demo.IsSimulated(receipt.EventRef) || receipt.Event != nil {
			t.Errorf("%s: want simulated reference without event, got %+v, %v", op, receipt, err)
		}
	}

	_, err = writes.WriteCalendar(context.Background(), core.WriteAuthorization{}, block)
	var refused *core.RefusalsError
	if !errors.As(err, &refused) || refused.Exit() != 3 {
		t.Errorf("want a guardrail refusal (exit 3), got %v", err)
	}
}
