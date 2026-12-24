// The `exchanges` command: the last exchanges with a person across every channel, or one whole conversation (#911).
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// exchangesLeaf is the bare `exchanges`.
func exchangesLeaf() verbDecl {
	return verbDecl{
		internal: "echanges", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--person", dest: "personne", kind: optText, help: "arg.personne"}, //nolint:misspell // internal dest name
			{flag: "--conversation", dest: "discussion", kind: optText, help: "arg.echanges.conversation"},
			{flag: "--n", dest: "n", kind: optInt, help: "arg.echanges.n"},
			{flag: "--since", dest: "depuis", kind: optText, help: "arg.echanges.depuis"},                                               //nolint:misspell // internal dest name
			{flag: "--channel", dest: "canal", kind: optText, help: "arg.echanges.canal"},                                               //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
		}},
		native: exchangesVerb,
	}
}

// exchangesVerb answers `exchanges` natively.
func exchangesVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	opts := store.ExchangeOptions{
		PersonRef:  strings.TrimSpace(v.text("personne")), //nolint:misspell // internal dest name
		N:          v.limitPtr("n"),
		Since:      textOptPtr(v, "depuis"),    //nolint:misspell // internal dest name
		ChannelRef: textOptPtr(v, "canal"),     //nolint:misspell // internal dest name
		Space:      textOptPtr(v, "espace"),    //nolint:misspell // internal dest name
		Category:   textOptPtr(v, "categorie"), //nolint:misspell // internal dest name
		Account:    textOptPtr(v, "compte"),    //nolint:misspell // internal dest name
		Tool:       textOptPtr(v, "outil"),     //nolint:misspell // internal dest name
		Location:   native.rt.loc,
		Now:        nowISO(native),
	}
	switch {
	case v.has("discussion") == v.has("personne"): //nolint:misspell // internal dest names
		return failUsage(native, internal, native.rt.tr.T("msg.services_echanges.one_target"), //nolint:misspell // internal message key
			wantJSON, stdout, stderr)
	case v.has("discussion"):
		return conversationExchanges(native, v, internal, opts, wantJSON, stdout, stderr)
	}
	result, err := native.db.Exchanges(context.Background(), opts)
	if err != nil {
		return exchangesFailure(native, internal, opts.PersonRef, channelRefOf(opts), err, wantJSON, stdout, stderr)
	}
	var warnings []string
	if result.ResolutionNote != "" {
		warnings = append(warnings, personResolvedWarning(native, opts.PersonRef,
			result.Person.ID, result.Person.Name, result.Person.Slug))
	}
	coverage, err := native.db.CollectionCoverage(context.Background(), coverageFiltersOf(v), opts.Since, nowISO(native), native.rt.loc, native.rt.tr)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if coverage != nil {
		warnings = append(warnings, coverage.Warning)
	}
	warnings = append(warnings, exchangesCutWarnings(native, result)...)
	return succeed(native, internal, exchangesValue(result, native, coverage), warnings, wantJSON, stdout, stderr)
}

// conversationExchanges answers `exchanges --conversation`: a conversation out of reach, sealed or absent gets the
// same refusal.
func conversationExchanges(native nativeRead, v *leafValues, internal string, opts store.ExchangeOptions,
	wantJSON bool, stdout, stderr io.Writer) int {
	ref := strings.TrimSpace(v.text("discussion"))
	for _, other := range []string{"canal", "espace", "categorie", "compte", "outil"} { //nolint:misspell // internal dest names
		if v.has(other) {
			return failUsage(native, internal, native.rt.tr.T("msg.services_echanges.one_target"), //nolint:misspell // internal message key
				wantJSON, stdout, stderr)
		}
	}
	id, refusal, err := resolveRuleChannel(native, ref)
	if refusal != nil {
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	result, err := native.db.ConversationExchanges(context.Background(), id, opts)
	if errors.Is(err, store.ErrChannelNotFound) {
		unknown := entityRefusal(native, "msg.services_regles.kind_channel", ref, nil)
		return failCode(native, internal, unknown.code, unknown.reason, wantJSON, stdout, stderr)
	}
	if err != nil {
		return exchangesFailure(native, internal, ref, "", err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, exchangesValue(result, native, nil), exchangesCutWarnings(native, result),
		wantJSON, stdout, stderr)
}

// exchangesCutWarnings says when older exchanges were left out, and how to read them all.
func exchangesCutWarnings(native nativeRead, result store.ExchangesResult) []string {
	if result.TotalFound <= result.Returned {
		return nil
	}
	return []string{native.rt.tr.T("msg.services_echanges.cut", core.IntParam("n", int64(result.Returned)), //nolint:misspell // internal message key
		core.IntParam("total", int64(result.TotalFound)))}
}

// coverageFiltersOf is the space, category, account and tool cuts of a bare command.
func coverageFiltersOf(v *leafValues) store.CoverageFilters {
	return store.CoverageFilters{
		Space: textOptPtr(v, "espace"), Category: textOptPtr(v, "categorie"), //nolint:misspell // internal dest names
		Account: textOptPtr(v, "compte"), Tool: textOptPtr(v, "outil"), //nolint:misspell // internal dest names
	}
}

// channelRefOf is the --channel value of an exchanges call, "" when it never stood.
func channelRefOf(opts store.ExchangeOptions) string {
	if opts.ChannelRef == nil {
		return ""
	}
	return *opts.ChannelRef
}

// exchangesFailure maps an exchanges refusal of the store to its catalogue refusal.
func exchangesFailure(native nativeRead, internal, ref, channelRef string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	switch {
	case errors.Is(err, store.ErrChannelNotFound):
		reason := native.rt.tr.T("msg.services_echanges.channel_unresolved", //nolint:misspell // internal message key
			core.StringParam("ref", channelRef), core.StringParam("types", channelTypesText())) //nolint:misspell // internal param names
		return failCode(native, internal, "canal_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	case errors.Is(err, store.ErrInvalidExchangeCount):
		reason := native.rt.tr.T("msg.services_echanges.n_min") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	default:
		return personFailure(native, internal, ref, err, wantJSON, stdout, stderr)
	}
}

// channelTypesText is the exchange channel types cited by the unresolved-channel refusal.
func channelTypesText() string { return strings.Join(core.ExchangeChannelTypes, ", ") }
