// The English names of the fields a `modified` list reports. The output boundary renames object keys through
// names.json but not the strings of a list, so the stored column names are named here, one by one, through the
// same table; without this list the public answer would carry French column names.

package main

import "github.com/human-in-command/visum/internal/core"

// englishFieldNames is the list of the changed fields, each under its public English name (`names.json`, keys).
func englishFieldNames(tr *core.Translator, names []string) core.Value {
	values := make([]core.Value, len(names))
	for i, name := range names {
		values[i] = core.StringValue(tr.Name(core.CategoryKeys, name))
	}
	return core.ListValue(values)
}
