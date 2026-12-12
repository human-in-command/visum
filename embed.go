// Package visum holds the declarative catalogues the two implementations of the CLI share (ADR 0002).
//
// A published code, message or fix is written once, in a file of the module: the Go code embeds that file with the
// standard `embed` package, and the Python code reads the same file as data. This package is data only: no layer
// reaches another one through it.
package visum

import _ "embed"

// ErrorsJSON is the error catalogue (`assistant/locales/errors.json`): the families with their exit code, and every
// code with its message and its fix. The core reads and validates it.
//
//go:embed assistant/locales/errors.json
var ErrorsJSON []byte
