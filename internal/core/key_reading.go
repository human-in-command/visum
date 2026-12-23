// What a key reads of the mandates of another (#797). Pure: sees says whether the caller sees a mandate, by its number.

package core

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
)

// The two ways a line written by the code cites a mandate, in English and in French.
var citedMandate = regexp.MustCompile(`(?i)\b(mandate?|mandat) #(\d+)`)

// CitedMandates are the numbers of the mandates the texts cite, each once.
func CitedMandates(texts ...string) []int64 {
	var out []int64
	for _, text := range texts {
		for _, match := range citedMandate.FindAllStringSubmatch(text, -1) {
			if id, err := strconv.ParseInt(match[2], 10, 64); err == nil && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// WithoutUnseenMandateNumbers takes out of a stored line the number of each mandate the caller does not see.
func WithoutUnseenMandateNumbers(text string, sees func(int64) bool) string {
	return citedMandate.ReplaceAllStringFunc(text, func(cited string) string {
		match := citedMandate.FindStringSubmatch(cited)
		if id, err := strconv.ParseInt(match[2], 10, 64); err == nil && sees(id) {
			return cited
		}
		return match[1]
	})
}

// SeenPreflightContext is the stored context of a pre-flight as the caller reads it. storedMode is the `mode` column,
// which names the mandate of the mode and the one that covers a commitment. A mandate of the mode the caller does not
// see goes with its rule; the explanation lines go as soon as they, or the stored mode, name an unseen one. A context
// with nothing to hide is returned as stored, and one that cannot be cut is not returned.
func SeenPreflightContext(raw json.RawMessage, storedMode string, sees func(int64) bool) json.RawMessage {
	var named struct {
		Mandate    *int64 `json:"mandat_id"`            //nolint:misspell // stored key shared with Python
		Commitment *int64 `json:"engagement_mandat_id"` //nolint:misspell // stored key shared with Python
	}
	if storedMode != "" && json.Unmarshal([]byte(storedMode), &named) != nil {
		return nil
	}
	unseen := func(id *int64) bool { return id != nil && !sees(*id) }
	hideMandate, hideLines := unseen(named.Mandate), unseen(named.Mandate) || unseen(named.Commitment)
	if len(raw) == 0 {
		return raw
	}
	value, err := decodeValue(raw)
	if err != nil || value.Kind != ValueObject {
		return nil
	}
	mode, present := value.Object.Get("mode")
	if !present || mode.Kind != ValueObject {
		return raw
	}
	if lines, ok := mode.Object.Get("explication"); ok { //nolint:misspell // stored key shared with Python
		for _, line := range lines.List {
			hideLines = hideLines || slices.ContainsFunc(CitedMandates(line.Text), func(id int64) bool { return !sees(id) })
		}
	}
	if !hideMandate && !hideLines {
		return raw
	}
	if hideMandate {
		mode.Object.Set("mandat", NullValue())     //nolint:misspell // stored key shared with Python
		mode.Object.Set("regle_mode", NullValue()) //nolint:misspell // stored key shared with Python
	}
	if hideLines {
		mode.Object.Set("explication", ListValue([]Value{})) //nolint:misspell // stored key shared with Python
	}
	value.Object.Set("mode", mode)
	out, err := PythonJSON(value)
	if err != nil {
		return nil
	}
	return json.RawMessage(out)
}
