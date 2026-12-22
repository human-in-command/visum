// The native topic writes (ported from `sujet_poser` of `assistant/services_memoire.py` and
// `sujet_depot` of `assistant/services_routage.py`): `topic set` creates or updates a topic, `topic
// repo` links a topic to a repository. The SQL is the store's; this file reads the options, gates
// the owner's approval and words the refusals.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// topicSetDecl is the native
// `topic set <slug> [--caption ...] [--scope ...] [--repo ...] [--project ...] [--keywords ...]`.
func topicSetDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "slug", required: true, help: "arg.topic set.slug"}},
		options: []optDecl{
			{flag: "--caption", dest: "libelle", kind: optText, help: "arg.topic set.caption"},                            //nolint:misspell // internal dest name
			{flag: "--scope", dest: "perimetre", kind: optChoice, choices: topicScopeValues, help: "arg.topic set.scope"}, //nolint:misspell // internal dest name
			{flag: "--repo", dest: "depot", kind: optText, help: "arg.sujet poser.depot"},                                 //nolint:misspell // internal dest name
			{flag: "--project", dest: "projet", kind: optText, help: "arg.sujet poser.projet"},                            //nolint:misspell // internal dest name
			{flag: "--keywords", dest: "mots_cles", kind: optText, help: "arg.topic set.keywords"},                        //nolint:misspell // internal dest name
		},
	}
}

// topicRepoDecl is the native `topic repo <topic> <repo> [--rank N] [--reason ...] [--source ...] [--approval ...]`.
func topicRepoDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "topic", required: true, help: "arg.sujet"}, {name: "repo", required: true, help: "arg.topic repo.repo"}},
		options: []optDecl{
			{flag: "--rank", dest: "rang", kind: optInt, help: "arg.topic repo.rank"},                               //nolint:misspell // internal dest name
			{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"},                                   //nolint:misspell // internal dest name
			{flag: "--source", dest: "source", kind: optChoice, choices: core.TopicRepoSources, help: "arg.source"}, //nolint:misspell // internal dest name
			approvalOption(false),
		},
	}
}

// topicSetVerb answers `topic set`.
func topicSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	slug := core.SlugName(pythonStrip(v.pos(0)))
	if slug == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_slug") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	result, err := native.db.TopicSet(context.Background(), store.TopicSetInput{
		Slug: slug, Caption: textOptPtr(v, "libelle"), Scope: textOptPtr(v, "perimetre"), //nolint:misspell // internal dest names
		Repo: textOptPtr(v, "depot"), Project: textOptPtr(v, "projet"), Keywords: textOptPtr(v, "mots_cles"), //nolint:misspell // internal dest names
		By: v.globals.actor, Now: nowISO(native),
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrRepoUnknown):
			reason := native.rt.tr.T("msg.services_memoire.unknown_repo", core.StringParam("depot", v.text("depot"))) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)                        //nolint:misspell // internal error code
		case errors.Is(err, store.ErrTopicCaptionRequired):
			reason := native.rt.tr.T("msg.services_memoire.caption_required") //nolint:misspell // internal message key
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		default:
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	fields := []core.Field{
		fld("id", core.IntValue(result.ID)),
		fld("slug", core.StringValue(result.Slug)),
		fld("cree", core.BoolValue(result.Created)), //nolint:misspell // internal key, translated at the boundary
	}
	if !result.Created {
		fields = append(fields, fld("modifies", englishFieldNames(native.rt.tr, result.Modified))) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

// topicRepoVerb answers `topic repo`.
func topicRepoVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	source := v.choice("source") //nolint:misspell // internal dest name
	if source == "" {
		source = "suppose" //nolint:misspell // stored default source, shared with Python
	}
	paroleID, code, ok := memoryApproval(native, v, internal, source == "dit_titulaire", wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	rank := int64(1)
	if value := int64OptPtr(v, "rang"); value != nil { //nolint:misspell // internal dest name
		rank = *value
	}
	result, err := native.db.TopicRepoSet(context.Background(), store.TopicRepoSetInput{
		TopicRef: v.pos(0), RepoRef: v.pos(1), Rank: rank, Reason: textOptPtr(v, "raison"), //nolint:misspell // internal dest names
		Source: source, ParoleID: paroleID, By: v.globals.actor, Now: nowISO(native),
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrRepoNotFound):
			reason := native.rt.tr.T("msg.routage.repo_not_found", core.StringParam("depot", strings.TrimSpace(v.pos(1)))) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)                             //nolint:misspell // internal error code
		case errors.Is(err, store.ErrTopicNotFound):
			reason := native.rt.tr.T("msg.services_memoire.topic_not_found", //nolint:misspell // internal message key
				core.StringParam("ref", strings.TrimSpace(v.pos(0)))) //nolint:misspell // locale parameter name
			return failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		case errors.Is(err, store.ErrRankStartsAtOne):
			reason := native.rt.tr.T("msg.routage.rank_starts_at_one") //nolint:misspell // internal message key
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		default:
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	fields := []core.Field{
		fld("sujet", core.StringValue(result.TopicSlug)), //nolint:misspell // internal key, translated at the boundary
		fld("depot", core.StringValue(result.RepoName)),  //nolint:misspell // internal key, translated at the boundary
	}
	if !result.Conserved {
		fields = append(fields, fld("rang", core.IntValue(result.Rank))) //nolint:misspell // internal key, translated at the boundary
	}
	outcome := "inchange" //nolint:misspell // stored outcome, shared with Python
	if result.Wrote {
		outcome = "ecrit" //nolint:misspell // stored outcome, shared with Python
	}
	if result.Conserved {
		outcome = "conserve_dit_titulaire" //nolint:misspell // stored outcome, shared with Python
	}
	fields = append(fields, fld("resultat", core.StringValue(outcome))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}
