// Package visum holds the declarative catalogues: data only, no layer reaches another through it (ADR 0002).
package visum

import _ "embed"

//go:embed locales/errors.json
var ErrorsJSON []byte

//go:embed locales/en.json
var EnJSON []byte

//go:embed locales/fr.json
var FrJSON []byte

//go:embed locales/alerts.json
var AlertsJSON []byte

//go:embed locales/names.json
var NamesJSON []byte
