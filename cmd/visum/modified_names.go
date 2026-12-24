// The output boundary renames object keys through names.json but not the strings of a list:
// without this naming the public answer would carry French column names.

package main

import "github.com/human-in-command/visum/internal/core"

func englishFieldNames(tr *core.Translator, names []string) core.Value {
	values := make([]core.Value, len(names))
	for i, name := range names {
		values[i] = core.StringValue(tr.Name(core.CategoryKeys, name))
	}
	return core.ListValue(values)
}
