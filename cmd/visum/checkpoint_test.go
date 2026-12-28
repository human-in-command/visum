package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestCheckpointListDefaultScope(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "--json", "checkpoint", "list")
	if code != 0 {
		t.Fatalf("list: exit %d stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "checkpoint list" {
		t.Fatalf("command: %v", doc["command"])
	}
	data := dataOf(t, doc)
	schedules, _ := data["schedules"].([]any)
	if len(schedules) != 1 {
		t.Fatalf("one scope on an empty configuration: %v", data["schedules"])
	}
	scope, _ := schedules[0].(map[string]any)
	if scope["scope"] != "default" || scope["slug"] != nil {
		t.Errorf("default scope: %+v", scope)
	}
	times, _ := scope["times"].([]any)
	if len(times) != 3 || times[0] != "08:00" || times[2] != "17:00" {
		t.Errorf("times: %v", times)
	}
	if scope["days"] != "mon-fri" || scope["weekly_report"] != "fri 17:00" || scope["weekly_review"] != "fri 08:00" {
		t.Errorf("schedule texts: %+v", scope)
	}
	next, _ := scope["next"].([]any)
	if len(next) != 3 {
		t.Errorf("three next checkpoints: %v", next)
	}
}

func TestCheckpointCloseAndHelpNative(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "--json", "checkpoint", "close", "--checkpoint", "08:00")
	if code != 0 {
		t.Fatalf("close: exit %d stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "checkpoint close" {
		t.Fatalf("command: %v", doc["command"])
	}
	data := dataOf(t, doc)
	if data["checkpoint"] != "8h" || data["already_closed"] != false {
		t.Errorf("close data: %+v", data)
	}
	for _, argv := range [][]string{
		{"checkpoint", "list", "--help"},
		{"checkpoint", "close", "--help"},
	} {
		stdout, stderr, code := call(t, argv...)
		if code != 0 {
			t.Fatalf("%v: exit %d stderr %q", argv, code, stderr)
		}
		if !strings.Contains(stdout, "usage: visum checkpoint") || !strings.Contains(stdout, "-h, --help") {
			t.Fatalf("%v: unexpected help: %s", argv, stdout)
		}
	}
}

func TestCheckpointCloseDeclaresReadAt(t *testing.T) {
	for _, opt := range checkpointCloseDecl().options {
		if opt.flag != "--read-at" {
			continue
		}
		if opt.dest != "read_at" || opt.kind != optText || opt.metavar != "ISO" || opt.help != "arg.checkpoint close.read-at" {
			t.Errorf("--read-at declaration: %+v", opt)
		}
		return
	}
	t.Fatal("checkpoint close does not declare --read-at")
}

func TestReadAtReasonsNameTheValueAndTheRule(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	native := nativeRead{rt: runtimeConfig{tr: tr}}
	for err, want := range map[error]string{
		core.ErrReadAtInvalid:        "not a UTC timestamp",
		core.ErrReadAtFuture:         "later than now",
		core.ErrReadAtBeforePrevious: "earlier than the previous checkpoint",
	} {
		if reason := readAtReason(native, "junk", err); !strings.Contains(reason, want) || !strings.Contains(reason, "junk") {
			t.Errorf("%v: reason %q", err, reason)
		}
	}
	if reason := readAtReason(native, "x", errSentinelOther); reason != errSentinelOther.Error() {
		t.Errorf("another failure keeps its own words: %q", reason)
	}
}

var errSentinelOther = errors.New("some other failure")

func TestEmptyReadAtIsRefused(t *testing.T) {
	cases := map[string]struct {
		texts map[string][]string
		want  bool
	}{
		"explicit empty":  {map[string][]string{"read_at": {""}}, true},
		"explicit blanks": {map[string][]string{"read_at": {"   "}}, true},
		"absent":          {map[string][]string{}, false},
		"a timestamp":     {map[string][]string{"read_at": {"2026-12-24T10:00:00Z"}}, false},
	}
	for name, c := range cases {
		if got := emptyReadAt(&leafValues{texts: c.texts}); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestToHandleCheckpointBlockCarriesReadAt(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	obj := core.NewOrderedObject()
	appendCheckpointBlocks(&obj, &store.CheckpointExtras{Label: "8h", ReadAt: "2026-12-24T10:00:00Z"},
		nativeRead{rt: runtimeConfig{tr: tr, loc: time.UTC}})
	readAt, ok := obj.Get("read_at")
	if !ok || readAt.Text != "2026-12-24T10:00:00Z" {
		t.Errorf("read_at in the checkpoint block: %+v (present %v)", readAt, ok)
	}
}

func TestCloseCheckpointObjectNote(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	same := closeCheckpointObject(store.CloseCheckpointResult{
		Point: "8h", Key: "2026-01-06 8h", AlreadyClosed: true, ReportedSends: []int64{},
	}, time.UTC, tr)
	if note, ok := same.Object.Get("note"); !ok || !strings.Contains(note.Text, "already closed") {
		t.Errorf("same checkpoint note: %+v (present %v)", note, ok)
	}
	superseded := closeCheckpointObject(store.CloseCheckpointResult{
		Point: "8h", Key: "2026-01-06 8h", AlreadyClosed: true, SupersededBy: "2026-01-06 13h", ReportedSends: []int64{},
	}, time.UTC, tr)
	if note, ok := superseded.Object.Get("note"); !ok || !strings.Contains(note.Text, "2026-01-06 13h") {
		t.Errorf("superseded checkpoint note: %+v (present %v)", note, ok)
	}
}
