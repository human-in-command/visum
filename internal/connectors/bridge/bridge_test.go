// Tests of the bridge adapter against the contract of `assistant/pont.py`, with an injected runner:
// no process is launched and no shell is involved in any case.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func testConf(pairs ...string) *core.INIFile {
	f := core.NewINI()
	_ = f.Set("bridge", "cmd", "/usr/local/bin/my-bridge")
	_ = f.Set("bridge", "timeout_s", "30")
	for i := 0; i+1 < len(pairs); i += 2 {
		_ = f.Set("bridge", pairs[i], pairs[i+1])
	}
	return f
}

// capture is a stand-in runner recording its call and answering canned results.
type capture struct {
	argv    []string
	payload map[string]any
	timeout time.Duration
	result  RunResult
	err     error
}

func (c *capture) run(_ context.Context, argv []string, input string, timeout time.Duration) (RunResult, error) {
	c.argv = argv
	c.timeout = timeout
	if err := json.Unmarshal([]byte(input), &c.payload); err != nil {
		return RunResult{}, err
	}
	return c.result, c.err
}

func answerJSON(t *testing.T, body string) RunResult {
	t.Helper()
	return RunResult{Code: 0, Stdout: body}
}

// TestWakeChannel: the wake request carries `[bridge] channel` (trimmed) when set, and has no `channel` key otherwise.
func TestWakeChannel(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		want          string
		present       bool
	}{{"set", " 11 ", "11", true}, {"named", "ops", "ops", true}, {"empty", "", "", false}, {"blank", "  ", "", false}} {
		rec := &capture{result: RunResult{Stdout: `{"ok": true}`}}
		b := New(testConf("channel", tc.setting), rec.run)
		if ok, detail := b.Wake(context.Background(), "hi"); !ok {
			t.Fatalf("%s: wake: %q", tc.name, detail)
		}
		got, has := rec.payload["channel"]
		if has != tc.present || (has && got != tc.want) || rec.payload["text"] != "hi" || rec.payload["action"] != "wake" {
			t.Errorf("%s: payload %v", tc.name, rec.payload)
		}
	}
}

func TestWakeAndNotify(t *testing.T) {
	rec := &capture{result: answerJSON(t, `{"ok": true, "detail": "sent"}`)}
	b := New(testConf(), rec.run)
	ok, detail := b.Wake(context.Background(), "wake #42: urgent")
	if !ok || detail != "sent" {
		t.Fatalf("wake: %v %q", ok, detail)
	}
	if len(rec.argv) != 1 || rec.argv[0] != "/usr/local/bin/my-bridge" || rec.timeout != 30*time.Second {
		t.Errorf("runner call: %v %v", rec.argv, rec.timeout)
	}
	want := map[string]any{"action": "wake", "text": "wake #42: urgent"}
	if len(rec.payload) != len(want) || rec.payload["action"] != "wake" || rec.payload["text"] != want["text"] {
		t.Errorf("payload: %v", rec.payload)
	}
	if err := b.Notify(context.Background(), "ping"); err != nil {
		t.Errorf("notify: %v", err)
	}
	if ok, detail := b.Wake(context.Background(), "   "); ok || !strings.Contains(detail, "empty") {
		t.Errorf("empty wake must be refused: %v %q", ok, detail)
	}
	long := strings.Repeat("x", MaxWakeRunes+1)
	if ok, detail := b.Wake(context.Background(), long); ok || !strings.Contains(detail, "exceeds") {
		t.Errorf("overlong wake must be refused: %v %q", ok, detail)
	}
}

func TestPostAndAsk(t *testing.T) {
	rec := &capture{result: answerJSON(t, `{"ok": true, "message_id": 901}`)}
	b := New(testConf(), rec.run)
	replyTo := core.IntValue(42)
	got, err := b.Post(context.Background(), "10", "notes text", PostOptions{Summary: "Short", ReplyTo: &replyTo})
	if err != nil || got.MessageID.Int != 901 || got.MessageID.Kind != core.ValueInt {
		t.Fatalf("post: %+v %v", got, err)
	}
	if rec.payload["action"] != "post" || rec.payload["channel"] != "10" || rec.payload["summary"] != "Short" ||
		rec.payload["reply_to"] != float64(42) {
		t.Errorf("post payload: %v", rec.payload)
	}
	recommended := 1
	asked, err := b.Ask(context.Background(), "10", "Approve?", AskOptions{
		Options: []string{"Yes", "No"}, Recommended: &recommended, Summary: "Vote", To: "owner",
	})
	if err != nil || asked.MessageID.Int != 901 {
		t.Fatalf("ask: %+v %v", asked, err)
	}
	if rec.payload["action"] != "ask" || rec.payload["recommended"] != float64(1) || rec.payload["to"] != "owner" {
		t.Errorf("ask payload: %v", rec.payload)
	}
	options, _ := rec.payload["options"].([]any)
	if len(options) != 2 || options[0] != "Yes" || options[1] != "No" {
		t.Errorf("ask options: %v", rec.payload["options"])
	}
}

func TestRead(t *testing.T) {
	rec := &capture{result: answerJSON(t,
		`{"ok": true, "message": {"id": 55, "author": "owner@control", "text": "go", "created_at": "2026-12-01T10:00:00Z"}}`)}
	b := New(testConf(), rec.run)
	msg, found, err := b.Read(context.Background(), "10", core.IntValue(55))
	if err != nil || !found {
		t.Fatalf("read: %v %v", found, err)
	}
	author, _ := msg.Object.Get("author")
	if author.Text != "owner@control" {
		t.Errorf("read author: %q (%v)", author.Text, msg)
	}
	if rec.payload["action"] != "read" || rec.payload["message_id"] != float64(55) {
		t.Errorf("read payload: %v", rec.payload)
	}
	rec.result = answerJSON(t, `{"ok": true, "message": null}`)
	if _, found, err := b.Read(context.Background(), "10", core.IntValue(99)); err != nil || found {
		t.Errorf("read null: %v %v", found, err)
	}
	rec.result = answerJSON(t, `{"ok": true, "message": "text"}`)
	if _, _, err := b.Read(context.Background(), "10", core.IntValue(1)); err == nil {
		t.Error("a non-object message must be refused")
	}
}

func TestBridgeFailures(t *testing.T) {
	ctx := context.Background()
	rec := &capture{}
	b := New(testConf(), rec.run)

	rec.result = RunResult{Code: 1, Stdout: "", Stderr: "boom"}
	if _, err := b.Post(ctx, "10", "x", PostOptions{}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("exit failure: %v", err)
	}
	rec.result = RunResult{Code: 0, Stdout: "not-json"}
	if _, err := b.Post(ctx, "10", "x", PostOptions{}); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Errorf("invalid JSON: %v", err)
	}
	rec.result = answerJSON(t, `{"ok": false, "error": "denied"}`)
	if _, err := b.Post(ctx, "10", "x", PostOptions{}); err == nil || err.Error() != "denied" {
		t.Errorf("ok=false: %v", err)
	}
	var appErr *core.AppError
	if _, err := b.Post(ctx, "10", "x", PostOptions{}); !errors.As(err, &appErr) || appErr.Exit() != core.ExitExternal {
		t.Errorf("bridge failures exit external: %v", err)
	}
	rec.result = answerJSON(t, `[1, 2]`)
	if _, err := b.Post(ctx, "10", "x", PostOptions{}); err == nil || !strings.Contains(err.Error(), "must be an object") {
		t.Errorf("non-object answer: %v", err)
	}
	rec.result = RunResult{Code: 0, Stdout: "  "}
	if _, err := b.Post(ctx, "10", "x", PostOptions{}); err == nil || !strings.Contains(err.Error(), "empty bridge response") {
		t.Errorf("empty answer: %v", err)
	}
}

func TestBridgeCommandAndTimeout(t *testing.T) {
	if _, err := BridgeCommand(testConf("cmd", "")); err == nil {
		t.Error("an empty bridge command is refused")
	} else {
		var appErr *core.AppError
		if !errors.As(err, &appErr) || appErr.Exit() != core.ExitUsage {
			t.Errorf("a missing command exits usage: %v", err)
		}
	}
	if _, err := BridgeCommand(testConf("cmd", `"unterminated`)); err == nil {
		t.Error("an unterminated quote is refused")
	}
	argv, err := BridgeCommand(testConf("cmd", `/opt/bridge\ tool/run --flag "two words"`))
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(argv) != 3 || argv[0] != "/opt/bridge tool/run" || argv[2] != "two words" {
		t.Errorf("split argv: %q", argv)
	}
	timeout, err := BridgeTimeout(testConf("timeout_s", "not-a-number"))
	if err == nil || timeout != 0 {
		t.Errorf("a bad timeout is refused: %v %v", timeout, err)
	}
	if timeout, err := BridgeTimeout(testConf("timeout_s", "")); err != nil || timeout != time.Minute {
		t.Errorf("an absent timeout is the default: %v %v", timeout, err)
	}
	if timeout, err := BridgeTimeout(testConf("timeout_s", "0")); err != nil || timeout != time.Second {
		t.Errorf("a zero timeout floors to one second: %v %v", timeout, err)
	}
}

func TestSplitCommandMatchesShlexShapes(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"/bin/run a b", []string{"/bin/run", "a", "b"}},
		{"/bin/run 'a b' c", []string{"/bin/run", "a b", "c"}},
		{`/bin/run "a \"b\" c"`, []string{"/bin/run", `a "b" c`}},
		{`/bin/run a\ b`, []string{"/bin/run", "a b"}},
		{`/bin/run ""`, []string{"/bin/run", ""}},
		{"  \t/bin/run  ", []string{"/bin/run"}},
	} {
		got, err := SplitCommand(c.text)
		if err != nil {
			t.Errorf("%q: %v", c.text, err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("%q: got %q want %q", c.text, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: got %q want %q", c.text, got, c.want)
				break
			}
		}
	}
	if _, err := SplitCommand("/bin/run 'open"); err == nil {
		t.Error("an open single quote is refused")
	}
	if _, err := SplitCommand("/bin/run trailing\\"); err == nil {
		t.Error("a trailing escape is refused")
	}
}
