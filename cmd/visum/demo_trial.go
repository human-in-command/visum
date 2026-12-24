// What the commands answer on a trial database. Its writes: the demo write port records each one locally and sends
// nothing, so the answer says `simulated: true`, with a sentence that nothing left (#938), and the write journal line names the write as simulated. Its
// collection: a trial database never collects, so `state` answers no collection mode. Any other database is left
// exactly as it is.

package main

import (
	"context"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// simulatedKey is the internal key of the flag, translated to `simulated` at the boundary.
const simulatedKey = "simule" //nolint:misspell // internal key, translated at the boundary

// The sentence of a recorded trial write: marked here without its words, which succeed has the language for.
const (
	simulationNoteMark  = "note_simulation"
	simulationNoteShown = "note"
)

// withSimulationNote says in words what the mark of a recorded trial write stands for. Pure.
func withSimulationNote(data core.Value, tr *core.Translator) core.Value {
	if data.Kind != core.ValueObject {
		return data
	}
	if _, marked := data.Object.Get(simulationNoteMark); !marked {
		return data
	}
	key := "msg.demo.recorded_not_sent"
	if sent, ok := data.Object.Get("envoye"); ok && sent.Kind == core.ValueBool && !sent.Bool { //nolint:misspell // internal key
		key = "msg.demo.recorded_draft"
	}
	out := core.NewOrderedObject()
	for _, field := range data.Object.Fields() {
		if field.Key == simulationNoteMark {
			field = fld(simulationNoteShown, core.StringValue(tr.T(key)))
		}
		out.Set(field.Key, field.Value)
	}
	return core.ObjectValue(out)
}

// trialDatabase says the database is a trial one.
func trialDatabase(ctx context.Context, native nativeRead) (bool, error) {
	mark, _, err := native.db.Setting(ctx, demoMarkerKey)
	return mark == "1", err
}

// demoJournalKind is the kind of the journal line of a write: marked simulated on a trial database.
func demoJournalKind(system, kind string) string {
	if system != demo.Name {
		return kind
	}
	return kind + demo.JournalSuffix
}

// demoSimulatedAnswer adds `simulated: true` to the answer of a write a trial database recorded without sending it.
func demoSimulatedAnswer(system string, answer core.Value) core.Value {
	if system != demo.Name || answer.Kind != core.ValueObject {
		return answer
	}
	answer.Object = answer.Object.Clone()
	answer.Object.Set(simulatedKey, core.BoolValue(true))
	answer.Object.Set(simulationNoteMark, core.NullValue())
	return answer
}

// demoSimulatedFields adds `simulated: true` to the fields of an answer of a trial database.
func demoSimulatedFields(system string, fields []core.Field) []core.Field {
	if system != demo.Name {
		return fields
	}
	return append(fields, core.Field{Key: simulatedKey, Value: core.BoolValue(true)},
		core.Field{Key: simulationNoteMark, Value: core.NullValue()})
}

// demoCollectMode is the collection mode `state` shows: none on a trial database, whose seeded default would claim a
// real collection that never runs; the stored one otherwise.
func demoCollectMode(ctx context.Context, db *store.DB, stored *string) (*string, error) {
	trial, _, err := db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return nil, err
	}
	if trial == "1" {
		return nil, nil
	}
	return stored, nil
}
