// The state part of the `to_know` block of `wakeup show` (ported from `_etat` and `_a_deux` in
// `services_brief.py`, and from `services_brouillon.etat`): whether the conversation was answered since, the
// open draft and whether an answer overtook it, the last exchange with the author, and the next meetings.
// Read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// stateExcerpt is a message text on one line, secrets masked, cut at the excerpt length (`_extrait`).
func stateExcerpt(text string) string {
	line, _ := core.ExtractLine(core.MaskSecrets(core.ReadableSearchText(text)), core.ToKnowExcerpt)
	return line
}

// toKnowStateOnConn is `_etat`: the keys that hold something, in order.
func toKnowStateOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions,
	spaceUncertain bool, tr *core.Translator) (core.OrderedObject, error) {
	state := core.NewOrderedObject()
	if sit.Channel != nil {
		if sit.Message != nil {
			answered, err := stateAnsweredOnConn(ctx, c, sit, opts, tr)
			if err != nil {
				return state, err
			}
			if answered != nil {
				state.Set("deja_repondu", *answered)
			}
		}
		key, draft, err := stateDraftOnConn(ctx, c, sit, opts, tr)
		if err != nil {
			return state, err
		}
		if draft != nil {
			state.Set(key, *draft)
		}
	}
	if len(sit.People) == 0 || spaceUncertain {
		return state, nil
	}
	last, err := stateLastExchangeOnConn(ctx, c, sit, opts, tr)
	if err != nil {
		return state, err
	}
	if last != nil {
		state.Set("dernier_echange", *last)
	}
	meetings, err := stateMeetingsOnConn(ctx, c, sit, opts, tr)
	if err != nil {
		return state, err
	}
	for _, field := range meetings {
		state.Set(field.Key, field.Value)
	}
	return state, nil
}

// stateAnsweredOnConn says what the owner, or the agent for them, wrote after the message.
func stateAnsweredOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions,
	tr *core.Translator) (*core.Value, error) {
	rows, err := rowMap(ctx, c, "SELECT id, recu_le, emetteur, corps_texte FROM message WHERE canal_id=? AND recu_le>? AND "+
		"emetteur IN ('titulaire','assistant','assistant_presume') AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 1",
		mustInt(sit.Channel, "id"), rowString(sit.Message, "recu_le"))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	row := rows[0]
	value := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "message_id", Value: core.IntValue(mustInt(row, "id"))},
		core.Field{Key: "par", Value: core.StringValue(tr.Value(rowString(row, "emetteur")))},
		core.Field{Key: "le", Value: nullableText(localPtr(rowString(row, "recu_le"), opts.Location))},
		core.Field{Key: "extrait", Value: core.StringValue(stateExcerpt(rowString(row, "corps_texte")))},
	))
	return &value, nil
}

func nullableText(text *string) core.Value {
	if text == nil {
		return core.NullValue()
	}
	return core.StringValue(*text)
}

// stateDraftOnConn is the open draft of the conversation, under the key that says whether an answer overtook it.
func stateDraftOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions,
	tr *core.Translator) (string, *core.Value, error) {
	query, args := "SELECT id, cree_le, message_id, canal_id, texte FROM proposition WHERE canal_id=? AND "+
		"etat='ouverte' AND action='propose' AND "+unsealedProposalCondition("proposition"), []any{mustInt(sit.Channel, "id")}
	if opts.WithoutProposal != nil {
		query, args = query+" AND id IS NOT ?", append(args, *opts.WithoutProposal)
	}
	rows, err := rowMap(ctx, c, query+" ORDER BY id DESC LIMIT 1", args...)
	if err != nil || len(rows) == 0 {
		return "", nil, err
	}
	draft := rows[0]
	reply, err := draftReplyOnConn(ctx, c, mustInt(draft, "id"), mustInt(draft, "canal_id"), rowString(draft, "cree_le"))
	if err != nil {
		return "", nil, err
	}
	localAt := ""
	if reply != nil {
		localAt = textValue(localPtr(reply.At, opts.Location))
	}
	overtaken, note := core.ProposalOvertaken(reply, rowString(sit.Channel, "type"), localAt, mustInt(draft, "id"), tr)
	fields := []core.Field{
		{Key: "id", Value: core.IntValue(mustInt(draft, "id"))},
		{Key: "le", Value: nullableText(localPtr(rowString(draft, "cree_le"), opts.Location))},
		{Key: "message_id", Value: nullableInt(intPtr(draft, "message_id"))},
	}
	if note != "" {
		fields = append(fields, core.Field{Key: "a_noter", Value: core.StringValue(note)})
	}
	fields = append(fields, core.Field{Key: "extrait", Value: core.StringValue(stateExcerpt(rowString(draft, "texte")))})
	value := core.ObjectValue(core.NewOrderedObject(fields...))
	return core.ProposalStateKey(overtaken), &value, nil
}

// authorValue is the author label, null when the message names nobody (no name, no address).
func authorValue(label string) core.Value {
	if label == "" {
		return core.NullValue()
	}
	return core.StringValue(label)
}

func nullableInt(n *int64) core.Value {
	if n == nil {
		return core.NullValue()
	}
	return core.IntValue(*n)
}

// draftReplyOnConn is `reponse_depuis`: what the owner, or the agent for them, sent in the conversation after the
// draft was written. The sends count too: the collection may not have seen them yet.
func draftReplyOnConn(ctx context.Context, c *sql.Conn, draftID, channelID int64, createdAt string) (*core.ProposalReply, error) {
	sent, err := rowMap(ctx, c, "SELECT COALESCE(emetteur,'titulaire') AS par, MAX(recu_le) AS le FROM message WHERE "+
		"canal_id=? AND (emetteur IN ('titulaire','assistant','assistant_presume') OR (emetteur IS NULL AND "+
		"de_titulaire=1)) AND "+unsealedMessageCondition("message")+" GROUP BY 1", channelID)
	if err != nil {
		return nil, err
	}
	sends, err := rowMap(ctx, c, "SELECT 'assistant' AS par, le FROM envoi WHERE canal_id=? AND simule=0 AND type IN "+
		"('message','mail') AND proposition_id IS NOT ? AND ((http IS NULL AND ref_message IS NOT NULL) OR http<300) AND "+
		unsealedSendCondition("envoi"), channelID, draftID)
	if err != nil {
		return nil, err
	}
	replies := []core.ProposalReply{}
	for _, row := range append(sent, sends...) {
		if at := rowString(row, "le"); at != "" {
			replies = append(replies, core.ProposalReply{By: rowString(row, "par"), At: at})
		}
	}
	return core.LatestReplyAfter(replies, createdAt), nil
}

// stateLastExchangeOnConn is the latest exchange with the first person that this wake-up does not already show.
func stateLastExchangeOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions,
	tr *core.Translator) (*core.Value, error) {
	people, err := rowMap(ctx, c, "SELECT * FROM personne WHERE id=?", sit.People[0])
	if err != nil || len(people) == 0 {
		return nil, err
	}
	candidates, err := exchangeSelection(ctx, c, sit.People[0], rowString(people[0], "nature"),
		intPtr(sit.Channel, "espace_id"), nil, nil, nil)
	if err != nil {
		return nil, err
	}
	known := map[int64]bool{}
	if sit.Message != nil {
		known[mustInt(sit.Message, "id")] = true
	}
	for _, id := range sit.Precedents {
		known[id] = true
	}
	found := []core.ExchangeCandidate{}
	for _, candidate := range candidates {
		if !known[candidate.ID] {
			found = append(found, candidate)
		}
	}
	latest := core.LastExchanges(found, 1)
	if len(latest) == 0 {
		return nil, nil
	}
	rows, err := rowMap(ctx, c, "SELECT m.*, c.titre AS canal_titre FROM message m JOIN canal c ON c.id=m.canal_id "+
		"WHERE m.id=? AND "+unsealedMessageCondition("m"), latest[0].ID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	row := rows[0]
	text := rowString(row, "corps_texte")
	if text == "" {
		text = rowString(row, "objet")
	}
	value := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "message_id", Value: core.IntValue(mustInt(row, "id"))},
		core.Field{Key: "auteur", Value: authorValue(briefAuthorLabel(row, tr))},
		core.Field{Key: "le", Value: nullableText(localPtr(rowString(row, "recu_le"), opts.Location))},
		core.Field{Key: "extrait", Value: core.StringValue(stateExcerpt(text))},
		core.Field{Key: "suite", Value: core.StringValue(tr.M("msg.services_brief.exchanges",
			core.StringParam("slug", rowString(people[0], "slug"))))},
	))
	return &value, nil
}

// stateMeetingsOnConn reads the next meeting with these people within a week and, for the author of the message,
// the next meeting of two within ten days that no decision covers.
func stateMeetingsOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions,
	tr *core.Translator) ([]core.Field, error) {
	now, err := core.ParseUTC(opts.NowISO)
	if err != nil {
		return nil, err
	}
	next, err := nextMeetingOnConn(ctx, c, sit, opts, core.ToUTCISO(now.Add(core.ToKnowMeetingDays*24*time.Hour)))
	if err != nil {
		return nil, err
	}
	var ofTwo *core.StateMeeting
	if intPtr(sit.Message, "auteur_personne_id") != nil && mustInt(sit.Message, "auteur_personne_id") == sit.People[0] {
		if ofTwo, err = meetingOfTwoOnConn(ctx, c, sit, opts, core.ToUTCISO(now.Add(core.ToKnowTwoPeopleDays*24*time.Hour))); err != nil {
			return nil, err
		}
	}
	return core.MeetingStateFields(next, ofTwo, tr), nil
}

func nextMeetingOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions, endISO string) (*core.StateMeeting, error) {
	first, _ := core.CutList(sit.People, core.ToKnowMaxPeople)
	var space any
	if sit.Channel != nil {
		if id := intPtr(sit.Channel, "espace_id"); id != nil {
			space = *id
		}
	}
	args := []any{opts.NowISO, endISO, space, space}
	for _, id := range first {
		args = append(args, id)
	}
	rows, err := rowMap(ctx, c, "SELECT e.id, e.sujet, e.debut FROM evenement e WHERE e.annule=0 AND e.bloc=0 AND "+
		"e.debut>? AND e.debut<? AND (? IS NULL OR e.espace_id=?) AND EXISTS (SELECT 1 FROM evenement_participant ep "+
		"WHERE ep.evenement_id=e.id AND ep.personne_id IN ("+placeHolders(len(first))+")) ORDER BY e.debut LIMIT 1", args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	subject, err := shownEventSubject(ctx, c, mustInt(rows[0], "id"), textPtr(rows[0], "sujet"))
	if err != nil {
		return nil, err
	}
	return &core.StateMeeting{ID: mustInt(rows[0], "id"), Subject: subject,
		At: localPtr(rowString(rows[0], "debut"), opts.Location)}, nil
}

// meetingOfTwoOnConn is `_a_deux`: their next meeting of two, soon, that nothing was decided about.
func meetingOfTwoOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions, endISO string) (*core.StateMeeting, error) {
	events, err := agendaEventsQuery(ctx, c, opts.NowISO, endISO, opts.NowISO, false, opts.Location)
	if err != nil {
		return nil, err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	infos, err := newAgendaPeopleInfo(ctx, c)
	if err != nil {
		return nil, err
	}
	space := intPtr(sit.Channel, "espace_id")
	for _, ev := range events {
		if ev.Block || (space != nil && (ev.SpaceID == nil || *ev.SpaceID != *space)) ||
			core.CurrentAgendaDecision(ev, decisions) != nil {
			continue
		}
		attendees, err := shownAgendaAttendees(ctx, c, ev, infos)
		if err != nil {
			return nil, err
		}
		if onlyWith(attendees, sit.People[0]) {
			return &core.StateMeeting{ID: ev.ID, Subject: ev.Subject, At: localPtr(ev.StartISO, opts.Location)}, nil
		}
	}
	return nil, nil
}

// onlyWith says whether the one person present besides the owner is this person.
func onlyWith(attendees []core.AgendaAttendee, personID int64) bool {
	others := []*int64{}
	for _, a := range attendees {
		if !a.IsOwner {
			others = append(others, a.PersonID)
		}
	}
	return len(others) == 1 && others[0] != nil && *others[0] == personID
}
