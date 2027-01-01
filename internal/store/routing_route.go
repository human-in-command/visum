// Who handles something is answered as data (repository, machines, agent), never a launch command. An
// external router is asked first; the base takes over when it fails, with the fallback named.
// Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type RouteInput struct {
	Person      *string `json:"person"`
	Topic       *string `json:"topic"`
	Message     *int64  `json:"message"`
	ChannelType *string `json:"channel_type"`
	Text        *string `json:"text"`
}

type UnqualifiedLine struct {
	Type   string  `json:"type"`
	Ref    string  `json:"ref"`
	Detail *string `json:"detail"`
}

type RouteOptions struct {
	PersonRef  string
	TopicRef   string
	MessageID  *int64
	Text       *string
	Router     core.ExternalRouter
	RouterName string
	NoFallback bool
}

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

type routeRows struct {
	person  map[string]any
	topic   map[string]any
	message map[string]any
}

func (d *DB) buildRouteRequest(ctx context.Context, c *sql.Conn, opts RouteOptions) (routeRequestData, error) {
	data := routeRequestData{input: RouteInput{Text: opts.Text}}
	var rows routeRows
	if opts.MessageID != nil {
		if err := data.addMessage(ctx, c, *opts.MessageID, &rows); err != nil {
			return data, err
		}
	}
	if err := d.addRouteRefs(ctx, c, opts, &data, &rows); err != nil {
		return data, err
	}
	if opts.Text != nil && strings.TrimSpace(*opts.Text) != "" {
		data.request.FreeText = opts.Text
		data.hasText = true
	}
	if rows.message != nil {
		data.hasText = true
	}
	if rows.person != nil {
		if err := data.addPerson(ctx, c, rows.person); err != nil {
			return data, err
		}
	}
	if rows.topic != nil {
		data.addTopic(rows.topic)
	}
	if rows.message == nil && rows.person == nil && rows.topic == nil && !data.hasText {
		return data, &core.AppError{Code: "usage", Reason: "route needs --person, --topic, --message or --text"}
	}
	return data, nil
}

func (data *routeRequestData) addMessage(ctx context.Context, c *sql.Conn, messageID int64, rows *routeRows) error {
	row, err := oneRow(ctx, c, readableMessageByIDSQL(), messageID)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("%w: #%d", ErrMessageNotFound, messageID)
	}
	rows.message = row
	channelID, _ := mapInt(row, "canal_id")
	channelRow, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", channelID)
	if err != nil {
		return err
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
	return rows.addFromMessage(ctx, c, row)
}

func (rows *routeRows) addFromMessage(ctx context.Context, c *sql.Conn, message map[string]any) error {
	var err error
	if topicID, ok := mapInt(message, "sujet_id"); ok {
		rows.topic, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE id=?", topicID)
		if err != nil {
			return err
		}
	}
	if authorID, ok := mapInt(message, "auteur_personne_id"); ok {
		rows.person, err = oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", authorID)
		if err != nil {
			return err
		}
		if rows.person != nil && mustInt(rows.person, "est_titulaire") != 0 {
			rows.person = nil
		}
	}
	return nil
}

func (d *DB) addRouteRefs(ctx context.Context, c *sql.Conn, opts RouteOptions, data *routeRequestData, rows *routeRows) error {
	if strings.TrimSpace(opts.PersonRef) != "" {
		row, note, err := resolvePersonOnConn(ctx, c, opts.PersonRef)
		if err != nil {
			return err
		}
		rows.person = row
		data.note = note
	}
	if strings.TrimSpace(opts.TopicRef) != "" {
		row, err := d.ResolveStyleTopicOnConn(ctx, c, opts.TopicRef)
		if err != nil {
			return err
		}
		rows.topic = row
	}
	return nil
}

func (data *routeRequestData) addPerson(ctx context.Context, c *sql.Conn, personRow map[string]any) error {
	id := mustInt(personRow, "id")
	rows, err := rowMap(ctx, c,
		"SELECT s.id AS sujet_id, s.slug, s.libelle FROM personne_sujet ps "+
			"JOIN sujet s ON s.id=ps.sujet_id WHERE ps.personne_id=? AND ps.valide_au IS NULL", id)
	if err != nil {
		return err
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
	return nil
}

func (data *routeRequestData) addTopic(topicRow map[string]any) {
	id := mustInt(topicRow, "id")
	data.exactTopicID = &id
	data.topicSlug = rowString(topicRow, "slug")
	data.request.Topic = &core.RoutingTopicRef{ID: &id, Slug: data.topicSlug, Label: rowString(topicRow, "libelle")}
	data.input.Topic = &data.topicSlug
}

func int64Ptr(v int64) *int64 { return &v }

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
		candidates, externalUsed, err := askExternalRouter(ctx, c, opts, data.request, &result)
		if err != nil {
			return err
		}
		if !externalUsed {
			candidates = core.CrossCandidates(data.personTopics, links, machines, agents, data.exactTopicID)
		}
		result.Candidates = candidates
		if candidates == nil {
			result.Candidates = []core.RoutingCandidate{}
		}
		// In the reference order.
		addUnlinkedTopic(&result, data, links)
		addPersonWithoutTopic(&result, data)
		addUnqualifiedCandidates(&result, candidates)
		return nil
	})
	if err != nil {
		return RouteResult{}, err
	}
	return result, nil
}

const builtInRouter = "base"

func askExternalRouter(ctx context.Context, c *sql.Conn, opts RouteOptions, request core.RoutingRequest, result *RouteResult) ([]core.RoutingCandidate, bool, error) {
	routerName := opts.RouterName
	if routerName == "" {
		routerName = builtInRouter
	}
	result.Router = routerName
	if opts.Router == nil {
		return nil, false, nil
	}
	outcome, rerr := opts.Router.WhoHandles(ctx, request)
	if rerr != nil && opts.NoFallback {
		return nil, false, rerr
	}
	var candidates []core.RoutingCandidate
	externalUsed := false
	if rerr != nil {
		from := routerName
		result.FallbackFrom = &from
		result.FallbackReason = rerr.Error()
		result.Router = "base"
	} else {
		externalUsed = true
		result.Queries = outcome.Queries
		result.OutOfScope = outcome.OutOfScope
		if outcome.RouterName != "" {
			result.Router = outcome.RouterName
		}
		var err error
		candidates, err = completeExternalFromBase(ctx, c, outcome.Candidates)
		if err != nil {
			return nil, false, err
		}
	}
	return candidates, externalUsed, nil
}

func addUnlinkedTopic(result *RouteResult, data routeRequestData, links []core.TopicRepoLink) {
	if data.exactTopicID == nil {
		return
	}
	for _, link := range links {
		if link.TopicID == *data.exactTopicID {
			return
		}
	}
	detail := fmt.Sprintf("to qualify: no repository linked to the topic (`visum topic repo %s <repo>`)", data.topicSlug)
	result.Unqualified = append(result.Unqualified, UnqualifiedLine{
		Type: "sujet_sans_depot", Ref: data.topicSlug, Detail: &detail, //nolint:misspell // stored unqualified type, shared with Python
	})
}

func addPersonWithoutTopic(result *RouteResult, data routeRequestData) {
	if data.personSlug == "" || len(data.personTopics) != 0 || data.exactTopicID != nil || data.hasText {
		return
	}
	detail := "no known topic for this person"
	result.Unqualified = append(result.Unqualified, UnqualifiedLine{
		Type: "personne_sans_sujet", Ref: data.personSlug, Detail: &detail, //nolint:misspell // stored unqualified type, shared with Python
	})
}

func addUnqualifiedCandidates(result *RouteResult, candidates []core.RoutingCandidate) {
	for _, candidate := range candidates {
		if !candidate.Qualified {
			result.Unqualified = append(result.Unqualified, UnqualifiedLine{
				Type: "depot_a_qualifier", Ref: candidate.Repo, Detail: candidate.Note, //nolint:misspell // stored unqualified type, shared with Python
			})
		}
	}
	if len(candidates) == 0 && !hasUnqualifiedTopicOrPerson(result.Unqualified) {
		detail := "no repository comes out for this request"
		result.Unqualified = append(result.Unqualified, UnqualifiedLine{
			Type: "aucun_candidat", Ref: "-", Detail: &detail, //nolint:misspell // stored unqualified type, shared with Python
		})
	}
}

func hasUnqualifiedTopicOrPerson(entries []UnqualifiedLine) bool {
	for _, entry := range entries {
		if entry.Type == "sujet_sans_depot" || entry.Type == "personne_sans_sujet" { //nolint:misspell // stored unqualified type, shared with Python
			return true
		}
	}
	return false
}
