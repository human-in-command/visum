// How a versioned line is found and compared: the condition of its key, and whether the current version already holds
// what a write gives.

package store

// versionKeyWhere builds the key condition of the current-version read.
func versionKeyWhere(key []Field) ([]string, []any, error) {
	where := make([]string, 0, len(key))
	args := make([]any, 0, len(key))
	for _, f := range key {
		if err := checkIdentifier(f.Name); err != nil {
			return nil, nil, err
		}
		where = append(where, f.Name+"=?")
		args = append(args, f.Value)
	}
	return where, args, nil
}

// versionUnchanged reports whether the current version already holds every given value.
func versionUnchanged(current map[string]any, values []Field) bool {
	for _, f := range values {
		if !sameValue(current[f.Name], f.Value) {
			return false
		}
	}
	return true
}
