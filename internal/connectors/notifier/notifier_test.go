// Tests of the wake-up notifier with injected runners and senders: no process is launched, no database opened.
package notifier

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
)

func conf(t *testing.T, pairs ...string) *core.INIFile {
	t.Helper()
	f := core.NewINI()
	for i := 0; i+2 < len(pairs); i += 3 {
		if err := f.Set(pairs[i], pairs[i+1], pairs[i+2]); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func translator(t *testing.T) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

type fakeCommand struct {
	argv    []string
	timeout time.Duration
	result  CommandResult
	err     error
	calls   int
}

func (f *fakeCommand) run(_ context.Context, argv []string, timeout time.Duration) (CommandResult, error) {
	f.calls++
	f.argv, f.timeout = argv, timeout
	return f.result, f.err
}

func TestCommandWakeAppendsLineAndNeverUsesAShell(t *testing.T) {
	fake := &fakeCommand{result: CommandResult{Stdout: " done \n"}}
	n := &CommandNotifier{Conf: conf(t, "notification", "commande_reveil", `my-agent --flag "two words"`,
		"notification", "delai_s", "12"), Run: fake.run, Tr: translator(t)}
	ok, detail, err := n.Wake(context.Background(), "  wake 5 ")
	if err != nil || !ok || detail != "done" {
		t.Fatalf("Wake = %v, %q, %v", ok, detail, err)
	}
	want := []string{"my-agent", "--flag", "two words", "wake 5"}
	if strings.Join(fake.argv, "|") != strings.Join(want, "|") {
		t.Errorf("argv = %q, want %q", fake.argv, want)
	}
	if fake.timeout != 12*time.Second {
		t.Errorf("timeout = %v", fake.timeout)
	}
}

func TestCommandWakeFailuresAreFactsNotLostWakeups(t *testing.T) {
	cases := []struct {
		name   string
		result CommandResult
		err    error
		want   string
	}{
		{"exit code", CommandResult{Code: 3, Stderr: "boom"}, nil, "code 3 : boom"},
		{"exit code without output", CommandResult{Code: 1}, nil, "code 1 :"},
		{"not found", CommandResult{}, ErrCommandNotFound, "wake command not found: my-agent"},
		{"timeout", CommandResult{}, ErrCommandTimeout, "stopped after 30 s"},
		{"not started", CommandResult{}, errors.New("denied"), "not started: denied"},
	}
	for _, c := range cases {
		fake := &fakeCommand{result: c.result, err: c.err}
		n := &CommandNotifier{Conf: conf(t, "notification", "commande_reveil", "my-agent"), Run: fake.run, Tr: translator(t)}
		ok, detail, err := n.Wake(context.Background(), "wake 1")
		if err != nil || ok || !strings.Contains(detail, c.want) {
			t.Errorf("%s: Wake = %v, %q, %v", c.name, ok, detail, err)
		}
	}
}

func TestCommandWakeRefusesBeforeAnyRun(t *testing.T) {
	fake := &fakeCommand{}
	tr := translator(t)
	empty := &CommandNotifier{Conf: conf(t, "notification", "commande_reveil", "x"), Run: fake.run, Tr: tr}
	if ok, detail, err := empty.Wake(context.Background(), "  "); ok || detail == "" || err != nil {
		t.Errorf("empty line: %v %q %v", ok, detail, err)
	}
	for name, pairs := range map[string][]string{
		"no command":    {"notification", "mode", "command"},
		"unreadable":    {"notification", "commande_reveil", `a "b`},
		"delay not int": {"notification", "commande_reveil", "x", "notification", "delai_s", "soon"},
	} {
		n := &CommandNotifier{Conf: conf(t, pairs...), Run: fake.run, Tr: tr}
		var app *core.AppError
		if _, _, err := n.Wake(context.Background(), "wake 1"); !errors.As(err, &app) || app.Code != "config_invalid" {
			t.Errorf("%s: want a configuration error, got %v", name, err)
		}
	}
	if fake.calls != 0 {
		t.Errorf("a refused wake ran the command %d time(s)", fake.calls)
	}
}

type fakeNotes struct {
	res   core.NotesResult
	err   error
	texts []string
}

func (f *fakeNotes) SendNotes(_ context.Context, text, _ string) (core.NotesResult, error) {
	f.texts = append(f.texts, text)
	return f.res, f.err
}

func TestNewChoosesTheChannelByMode(t *testing.T) {
	tr := translator(t)
	notes := &fakeNotes{res: core.NotesResult{OK: true, SendID: 9}}
	opts := Options{Translator: tr, Notes: notes}
	cases := map[string]string{"": "notes", "notes": "notes", "bridge": "bridge", "command": "command"}
	for mode, kind := range cases {
		c := conf(t, "notification", "mode", mode)
		if mode == "" {
			c = conf(t)
		}
		n, err := New(c, opts)
		if err != nil {
			t.Fatalf("%q: %v", mode, err)
		}
		got := map[string]bool{"notes": isNotes(n), "bridge": isBridge(n), "command": isCommand(n)}
		if !got[kind] {
			t.Errorf("mode %q gave %T", mode, n)
		}
	}
	for _, mode := range []string{"commande", "sms"} {
		if _, err := New(conf(t, "notification", "mode", mode), opts); err == nil {
			t.Errorf("mode %q must be refused", mode)
		}
	}
	if _, err := New(conf(t), Options{Translator: tr}); err == nil {
		t.Error("the notes mode without a sender must be refused, not guessed")
	}
}

func isNotes(n core.WakeupNotifier) bool   { _, ok := n.(NotesNotifier); return ok }
func isBridge(n core.WakeupNotifier) bool  { _, ok := n.(BridgeNotifier); return ok }
func isCommand(n core.WakeupNotifier) bool { _, ok := n.(*CommandNotifier); return ok }

func TestNotesNotifierAnswersFactsAndErrors(t *testing.T) {
	tr := translator(t)
	ok, detail, err := NotesNotifier{Sender: &fakeNotes{res: core.NotesResult{OK: true, SendID: 4}}, Tr: tr}.
		Wake(context.Background(), "wake 2")
	if err != nil || !ok || detail != "send #4" {
		t.Errorf("sent: %v %q %v", ok, detail, err)
	}
	ok, detail, err = NotesNotifier{Sender: &fakeNotes{res: core.NotesResult{Reason: "held by cap"}}, Tr: tr}.
		Wake(context.Background(), "wake 2")
	if err != nil || ok || detail != "held by cap" {
		t.Errorf("held: %v %q %v", ok, detail, err)
	}
	if _, _, err = (NotesNotifier{Sender: &fakeNotes{err: errors.New("db")}, Tr: tr}).Wake(context.Background(), "w"); err == nil {
		t.Error("a sender error must reach the caller")
	}
}

func TestBridgeNotifierRefusesBeforeAnyRun(t *testing.T) {
	calls := 0
	run := func(context.Context, []string, string, time.Duration) (bridge.RunResult, error) {
		calls++
		return bridge.RunResult{Stdout: `{"ok": true}`}, nil
	}
	n := BridgeNotifier{Bridge: bridge.New(conf(t, "bridge", "cmd", "/bin/bridge"), run)}
	if ok, _, _ := n.Wake(context.Background(), " "); ok || calls != 0 {
		t.Errorf("an empty line must be refused before any run (ok=%v calls=%d)", ok, calls)
	}
	if ok, _, _ := n.Wake(context.Background(), strings.Repeat("x", 201)); ok || calls != 0 {
		t.Errorf("an overlong line must be refused before any run (ok=%v calls=%d)", ok, calls)
	}
	if ok, detail, err := n.Wake(context.Background(), "wake 1"); !ok || detail != "ok" || err != nil || calls != 1 {
		t.Errorf("wake = %v %q %v calls=%d", ok, detail, err, calls)
	}
}
