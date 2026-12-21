// `brief --about` (`cmd_brief` and `vue` of assistant/services_brief.py and services_propos.py, issue
// #583): where things stand with a client, a topic or a person, in one read, over the local store. The
// subject is the words after the flag; the local search runs hybrid when the embeddings stand and falls
// back to the exact words, with a warning, when they do not.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// briefAboutVerb answers `brief --about WORDS… [--space S]`.
func briefAboutVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	var space *int64
	if v.has("espace") {
		id, refusal, err := resolveRuleSpace(native, strings.TrimSpace(v.text("espace")))
		if refusal != nil {
			return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
		}
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		space = &id
	}
	settings := searchONNXSettings(native.conf)
	embedder, closer, _, initErr := openSearchEmbedderForQuery(ctx, native, settings)
	if closer != nil {
		defer func() { _ = closer() }()
	}
	result, err := native.db.BriefAbout(ctx, strings.Join(v.all("propos"), " "), store.AboutOptions{
		NowISO: nowISO(native), Location: native.rt.loc, Translator: native.rt.tr, SpaceID: space,
		Embedder: embedder, Model: settings.Model,
	})
	if errors.Is(err, store.ErrAboutNothingToSay) {
		reason := native.rt.tr.T("msg.services_vues.about_what") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	warnings := []string{}
	if result.SemanticOff {
		reason := searchSemanticReason(native, settings, store.SearchAnswer{SemanticReason: result.SemanticReason}, initErr)
		warnings = append(warnings, native.rt.tr.T("msg.services_recherche.lexical_only", //nolint:misspell // internal message key
			core.StringParam("raison", reason)))
	}
	if wantJSON {
		return succeed(native, internal, briefAboutValue(result, space == nil, native), warnings, wantJSON, stdout, stderr)
	}
	lines := briefAboutScreen(result, space == nil, native)
	warning := ""
	if len(warnings) > 0 {
		warning = warnings[0]
	}
	return writeScreenLines(native, lines, warning, stdout, stderr)
}

// briefAboutInstruction is the consigne of the answer: what was found, or that nothing says the subject.
func briefAboutInstruction(result store.AboutResult, wholeStore bool, native nativeRead) string {
	tr := native.rt.tr
	switch {
	case result.Found:
		return tr.M("msg.services_vues.about_found")
	case wholeStore:
		return tr.M("msg.services_vues.about_nothing", core.StringParam("sujet", result.Subject)) //nolint:misspell // internal message key and param name
	default:
		return tr.M("msg.services_vues.about_nothing_here", core.StringParam("sujet", result.Subject)) //nolint:misspell // internal message key and param name
	}
}
