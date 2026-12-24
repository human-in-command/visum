// The `levels` block of `state` (visum#908): the levels chosen for the parts of the accounts, the rights the stored
// connection holds beyond them, and who holds each part back. Read from the configuration and the vault, without a
// call. Absent when no account chose a level.

package main

import (
	"context"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
)

// withLevelsBlock lays the levels block on the data of `state`, and warns when the rights are wider than the levels.
func withLevelsBlock(data core.Value, native nativeRead, warnings *[]string) core.Value {
	tr := native.rt.tr
	*warnings = append(*warnings, levelWarnings(native)...)
	if native.db.Reach() != nil {
		return data // the levels and rights are those of every account of the connector, beyond the reach
	}
	parts, err := core.ProviderParts(native.conf, m365.Name)
	if err != nil || !parts.Chosen() || data.Kind != core.ValueObject {
		return data // a level that cannot be read is told by the warnings above and refused by the writes
	}
	rights, _ := native.db.ConnectorRights(context.Background(), m365.Name, native.now, tr, native.rt.loc)
	locks, wider := m365.Locks(parts, rights.Scopes)
	items := core.NewOrderedObject()
	for _, part := range core.Parts {
		if parts.Level(part) == "" {
			continue
		}
		lock := core.NullValue() // the level holds nothing back
		if held, ok := locks[part]; ok {
			lock = core.StringValue(held)
		}
		items.Set(string(part), objectOf(
			fld("level", core.StringValue(string(parts.Level(part)))),
			fld("lock", lock),
		))
	}
	data.Object.Set("levels", objectOf(
		fld("connector", core.StringValue(m365.Name)),
		fld("parts", core.ObjectValue(items)),
		fld("rights_known", core.BoolValue(len(rights.Scopes) > 0)),
		fld("wider_rights", stringListValue(wider)),
		fld("note", core.StringValue(tr.T("msg.levels.state_note"))),
	))
	if len(wider) > 0 {
		*warnings = append(*warnings, tr.T("msg.levels.wider", core.StringParam("rights", strings.Join(wider, ", "))))
	}
	return data
}
