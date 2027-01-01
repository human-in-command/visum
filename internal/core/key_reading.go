// A key reads only the mandates it sees (#797).

package core

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var citedMandate = regexp.MustCompile(`(?i)\b(mandate?|mandat) #(\d+)`)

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

func WithoutUnseenMandateNumbers(text string, sees func(int64) bool) string {
	return citedMandate.ReplaceAllStringFunc(text, func(cited string) string {
		match := citedMandate.FindStringSubmatch(cited)
		if id, err := strconv.ParseInt(match[2], 10, 64); err == nil && sees(id) {
			return cited
		}
		return match[1]
	})
}

func ApprovalKind(label string) string {
	kind, _, _ := strings.Cut(label, " ")
	switch kind = strings.TrimSuffix(kind, ":"); kind {
	case "thread", "fil":
		return ApprovalSourceBridge
	case "déclarée":
		return "declared"
	}
	return kind
}

func ApprovalKinds(text string, labels ...string) string {
	for _, label := range labels {
		if label != "" {
			text = strings.Replace(text, label, ApprovalKind(label), 1)
		}
	}
	return text
}

func ContextApprovalKind(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	value, err := decodeValue(raw)
	if err != nil || value.Kind != ValueObject {
		return nil
	}
	mode, _ := value.Object.Get("mode")
	if mode.Kind != ValueObject {
		return raw
	}
	mandate, _ := mode.Object.Get("mandat") //nolint:misspell // stored key shared with Python
	if mandate.Kind != ValueObject {
		return raw
	}
	approval, _ := mandate.Object.Get("parole") //nolint:misspell // stored key shared with Python
	if approval.Kind != ValueString {
		return raw
	}
	mandate.Object.Set("parole", StringValue(ApprovalKind(approval.Text))) //nolint:misspell // stored key shared with Python
	mode.Object.Set("mandat", mandate)                                     //nolint:misspell // stored key shared with Python
	value.Object.Set("mode", mode)
	out, err := PythonJSON(value)
	if err != nil {
		return nil
	}
	return json.RawMessage(out)
}

// A context that cannot be cut of the unseen mandates is never returned.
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
