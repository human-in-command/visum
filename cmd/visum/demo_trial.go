// A trial database records writes and sends nothing (#938), and never collects.
// Any other database is left exactly as it is.

package main

import (
	"context"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const simulatedKey = "simule" //nolint:misspell // internal key, translated at the boundary

// The sentence of a recorded trial write: marked here without its words, which succeed has the language for.
const (
	simulationNoteMark  = "note_simulation"
	simulationNoteShown = "note"
)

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

func trialDatabase(ctx context.Context, native nativeRead) (bool, error) {
	mark, _, err := native.db.Setting(ctx, demoMarkerKey)
	return mark == "1", err
}

func demoJournalKind(system, kind string) string {
	if system != demo.Name {
		return kind
	}
	return kind + demo.JournalSuffix
}

func demoSimulatedAnswer(system string, answer core.Value) core.Value {
	if system != demo.Name || answer.Kind != core.ValueObject {
		return answer
	}
	answer.Object = answer.Object.Clone()
	answer.Object.Set(simulatedKey, core.BoolValue(true))
	answer.Object.Set(simulationNoteMark, core.NullValue())
	return answer
}

func demoSimulatedFields(system string, fields []core.Field) []core.Field {
	if system != demo.Name {
		return fields
	}
	return append(fields, core.Field{Key: simulatedKey, Value: core.BoolValue(true)},
		core.Field{Key: simulationNoteMark, Value: core.NullValue()})
}

// None on a trial database: its seeded default would claim a collection that never runs.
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
