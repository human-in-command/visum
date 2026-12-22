// What the commands answer on a trial database. Its writes: the demo write port records each one locally and sends
// nothing, so the answer says `simulated: true` and the write journal line names the write as simulated. Its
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
	return answer
}

// demoSimulatedFields adds `simulated: true` to the fields of an answer of a trial database.
func demoSimulatedFields(system string, fields []core.Field) []core.Field {
	if system != demo.Name {
		return fields
	}
	return append(fields, core.Field{Key: simulatedKey, Value: core.BoolValue(true)})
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
