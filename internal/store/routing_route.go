// The `route` read (ported from `router` of `assistant/services_routage.py`): who handles a person,
// a topic, a message or a free text — repository, machines and habitual agent as data, never a launch
// command. The local base router answers alone; an injected external router (core.ExternalRouter) is
// asked first and the base takes over when it fails, with the fallback named. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// RouteInput is the entry of a `route` answer (`entree`).
type RouteInput struct {
	Person      *string `json:"person"`
	Topic       *string `json:"topic"`
	Message     *int64  `json:"message"`
	ChannelType *string `json:"channel_type"`
	Text        *string `json:"text"`
}

// UnqualifiedLine is one thing that stands without a qualified handler (`non_qualifie`).
type UnqualifiedLine struct {
	Type   string  `json:"type"`
	Ref    string  `json:"ref"`
	Detail *string `json:"detail"`
}

// RouteOptions is the read of `route`: at most one person, topic or message reference is resolved
// each, plus a free text. Router is the optional outer directory; its name is RouterName.
type RouteOptions struct {
	PersonRef  string
	TopicRef   string
	MessageID  *int64
	Text       *string
	Router     core.ExternalRouter
	RouterName string
	NoFallback bool
}

// RouteResult is the answer of `route`.
type RouteResult struct {
	Router         string                   `json:"router"`
	FallbackFrom   *string                  `json:"fallback_from,omitempty"`
	Input          RouteInput               `json:"input"`
	Candidates     []core.RoutingCandidate  `json:"candidates"`
	Unqualified    []UnqualifiedLine        `json:"unqualified"`
	Queries        []string                 `json:"queries,omitempty"`
	OutOfScope     []core.RoutingOutOfScope `json:"out_of_scope,omitempty"`
	Reminder       string                   `json:"reminder"`
	ResolutionNote string                   `json:"-"`
	FallbackReason string                   `json:"-"`
}

const routingReminder = "data only: no launch command is stored; compose the command with the tool of the moment"

type routeRequestData struct {
	request      core.RoutingRequest
	personTopics []core.PersonTopic
	exactTopicID *int64
	topicSlug    string
	personSlug   string
	hasText      bool
	note         string
	input        RouteInput
}

func (d *DB) buildRouteRequest(ctx context.Context, c *sql.Conn, opts RouteOptions) (routeRequestData, error) {
	data := routeRequestData{input: RouteInput{Text: opts.Text}}
	var personRow, topicRow, messageRow map[string]any
	if opts.MessageID != nil {
		row, err := oneRow(ctx, c, "SELECT * FROM message WHERE id=?", *opts.MessageID)
		if err != nil {
			return data, err
		}
		if row == nil {
			return data, fmt.Errorf("%w: #%d", ErrMessageNotFound, *opts.MessageID)
		}
		messageRow = row
		channelID, _ := mapInt(row, "canal_id")
		channelRow, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", channelID)
		if err != nil {
			return data, err
		}
		var channelType *string
		if channelRow != nil {
			channelType = textPtr(channelRow, "type")
		}
		body := rowString(row, "corps_texte")
		if runes := []rune(body); len(runes) > 3000 {
			body = string(runes[:3000])
		}
		text := strings.TrimSpace(rowString(row, "objet") + " " + body)
		data.request.Text = &text
		data.request.Message = &core.RoutingMessageRef{
			ID: int64Ptr(mustInt(row, "id")), Subject: textPtr(row, "objet"), ChannelType: channelType,
		}
		data.input.Message = int64Ptr(mustInt(row, "id"))
		data.input.ChannelType = channelType
		if topicID, ok := mapInt(row, "sujet_id"); ok {
			topicRow, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE id=?", topicID)
			if err != nil {
				return data, err
			}
		}
		if authorID, ok := mapInt(row, "auteur_personne_id"); ok {
			personRow, err = oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", authorID)
			if err != nil {
				return data, err
			}
			if personRow != nil && mustInt(personRow, "est_titulaire") != 0 {
				personRow = nil
			}
		}
	}
	if strings.TrimSpace(opts.PersonRef) != "" {
		row, note, err := resolvePersonOnConn(ctx, c, opts.PersonRef)
		if err != nil {
			return data, err
		}
		personRow = row
		data.note = note
	}
	if strings.TrimSpace(opts.TopicRef) != "" {
		row, err := resolveStyleTopicOnConn(ctx, c, opts.TopicRef)
		if err != nil {
			return data, err
		}
		topicRow = row
	}
	if opts.Text != nil && strings.TrimSpace(*opts.Text) != "" {
		data.request.FreeText = opts.Text
		data.hasText = true
	}
	if messageRow != nil {
		data.hasText = true
	}
	if personRow != nil {
		id := mustInt(personRow, "id")
		rows, err := rowMap(ctx, c,
			"SELECT s.id AS sujet_id, s.slug, s.libelle FROM personne_sujet ps "+
				"JOIN sujet s ON s.id=ps.sujet_id WHERE ps.personne_id=? AND ps.valide_au IS NULL", id)
		if err != nil {
			return data, err
		}
		topics := make([]core.PersonTopic, 0, len(rows))
		for _, row := range rows {
			topicID, _ := mapInt(row, "sujet_id")
			topics = append(topics, core.PersonTopic{TopicID: topicID, Slug: rowString(row, "slug"), Label: rowString(row, "libelle")})
		}
		data.personTopics = topics
		data.personSlug = rowString(personRow, "slug")
		data.request.Person = &core.RoutingPersonRef{ID: &id, Slug: data.personSlug, Topics: topics}
		data.input.Person = &data.personSlug
	}
	if topicRow != nil {
		id := mustInt(topicRow, "id")
		data.exactTopicID = &id
		data.topicSlug = rowString(topicRow, "slug")
		data.request.Topic = &core.RoutingTopicRef{ID: &id, Slug: data.topicSlug, Label: rowString(topicRow, "libelle")}
		data.input.Topic = &data.topicSlug
	}
	if messageRow == nil && personRow == nil && topicRow == nil && !data.hasText {
		return data, &core.AppError{Code: "usage", Reason: "route needs --person, --topic, --message or --text"}
	}
	return data, nil
}

func int64Ptr(v int64) *int64 { return &v }

// completeExternalFromBase gives an external candidate its base repository name and habitual agent
// when the repository is known locally (`_completer_depuis_base`).
func completeExternalFromBase(ctx context.Context, c *sql.Conn, candidates []core.RoutingCandidate) ([]core.RoutingCandidate, error) {
	repoRows, err := rowMap(ctx, c, "SELECT id, nom FROM depot WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	for i := range candidates {
		var known map[string]any
		for _, row := range repoRows {
			if core.SameRepo(rowString(row, "nom"), candidates[i].Repo) {
				known = row
				break
			}
		}
		if known == nil {
			continue
		}
		name := rowString(known, "nom")
		candidates[i].BaseRepo = &name
		id := mustInt(known, "id")
		agentRows, err := routingAgentsOnConn(ctx, c, &id)
		if err != nil {
			return nil, err
		}
		outs := make([]core.RoutingAgentOut, 0, len(agentRows))
		for _, a := range agentRows {
			outs = append(outs, routingAgentOutOf(a))
		}
		if len(outs) > 0 {
			principal, _ := core.PrincipalAgent(outs)
			candidates[i].Agent = principal
			if !candidates[i].Qualified && candidates[i].Path != nil && *candidates[i].Path != "" {
				candidates[i].Qualified = true
				candidates[i].Note = nil
			}
		}
	}
	return candidates, nil
}

// Route is `route` (`router`): the external router when one is injected and answers, else the base.
func (d *DB) Route(ctx context.Context, opts RouteOptions) (RouteResult, error) {
	result := RouteResult{Unqualified: []UnqualifiedLine{}, Reminder: routingReminder}
	var data routeRequestData
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		data, err = d.buildRouteRequest(ctx, c, opts)
		if err != nil {
			return err
		}
		result.Input = data.input
		result.ResolutionNote = data.note
		links, err := topicRepoLinksOnConn(ctx, c)
		if err != nil {
			return err
		}
		machines, err := routingMachinesOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		agents, err := routingAgentsOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		routerName := opts.RouterName
		if routerName == "" {
			routerName = "base"
		}
		var candidates []core.RoutingCandidate
		externalUsed := false
		if opts.Router != nil {
			outcome, rerr := opts.Router.WhoHandles(ctx, data.request)
			if rerr != nil && opts.NoFallback {
				return rerr
			}
			if rerr != nil {
				from := routerName
				result.FallbackFrom = &from
				result.FallbackReason = rerr.Error()
				routerName = "base"
			} else {
				externalUsed = true
				result.Queries = outcome.Queries
				result.OutOfScope = outcome.OutOfScope
				if outcome.RouterName != "" {
					routerName = outcome.RouterName
				}
				candidates, err = completeExternalFromBase(ctx, c, outcome.Candidates)
				if err != nil {
					return err
				}
			}
		}
		if !externalUsed {
			candidates = core.CrossCandidates(data.personTopics, links, machines, agents, data.exactTopicID)
		}
		result.Router = routerName
		result.Candidates = candidates
		if candidates == nil {
			result.Candidates = []core.RoutingCandidate{}
		}
		// Unqualified entries, in the reference order.
		if data.exactTopicID != nil {
			hasLink := false
			for _, link := range links {
				if link.TopicID == *data.exactTopicID {
					hasLink = true
				}
			}
			if !hasLink {
				detail := fmt.Sprintf("to qualify: no repository linked to the topic (`visum topic repo %s <repo>`)", data.topicSlug)
				result.Unqualified = append(result.Unqualified, UnqualifiedLine{
					Type: "sujet_sans_depot", Ref: data.topicSlug, Detail: &detail, //nolint:misspell // stored unqualified type, shared with Python
				})
			}
		}
		if data.personSlug != "" && len(data.personTopics) == 0 && data.exactTopicID == nil && !data.hasText {
			detail := "no known topic for this person"
			result.Unqualified = append(result.Unqualified, UnqualifiedLine{
				Type: "personne_sans_sujet", Ref: data.personSlug, Detail: &detail, //nolint:misspell // stored unqualified type, shared with Python
			})
		}
		for _, candidate := range candidates {
			if !candidate.Qualified {
				result.Unqualified = append(result.Unqualified, UnqualifiedLine{
					Type: "depot_a_qualifier", Ref: candidate.Repo, Detail: candidate.Note, //nolint:misspell // stored unqualified type, shared with Python
				})
			}
		}
		if len(candidates) == 0 {
			hasTopicOrPerson := false
			for _, entry := range result.Unqualified {
				if entry.Type == "sujet_sans_depot" || entry.Type == "personne_sans_sujet" { //nolint:misspell // stored unqualified type, shared with Python
					hasTopicOrPerson = true
				}
			}
			if !hasTopicOrPerson {
				detail := "no repository comes out for this request"
				result.Unqualified = append(result.Unqualified, UnqualifiedLine{
					Type: "aucun_candidat", Ref: "-", Detail: &detail, //nolint:misspell // stored unqualified type, shared with Python
				})
			}
		}
		return nil
	})
	if err != nil {
		return RouteResult{}, err
	}
	return result, nil
}
