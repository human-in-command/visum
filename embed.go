// Package visum holds the declarative catalogues of the CLI (ADR 0002).
//
// A published code, message or fix is written once, in a file of the module, and embedded with the standard `embed`
// package. This package is data only: no layer reaches another one through it.
package visum

import _ "embed"

// ErrorsJSON is the error catalogue (`locales/errors.json`): the families with their exit code, and every
// code with its message and its fix. The core reads and validates it.
//
//go:embed locales/errors.json
var ErrorsJSON []byte

// EnJSON is the English catalogue of user-facing messages (`locales/en.json`).
//
//go:embed locales/en.json
var EnJSON []byte

// FrJSON is the French catalogue of user-facing messages (`locales/fr.json`).
//
//go:embed locales/fr.json
var FrJSON []byte

// AlertsJSON is the alert catalogue (`locales/alerts.json`): every alert of a pre-flight, with its public code, severity
// and meaning. The core reads and validates it.
//
//go:embed locales/alerts.json
var AlertsJSON []byte

// NamesJSON is the catalogue of names (`locales/names.json`): the names a message can carry, per language.
//
//go:embed locales/names.json
var NamesJSON []byte
