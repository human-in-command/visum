package m365

import (
	"encoding/json"
	"testing"
)

func TestOrderedMapOperationsAndJSON(t *testing.T) {
	var m orderedMap[int]
	if _, ok := m.get("missing"); ok {
		t.Fatal("expected missing key on zero map")
	}
	empty, err := m.MarshalJSON()
	if err != nil || string(empty) != "{}" {
		t.Fatalf("empty marshal: (%q, %v)", empty, err)
	}

	m.set("b", 1)
	m.set("a", 2)
	m.set("b", 10)
	if len(m.refs) != 2 || m.refs[0] != "b" || m.refs[1] != "a" {
		t.Fatalf("unexpected order after update: %v", m.refs)
	}
	if v, ok := m.get("b"); !ok || v != 10 {
		t.Fatalf("get b: (%d, %v)", v, ok)
	}

	copied := m.clone()
	copied.set("c", 3)
	if _, ok := m.get("c"); ok {
		t.Fatal("clone mutation leaked into original")
	}

	raw, err := m.MarshalJSON()
	if err != nil || string(raw) != `{"b":10,"a":2}` {
		t.Fatalf("ordered marshal: (%q, %v)", raw, err)
	}

	m.remove("missing")
	if len(m.refs) != 2 {
		t.Fatalf("remove missing changed length: %v", m.refs)
	}
	m.remove("b")
	if len(m.refs) != 1 || m.refs[0] != "a" {
		t.Fatalf("remove b: %v", m.refs)
	}

	var decoded orderedMap[int]
	if err := json.Unmarshal([]byte(`{"z":1,"bad":"skip","y":2}`), &decoded); err != nil {
		t.Fatalf("unmarshal skipping malformed entry: %v", err)
	}
	if len(decoded.refs) != 2 || decoded.refs[0] != "z" || decoded.refs[1] != "y" {
		t.Fatalf("decoded order: %v", decoded.refs)
	}
	if err := decoded.UnmarshalJSON([]byte(`null`)); err == nil {
		t.Fatal("expected error for null input")
	}
	if err := decoded.UnmarshalJSON([]byte(`[1,2]`)); err == nil {
		t.Fatal("expected error for array input")
	}
}

func TestOptionalHelper(t *testing.T) {
	if optional("") != nil {
		t.Fatal("expected nil for empty string")
	}
	got := optional("value")
	if got == nil || *got != "value" {
		t.Fatalf("expected pointer to value, got %v", got)
	}
}

func TestJunkMailJSON(t *testing.T) {
	item := junkMail{internetID: "<one@example.test>", receivedAt: "2026-12-29T10:00:00Z"}
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal junkMail: %v", err)
	}
	var decoded junkMail
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal junkMail: %v", err)
	}
	if decoded != item {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", decoded, item)
	}

	emptyTimeRaw, err := json.Marshal(junkMail{internetID: "<two@example.test>"})
	if err != nil || string(emptyTimeRaw) != `["\u003ctwo@example.test\u003e",null]` {
		t.Fatalf("empty receivedAt marshal: (%s, %v)", emptyTimeRaw, err)
	}
	if err := json.Unmarshal([]byte(`["only-one"]`), &decoded); err == nil {
		t.Fatal("expected error for short array")
	}
	if err := json.Unmarshal([]byte(`["","2026-12-29T10:00:00Z"]`), &decoded); err == nil {
		t.Fatal("expected error for empty internetID")
	}
	if err := json.Unmarshal([]byte(`{"internetID":"x"}`), &decoded); err == nil {
		t.Fatal("expected error for non-array JSON")
	}
}

func TestJunkMemoryHelpers(t *testing.T) {
	mem := &junkMemory{}
	mem.remember(graphMail{ID: "", InternetMessageID: "<skip@example.test>"})
	mem.remember(graphMail{ID: "item-skip", InternetMessageID: ""})
	if len(mem.refs) != 0 {
		t.Fatalf("expected incomplete mails to be skipped, got %v", mem.refs)
	}

	folders := &mailFolders{junk: []string{"junk-1"}}
	mem.add([]graphMail{
		{ID: "item-old", InternetMessageID: "<old@example.test>", ReceivedAt: "2026-12-01T00:00:00Z", FolderID: "junk-1"},
		{ID: "item-inbox", InternetMessageID: "<inbox@example.test>", ReceivedAt: "2026-12-29T00:00:00Z", FolderID: "inbox"},
		{ID: "item-new", InternetMessageID: "<new@example.test>", ReceivedAt: "2026-12-28T00:00:00Z", FolderID: "junk-1"},
		{ID: "item-mid", InternetMessageID: "<mid@example.test>", ReceivedAt: "2026-12-15T00:00:00Z", FolderID: "junk-1"},
	}, folders)
	if len(mem.refs) != 3 {
		t.Fatalf("expected 3 junk mails, got %v", mem.refs)
	}

	if same := mem.bounded(5); same != mem {
		t.Fatal("expected bounded within limit to return same receiver")
	}
	trimmed := mem.bounded(2)
	if len(trimmed.refs) != 2 || trimmed.refs[0] != "item-new" || trimmed.refs[1] != "item-mid" {
		t.Fatalf("bounded(2) kept %v, want [item-new item-mid]", trimmed.refs)
	}
}
