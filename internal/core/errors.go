// The error catalogue (`locales/errors.json`): a published code, its message and its fix are written once (ADR 0002). The
// file is data of the root package: the core depends on no layer to reach it.

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/human-in-command/visum"
)

// The exit codes of the CLI contract, one for each family of the catalogue. A call that crashes (a bug) exits `1`
// with no envelope: it belongs to no family.
const (
	ExitSuccess   = 0
	ExitUsage     = 2
	ExitGuardrail = 3
	ExitExternal  = 4
	ExitNotFound  = 5
	ExitConflict  = 6
	ExitAuth      = 7
	ExitRateLimit = 8
)

const (
	// schemaVersion is the one schema of `errors.json` this code reads. Another version is refused, never guessed.
	schemaVersion = 1
	// subcodeSeparator separates a code from its subcode (`code:subcode`).
	subcodeSeparator = ":"
)

// namePattern is the shape of every name of the catalogue (a family, a code, its internal name): lower-case words
// joined by underscores. No name can hold the `:` of a subcode.
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Family is one family of codes: the exit code it gives to a failed call, and what that exit means.
type Family struct {
	Name     string `json:"name"`     // public: the `family` of the envelope
	Internal string `json:"internal"` // the name the Python implementation knows the family by
	Exit     int    `json:"exit"`
	Meaning  string `json:"meaning"`
}

// Code is one entry of the catalogue: what the code means, and what to do next.
type Code struct {
	Internal string `json:"internal"` // the name the Python implementation emits
	Public   string `json:"code"`     // `error.code`: public and stable, a published code is never renamed
	Family   string `json:"family"`   // the public name of its family
	Message  string `json:"message"`  // what the code means; what happened in the call is in `reason`
	Fix      string `json:"fix"`      // what to do next; "" when there is nothing to do but read `reason`
}

// Catalogue is the error catalogue as `errors.json` declares it: the families and the codes, in the order of the
// file. Only LoadCatalogue builds a valid one.
type Catalogue struct {
	SchemaVersion int      `json:"schema_version"`
	Families      []Family `json:"families"`
	Codes         []Code   `json:"codes"`
}

// LoadCatalogue reads the error catalogue and validates it. The file is shared with the Python implementation, and a
// binary built with a file that breaks one of these rules must not start. Pure.
func LoadCatalogue(data []byte) (*Catalogue, error) {
	c := new(Catalogue)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a key the schema does not declare is a mistake, never a setting to ignore
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("error catalogue: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("error catalogue: data after the end of the document")
	}
	if c.SchemaVersion != schemaVersion {
		return nil, fmt.Errorf("error catalogue: schema version %d, %d expected", c.SchemaVersion, schemaVersion)
	}
	if len(c.Families) == 0 || len(c.Codes) == 0 {
		return nil, errors.New("error catalogue: no family or no code")
	}
	familyNames, familyInternals, exits := map[string]bool{}, map[string]bool{}, map[int]string{}
	for _, f := range c.Families {
		switch {
		case !namePattern.MatchString(f.Name) || !namePattern.MatchString(f.Internal) || strings.TrimSpace(f.Meaning) == "":
			return nil, fmt.Errorf("error catalogue: family %q is not declared in full", f.Name)
		case familyNames[f.Name] || familyInternals[f.Internal]:
			return nil, fmt.Errorf("error catalogue: family %q is declared twice", f.Name)
		case f.Exit < ExitUsage || f.Exit > ExitRateLimit:
			return nil, fmt.Errorf("error catalogue: family %q exits %d", f.Name, f.Exit)
		}
		if other, taken := exits[f.Exit]; taken {
			return nil, fmt.Errorf("error catalogue: family %q exits %d, the exit of %q", f.Name, f.Exit, other)
		}
		familyNames[f.Name], familyInternals[f.Internal], exits[f.Exit] = true, true, f.Name
	}
	publics, internals := map[string]bool{}, map[string]bool{}
	for _, e := range c.Codes {
		switch {
		case !namePattern.MatchString(e.Public) || !namePattern.MatchString(e.Internal) || strings.TrimSpace(e.Message) == "":
			return nil, fmt.Errorf("error catalogue: code %q is not declared in full", e.Public)
		case !familyNames[e.Family]:
			return nil, fmt.Errorf("error catalogue: code %q has no family %q", e.Public, e.Family)
		case publics[e.Public]:
			return nil, fmt.Errorf("error catalogue: code %q is declared twice", e.Public)
		case internals[e.Internal]:
			return nil, fmt.Errorf("error catalogue: internal name %q is declared twice", e.Internal)
		}
		publics[e.Public], internals[e.Internal] = true, true
	}
	for _, e := range c.Codes {
		// One name, one meaning (ADR 0001): `a` renamed to `b` while `b` is also the internal name of another entry
		// would make two codes answer to one name.
		if e.Public != e.Internal && internals[e.Public] {
			return nil, fmt.Errorf("error catalogue: %q is a code and the internal name of another", e.Public)
		}
	}
	if !publics["usage"] {
		// An unknown code is answered as `usage`: its message and its fix are the fallback of every failure.
		return nil, fmt.Errorf("error catalogue: no code %q to answer an unknown code", "usage")
	}
	return c, nil
}

// mustLoadCatalogue gives the catalogue or none at all: the file is part of the build, and the tests are the place
// where it is refused.
func mustLoadCatalogue(data []byte) *Catalogue {
	c, err := LoadCatalogue(data)
	if err != nil {
		panic(err)
	}
	return c
}

// catalogue is the shared catalogue, read once from the file the root package embeds.
var catalogue = mustLoadCatalogue(visum.ErrorsJSON)

// ErrorCatalogue is a copy of the shared catalogue, in the order of the file, for a page that lists it (`visum help
// errors`): what it shows is what a failed call answers.
func ErrorCatalogue() Catalogue {
	return Catalogue{
		SchemaVersion: catalogue.SchemaVersion,
		Families:      append([]Family(nil), catalogue.Families...),
		Codes:         append([]Code(nil), catalogue.Codes...),
	}
}

// Lookup returns the entry of the catalogue that a name designates, by its public code or by its internal name. The
// name is the base code: split a `code:subcode` with SplitCode first.
func Lookup(name string) (Code, bool) {
	for _, e := range catalogue.Codes {
		if e.Public == name || e.Internal == name {
			return e, true
		}
	}
	return Code{}, false
}

// familyNamed is the family of its public name.
func familyNamed(name string) (Family, bool) {
	for _, f := range catalogue.Families {
		if f.Name == name {
			return f, true
		}
	}
	return Family{}, false
}

// PublicCode is the public code of a name of the catalogue, public or internal. A name the catalogue does not know
// is left as written.
func PublicCode(name string) string {
	base, subcode, hasSubcode := strings.Cut(name, subcodeSeparator)
	e, ok := Lookup(base)
	if !ok {
		return name
	}
	if !hasSubcode {
		return e.Public
	}
	return e.Public + subcodeSeparator + publicSubcode(e.Internal, subcode)
}

// publicSubcode is the public form of the subcode of a code: a blocking pre-flight alert is subcoded by its alert, which
// the catalogue of the alerts names in public. Any other subcode is left as written.
func publicSubcode(internalBase, subcode string) string {
	if internalBase == codeBlockingAlertSubcoded {
		return PublicAlertCode(subcode)
	}
	return subcode
}

// SplitCode splits a code from its subcode at the first `:`; the subcode is "" when the code has none. An empty code
// is `usage`, as in the Python implementation.
func SplitCode(code string) (base, subcode string) {
	if code == "" {
		return "usage", ""
	}
	base, subcode, _ = strings.Cut(code, subcodeSeparator)
	return base, subcode
}

// answer is the entry and the family a base code names. A code the catalogue does not know keeps its name and is
// answered as `usage`: the Python implementation does the same, and its test forbids emitting such a code.
func answer(base string) (Code, Family) {
	e, known := Lookup(base)
	if !known {
		e, _ = Lookup("usage")
		e = Code{Public: base, Family: e.Family, Message: e.Message, Fix: e.Fix}
	}
	f, ok := familyNamed(e.Family)
	if !ok {
		f = Family{Name: "usage", Exit: ExitUsage} // cannot happen: LoadCatalogue refuses a code without its family
	}
	return e, f
}

// ExitCode is the exit code of the CLI for a code, subcode comprised. A code the catalogue does not know exits as
// `usage`.
func ExitCode(code string) int {
	base, _ := SplitCode(code)
	_, f := answer(base)
	return f.Exit
}

// ErrorBlock is the `error` object of the envelope of a failed call (keys and code public, English). The fields are
// declared in the order the Python implementation prints them. `fix` is never omitted: it is `null` when there is
// nothing to do but read `reason`. `subcode` and `retry_after` come only when known. A number is printed the Go way
// (`12`, where Python prints `12.0`): the JSON value is the same.
type ErrorBlock struct {
	Code       string   `json:"code"`
	Exit       int      `json:"exit"`
	Family     string   `json:"family"`
	Message    string   `json:"message"`
	Reason     string   `json:"reason"`
	Fix        *string  `json:"fix"`
	Subcode    string   `json:"subcode,omitempty"`
	RetryAfter *float64 `json:"retry_after,omitempty"`
}

// NewErrorBlock is the `error` object of the envelope of a failed call. `retryAfter` is the number of seconds to
// wait when the external system said so; `fix` replaces the remedy of the catalogue when the call carries one, and
// an empty one erases it.
func NewErrorBlock(code, reason string, retryAfter *float64, fix *string) ErrorBlock {
	base, subcode := SplitCode(code)
	e, f := answer(base)
	subcode = publicSubcode(e.Internal, subcode)
	remedy := e.Fix
	if fix != nil {
		remedy = *fix
	}
	block := ErrorBlock{Code: e.Public, Exit: f.Exit, Family: f.Name, Message: e.Message, Reason: reason}
	if remedy != "" {
		block.Fix = &remedy
	}
	if subcode != "" {
		block.Subcode = subcode
	}
	block.RetryAfter = retryAfter
	return block
}

// Failure is an error of the application: the `error` object of its envelope and its exit code come from the
// catalogue.
type Failure interface {
	error
	Block() ErrorBlock
	Exit() int
}

// AppError is a failed call that is no refusal: an invalid call, an unknown reference, a failed external system...
// `Code` is a code of the catalogue, public or internal; empty means `usage`.
type AppError struct {
	Code       string
	Reason     string   // what happened in this call
	RetryAfter *float64 // seconds to wait, when the external system said so
	Fix        string   // a remedy specific to this call; empty keeps the catalogue's
}

func (e *AppError) Error() string { return e.Reason }

// Block is the `error` object of the envelope of this failure.
func (e *AppError) Block() ErrorBlock {
	var fix *string
	if e.Fix != "" {
		fix = &e.Fix
	}
	return NewErrorBlock(e.code(), e.Reason, e.RetryAfter, fix)
}

// Exit is the exit code of the CLI for this failure.
func (e *AppError) Exit() int { return ExitCode(e.code()) }

// code is the code of the failure: its own, or the one its reason tells when it says no better than `usage`.
func (e *AppError) code() string {
	if e.Code == "" || e.Code == "usage" {
		if code := storageCode(e.Reason); code != "" {
			return code
		}
	}
	return e.Code
}

// Refusal is one guardrail that refused the action. The envelope keeps every refusal with the public code: the
// first one as `refusal`, all of them in `refusals`.
type Refusal struct {
	Code   string // a code of the catalogue, public or internal
	Reason string // what happened in this call
	Rule   string // the rule that decided; "" when the refusal names none

	// Fix is the remedy of this call when the guardrail gives one: it is read in `error.fix` when this is the
	// first refusal. The refusals of the envelope never carry it.
	Fix *string

	// Excerpt and Position say where in the text the guardrail found its defect (the content check); both are kept in
	// the envelope after the rule, and only then.
	Excerpt  *string
	Position *int

	// RuleFirst and Messages are the shape some guardrails give their refusal in Python: the rule before the reason, and
	// the references of the messages the refusal speaks of (nil: none).
	RuleFirst bool
	Messages  []string

	// QualificationRequired carries the structured qualification block attached to a hot-qualification refusal
	// (`qualification_requise`, nil for every other refusal).
	QualificationRequired *Value

	// Details are the fields some refusals carry after the rule: what differs, in a mail read again.
	Details []Field
}

// MarshalJSON is the refusal as the envelope keeps it: the public code, and a null `rule` when the refusal names
// none.
func (r Refusal) MarshalJSON() ([]byte, error) {
	var rule *string
	if r.Rule != "" {
		rule = &r.Rule
	}
	return json.Marshal(publicRefusal{Code: PublicCode(r.Code), Reason: r.Reason, Rule: rule, Excerpt: r.Excerpt, Position: r.Position})
}

// publicRefusal is the shape of a refusal in the envelope.
type publicRefusal struct {
	Code   string  `json:"code"`
	Reason string  `json:"reason"`
	Rule   *string `json:"rule"`

	Excerpt  *string `json:"excerpt,omitempty"`
	Position *int    `json:"position,omitempty"`
}

// RefusalsError is the refusal of one or more guardrails: the first refusal gives the `error` object of the envelope
// and the exit code, as in the Python implementation. Every refusal is kept.
type RefusalsError struct {
	Refusals []Refusal
}

// NewRefusals is the refusal of one or more guardrails.
func NewRefusals(refusals ...Refusal) *RefusalsError {
	return &RefusalsError{Refusals: refusals}
}

func (e *RefusalsError) Error() string { return e.first().Reason }

// Block is the `error` object of the envelope of this failure.
func (e *RefusalsError) Block() ErrorBlock {
	first := e.first()
	return NewErrorBlock(first.Code, first.Reason, nil, first.Fix)
}

// Exit is the exit code of the CLI for this failure.
func (e *RefusalsError) Exit() int { return ExitCode(e.first().Code) }

// first is the refusal that decides. Without any (which no guardrail should raise), the failure is answered as
// `usage`, under an empty reason.
func (e *RefusalsError) first() Refusal {
	if len(e.Refusals) == 0 {
		return Refusal{}
	}
	return e.Refusals[0]
}

var (
	_ Failure = (*AppError)(nil)
	_ Failure = (*RefusalsError)(nil)
)
