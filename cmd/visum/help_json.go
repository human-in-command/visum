// The samples are built by the envelope functions every command answers through, so the page shows the shape the
// code writes.
package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	jsonSampleNow  = time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	jsonSampleZone = time.FixedZone("", 3600)
)

func jsonHelpSamples(tr *core.Translator) (success, refusal, failure string) {
	data := core.ObjectValue(core.NewOrderedObject(core.Field{Key: "total", Value: core.IntValue(3)}))
	success = jsonSample(core.SuccessEnvelope("to-handle", data, []string{}, jsonSampleNow, jsonSampleZone, tr))
	refused := core.NewRefusals(core.Refusal{Code: core.CodeProposalMissing, Reason: tr.T("regles.proposition_absente"),
		Rule: tr.T("regles.matrice_defaut")})
	refusal = jsonSample(core.FailureEnvelope("send", refused, jsonSampleNow, jsonSampleZone, tr))
	missing := &core.AppError{Code: "message_not_found",
		Reason: tr.T("msg.services_envoi.message_not_found", core.IntParam("id", 9999))}
	failure = jsonSample(core.FailureEnvelope("message show", missing, jsonSampleNow, jsonSampleZone, tr))
	return success, refusal, failure
}

func jsonSample(envelope core.OrderedObject) string {
	text, err := core.EncodeJSON(core.ObjectValue(envelope), true)
	if err != nil {
		return err.Error()
	}
	return text
}

const jsonHelpRules = 6

func renderJSONHelp(tr *core.Translator) string {
	success, refusal, failure := jsonHelpSamples(tr)
	var b strings.Builder
	b.WriteString(helpFill(tr, helpRaw(tr, "help.json.title")) + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.json.intro"))
	for _, sample := range []struct{ key, text string }{
		{"help.json.success", success}, {"help.json.refusal", refusal}, {"help.json.failure", failure},
	} {
		b.WriteString("\n")
		helpParagraph(&b, tr, "", helpRaw(tr, sample.key))
		b.WriteString("\n")
		helpCode(&b, "  ", strings.Split(sample.text, "\n")...)
	}
	b.WriteString("\n" + helpRaw(tr, "help.json.rules_title") + "\n\n")
	for i := 1; i <= jsonHelpRules; i++ {
		helpParagraph(&b, tr, "  ", "- "+helpRaw(tr, "help.json.rule."+strconv.Itoa(i)))
	}
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.json.more"))
	return b.String()
}
