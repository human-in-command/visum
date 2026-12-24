// The `required_actions` reading of `wakeup show` (ported from `_actions_requises` and
// `_sujets_connus_message` in `services_etat.py`): authors not qualified yet, attachments unread or
// not listed, messages of others without a topic, topics whose repository is not qualified yet.
// Strictly read-only, and from the database only: no external router is ever consulted. The pure
// choices and the line shapes are in `core/wakeup_required.go`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// RequiredMessage is what `required_actions` reads of one message of the wake-up.
type RequiredMessage struct {
	ID             int64
	ChannelID      int64
	ChannelType    string
	AuthorPersonID *int64
	TopicID        *int64
	Sender         *string
	Status         string
	HasAttachments bool
}

// RequiredActions is the trailing block for these messages; the second result is false when there is
// nothing to do (or no message). groups are the undecided-group lines the caller already computed.
func (d *DB) RequiredActions(ctx context.Context, messages []RequiredMessage, groups []string,
	tr *core.Translator) (block core.OrderedObject, found bool, err error) {
	if len(messages) == 0 {
		return core.OrderedObject{}, false, nil
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		in := core.RequiredActionsInput{Groups: groups}
		var rerr error
		if in.People, rerr = requiredPeopleOnConn(ctx, c, messages, d.shownElement(elementIdentity, "id")); rerr != nil {
			return rerr
		}
		if in.Pieces, rerr = requiredPiecesOnConn(ctx, c, messages, tr); rerr != nil {
			return rerr
		}
		if in.Topics, rerr = d.requiredTopicsOnConn(ctx, c, messages); rerr != nil {
			return rerr
		}
		if in.Routing, rerr = requiredRoutingOnConn(ctx, c, messages, tr); rerr != nil {
			return rerr
		}
		block, found = core.BuildRequiredActions(in, tr)
		return nil
	})
	if err != nil {
		return core.OrderedObject{}, false, fmt.Errorf("read the required actions: %w", err)
	}
	return block, found, nil
}

// requiredPeopleOnConn lists the authors still to qualify, each once, in the order of the messages.
// shown keeps the address a person is named by to the ones the call is shown.
func requiredPeopleOnConn(ctx context.Context, c *sql.Conn, messages []RequiredMessage,
	shown string) ([]core.RequiredPerson, error) {
	out := []core.RequiredPerson{}
	seen := map[int64]bool{}
	for _, m := range messages {
		if m.AuthorPersonID == nil || seen[*m.AuthorPersonID] {
			continue
		}
		pid := *m.AuthorPersonID
		seen[pid] = true
		people, err := rowMap(ctx, c, "SELECT * FROM personne WHERE id=?", pid)
		if err != nil {
			return nil, err
		}
		if len(people) == 0 || mustInt(people[0], "est_titulaire") != 0 || rowString(people[0], "archive_le") != "" {
			continue
		}
		card, err := requiredPersonCard(ctx, c, pid, people[0])
		if err != nil {
			return nil, err
		}
		if core.IsPersonQualified(card) {
			continue
		}
		identifier, err := requiredIdentifier(ctx, c, pid, card.Slug, shown)
		if err != nil {
			return nil, err
		}
		out = append(out, core.RequiredPerson{PersonID: pid, Slug: card.Slug, Name: personNameOf(people[0]), Identifier: identifier})
	}
	return out, nil
}

// requiredPersonCard is what the base knows of a person, for the qualification test.
func requiredPersonCard(ctx context.Context, c *sql.Conn, pid int64, person map[string]any) (core.PersonCard, error) {
	card := core.PersonCard{ID: &pid, Slug: rowString(person, "slug"), Name: personNameOf(person),
		Nature: rowString(person, "nature")}
	view, err := rowMap(ctx, c, "SELECT fonction, organisation FROM main.v_index WHERE personne_id=?", pid)
	if err != nil {
		return card, err
	}
	if len(view) > 0 {
		card.Function, card.Organization = rowString(view[0], "fonction"), rowString(view[0], "organisation")
	}
	trust, err := rowMap(ctx, c,
		"SELECT niveau FROM main.confiance WHERE personne_id=? AND valide_au IS NULL ORDER BY id DESC LIMIT 1", pid)
	if err != nil {
		return card, err
	}
	if len(trust) > 0 {
		card.Trust = rowString(trust[0], "niveau")
	}
	facts, err := rowMap(ctx, c,
		"SELECT attribut, valeur FROM main.fait_personne WHERE personne_id=? AND valide_au IS NULL", pid)
	if err != nil {
		return card, err
	}
	for _, fact := range facts {
		card.Facts = append(card.Facts, core.QualificationFact{
			Attribute: rowString(fact, "attribut"), Value: rowString(fact, "valeur")})
	}
	return card, nil
}

// requiredIdentifier is the person's latest current mail, or their slug.
func requiredIdentifier(ctx context.Context, c *sql.Conn, pid int64, slug, shown string) (string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT valeur FROM identite WHERE type='mail' AND personne_id=? AND valide_au IS NULL AND "+shown+
			" ORDER BY id DESC LIMIT 1", pid)
	if err != nil {
		return "", err
	}
	if len(rows) > 0 {
		return rowString(rows[0], "valeur"), nil
	}
	return slug, nil
}

// requiredPiecesOnConn lists the messages with attachments unread or not listed.
func requiredPiecesOnConn(ctx context.Context, c *sql.Conn, messages []RequiredMessage,
	tr *core.Translator) ([]core.RequiredPieces, error) {
	ids := make([]any, len(messages))
	for i, m := range messages {
		ids[i] = m.ID
	}
	rows, err := rowMap(ctx, c, "SELECT id, message_id FROM piece WHERE message_id IN ("+placeHolders(len(ids))+
		") AND lue_le IS NULL ORDER BY id", ids...)
	if err != nil {
		return nil, err
	}
	unread := map[int64][]int64{}
	for _, row := range rows {
		unread[mustInt(row, "message_id")] = append(unread[mustInt(row, "message_id")], mustInt(row, "id"))
	}
	out := []core.RequiredPieces{}
	for _, m := range messages {
		note, err := piecesToListNote(ctx, c, m.ID, m.HasAttachments, tr)
		if err != nil {
			return nil, err
		}
		if len(unread[m.ID]) == 0 && note == "" {
			continue
		}
		out = append(out, core.RequiredPieces{MessageID: m.ID, Unread: unread[m.ID], ToList: note})
	}
	return out, nil
}

// piecesToListNote is `note_pieces_a_lister`: the note saying the list of attachments is missing, "" when
// the message has none or when some are known. The database only, never the source.
func piecesToListNote(ctx context.Context, c *sql.Conn, messageID int64, hasAttachments bool,
	tr *core.Translator) (string, error) {
	if !hasAttachments {
		return "", nil
	}
	known, err := rowMap(ctx, c, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", messageID)
	if err != nil {
		return "", err
	}
	if len(known) > 0 {
		return "", nil
	}
	return tr.M("msg.services_memoire.attachments_not_listed", core.IntParam("id", messageID)), nil
}

// requiredTopicsOnConn lists the messages of others without a topic, with the topics they may be about.
func (d *DB) requiredTopicsOnConn(ctx context.Context, c *sql.Conn, messages []RequiredMessage) ([]core.RequiredTopic, error) {
	out := []core.RequiredTopic{}
	for _, m := range messages {
		if !core.MessageNeedsTopic(core.TopicCandidate{TopicID: m.TopicID, Sender: m.Sender, Status: m.Status,
			ChannelType: m.ChannelType}) {
			continue
		}
		slugs, err := d.knownTopicSlugs(ctx, c, m.ChannelID, m.AuthorPersonID)
		if err != nil {
			return nil, err
		}
		out = append(out, core.RequiredTopic{MessageID: m.ID, Topics: slugs})
	}
	return out, nil
}

// knownTopicSlugs is `_sujets_connus_message`: the topics already seen in the conversation, then those of the
// author, each once, cut at the display limit.
func (d *DB) knownTopicSlugs(ctx context.Context, c *sql.Conn, channelID int64, authorID *int64) ([]string, error) {
	rows, err := rowMap(ctx, c, "SELECT s.slug FROM message mm JOIN sujet s ON s.id=mm.sujet_id WHERE mm.canal_id=? AND "+d.reachTopicListed("s")+" "+
		"GROUP BY s.id ORDER BY MAX(mm.recu_le) DESC", channelID)
	if err != nil {
		return nil, err
	}
	if authorID != nil {
		more, err := rowMap(ctx, c, "SELECT s.slug FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
			"WHERE ps.personne_id=? AND ps.valide_au IS NULL AND "+d.reachTopicListed("s")+" ORDER BY ps.id", *authorID)
		if err != nil {
			return nil, err
		}
		rows = append(rows, more...)
	}
	seen := map[string]bool{}
	slugs := []string{}
	for _, row := range rows {
		if slug := rowString(row, "slug"); !seen[slug] {
			seen[slug] = true
			slugs = append(slugs, slug)
		}
	}
	cut, _ := core.CutList(slugs, core.ToKnowMaxTopics)
	return cut, nil
}

// requiredRoutingOnConn lists the topics of the messages whose repository is not qualified yet.
func requiredRoutingOnConn(ctx context.Context, c *sql.Conn, messages []RequiredMessage,
	tr *core.Translator) ([]core.RequiredRouting, error) {
	topics, seen := []any{}, map[int64]bool{}
	for _, m := range messages {
		if m.TopicID != nil && !seen[*m.TopicID] {
			seen[*m.TopicID] = true
			topics = append(topics, *m.TopicID)
		}
	}
	if len(topics) == 0 {
		return nil, nil
	}
	rows, err := rowMap(ctx, c, "SELECT sd.sujet_id, s.slug, sd.depot_id, d.nom AS depot FROM sujet_depot sd "+
		"JOIN sujet s ON s.id=sd.sujet_id JOIN depot d ON d.id=sd.depot_id "+
		"WHERE sd.valide_au IS NULL AND d.valide_au IS NULL AND d.statut_routage<>'qualifie' "+
		"AND sd.sujet_id IN ("+placeHolders(len(topics))+") ORDER BY s.slug, sd.rang, sd.depot_id", topics...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	machines, err := routingMachinesOnConn(ctx, c, nil)
	if err != nil {
		return nil, err
	}
	agents, err := routingAgentsOnConn(ctx, c, nil)
	if err != nil {
		return nil, err
	}
	out := []core.RequiredRouting{}
	done := map[[2]int64]bool{}
	for _, row := range rows {
		key := [2]int64{mustInt(row, "sujet_id"), mustInt(row, "depot_id")}
		if done[key] {
			continue
		}
		done[key] = true
		repo := rowString(row, "depot")
		out = append(out, core.RequiredRouting{TopicID: key[0], Slug: rowString(row, "slug"), RepoID: key[1], Repo: repo,
			Gaps: core.RepoGaps(repo, routingMachinesOfID(machines, key[1]), routingAgentsOfID(agents, key[1]), tr)})
	}
	return out, nil
}
