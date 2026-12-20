package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fixtureSecret is a synthetic secret value: its only job is to prove that no rendering of a SecretMap (or of a
// value that contains one) ever prints it.
const fixtureSecret = "fixture-secret-value-never-printed"

const fixtureTenant = "fixture-tenant-value-never-printed"

func TestSecretMapRedactsEveryRendering(t *testing.T) {
	m := NewSecretMap(map[string]string{
		"api_key":   fixtureSecret,
		"tenant_id": fixtureTenant,
	})

	rendered := []string{
		fmt.Sprintf("val=%s", m),
		fmt.Sprintf("%v", m),
		fmt.Sprintf("%#v", m),
		fmt.Sprintf("ptr=%s", &m),
		fmt.Sprintf("%#v", &m),
		fmt.Sprintf("%v", []SecretMap{m}),
		fmt.Errorf("secrets: %v", m).Error(),
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal a secret map: %v", err)
	}
	rendered = append(rendered, string(encoded))
	indented, err := json.MarshalIndent(map[string]SecretMap{"secrets": m}, "", " ")
	if err != nil {
		t.Fatalf("marshal a wrapped secret map: %v", err)
	}
	rendered = append(rendered, string(indented))

	for _, out := range rendered {
		if strings.Contains(out, fixtureSecret) || strings.Contains(out, fixtureTenant) {
			t.Errorf("a rendering leaks a secret value: %s", out)
		}
		if !strings.Contains(out, redactedValue) {
			t.Errorf("a rendering does not redact: %s", out)
		}
	}

	// Names are not secrets: they are shown, sorted, and the values stay readable through Get at the point of use.
	if got, want := m.Names(), []string{"api_key", "tenant_id"}; !reflect.DeepEqual(got, want) {
		t.Errorf("names: got %v, want %v", got, want)
	}
	if value, ok := m.Get("api_key"); !ok || value != fixtureSecret {
		t.Errorf("get api_key: got %q, %t", value, ok)
	}
	if _, ok := m.Get("missing"); ok {
		t.Error("get a missing name answers true")
	}
	if m.Len() != 2 {
		t.Errorf("len: got %d, want 2", m.Len())
	}
}

func TestSecretMapCopiesAndClones(t *testing.T) {
	source := map[string]string{"api_key": fixtureSecret}
	m := NewSecretMap(source)
	source["api_key"] = "changed-after-construction"
	source["extra"] = "changed-after-construction"
	if value, _ := m.Get("api_key"); value != fixtureSecret {
		t.Error("changing the source map changes the SecretMap")
	}
	if m.Len() != 1 {
		t.Errorf("len after source change: got %d, want 1", m.Len())
	}

	clone := m.Clone()
	clone.Set("api_key", "replacement-value")
	if value, _ := m.Get("api_key"); value != fixtureSecret {
		t.Error("changing a clone changes the original")
	}
	if value, _ := clone.Get("api_key"); value != "replacement-value" {
		t.Error("changing a clone does not change the clone")
	}
}

func TestSecretMapZeroValueHoldsNothing(t *testing.T) {
	var m SecretMap
	if m.Len() != 0 || len(m.Names()) != 0 {
		t.Errorf("zero value: len %d, names %v", m.Len(), m.Names())
	}
	if _, ok := m.Get("api_key"); ok {
		t.Error("zero value answers a secret")
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal the zero value: %v", err)
	}
	if string(encoded) != "{}" {
		t.Errorf("zero value marshals as %s, want {}", encoded)
	}
	m.Set("api_key", fixtureSecret) // a zero value cannot be filled; it stays empty rather than half-full
	if m.Len() != 0 {
		t.Error("setting a zero SecretMap fills it")
	}
}

func TestWriteAuthorizationSealed(t *testing.T) {
	zero := WriteAuthorization{}
	if zero.Valid() {
		t.Error("the zero value is a valid authorization")
	}
	if zero.Subject() != "" || zero.PreflightID() != "" {
		t.Errorf("zero value names a subject or a pre-flight: %q, %q", zero.Subject(), zero.PreflightID())
	}

	write := AuthorizedWrite{Subject: "owner@example.com", Action: PreflightActionMessage, TargetRef: "chat-1"}
	issued := issueWriteAuthorization("PF-1", write)
	if !issued.Valid() {
		t.Fatal("an authorization the core issued is invalid")
	}
	if issued.Subject() != "owner@example.com" || issued.PreflightID() != "PF-1" {
		t.Errorf("issued: got %q, %q", issued.Subject(), issued.PreflightID())
	}
	if issued.Action() != PreflightActionMessage || issued.TargetRef() != "chat-1" {
		t.Errorf("issued: got action %q, target %q", issued.Action(), issued.TargetRef())
	}
	if out := issued.String(); strings.Contains(out, string(writeAuthorizationSealValue)) {
		t.Errorf("the string form prints the seal: %s", out)
	}

	trimmed := issueWriteAuthorization("  PF-1  ", AuthorizedWrite{
		Subject: "  owner@example.com  ", Action: " message ", TargetRef: " chat-1 "})
	if !trimmed.Valid() || trimmed.Subject() != "owner@example.com" || trimmed.PreflightID() != "PF-1" {
		t.Errorf("issue does not trim its facts: %q, %q, valid %t", trimmed.Subject(), trimmed.PreflightID(), trimmed.Valid())
	}

	// A wrong seal is invalid even with both facts present: the seal is what the core checks, not the facts.
	forged := issued
	forged.seal = "forged-seal"
	if forged.Valid() {
		t.Error("a forged seal validates")
	}
	for _, unsealed := range []WriteAuthorization{
		issueWriteAuthorization("", write),
		issueWriteAuthorization("   ", write),
		issueWriteAuthorization("PF-1", AuthorizedWrite{Action: write.Action, TargetRef: write.TargetRef}),
		issueWriteAuthorization("PF-1", AuthorizedWrite{Subject: write.Subject, TargetRef: write.TargetRef}),
		issueWriteAuthorization("PF-1", AuthorizedWrite{Subject: write.Subject, Action: write.Action}),
		issueWriteAuthorization("PF-1", AuthorizedWrite{Subject: "   ", Action: write.Action, TargetRef: write.TargetRef}),
	} {
		if unsealed.Valid() {
			t.Error("issue seals an authorization with a missing fact")
		}
	}

	// No field is exported: another package has no way to assemble a sealed value (or to fake its facts).
	typ := reflect.TypeOf(WriteAuthorization{})
	for i := 0; i < typ.NumField(); i++ {
		if typ.Field(i).IsExported() {
			t.Errorf("field %s is exported: the seal can be forged from outside the core", typ.Field(i).Name)
		}
	}
}

type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

func TestClockPortReturnsTheInjectedTime(t *testing.T) {
	at := time.Date(2026, time.December, 14, 8, 30, 0, 0, time.UTC)
	var clock Clock = fakeClock{now: at}
	if !clock.Now().Equal(at) {
		t.Errorf("now: got %v, want %v", clock.Now(), at)
	}
}
