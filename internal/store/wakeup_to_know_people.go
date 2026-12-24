// The people and the forgotten-things parts of the `to_know` block of `wakeup show` (ported from `_personnes`,
// `_oublis` and `_sujets_connus` in `services_brief.py`). Read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// toKnowPeople is `_personnes`: the cards of the first people of the situation, and the line saying how many
// were left out ("" when none).
func (d *DB) toKnowPeople(ctx context.Context, people []int64, tr *core.Translator) ([]core.Value, string, error) {
	shown, left := core.CutList(people, core.ToKnowMaxPeople)
	cut := ""
	if left > 0 {
		cut = core.MorePeopleCut(tr, left)
	}
	history, err := d.PersonHistoryMarkers(ctx, shown, nil)
	if err != nil {
		return nil, cut, err
	}
	cards := []core.Value{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, pid := range shown {
			card, ok, err := toKnowPersonCard(ctx, c, pid, history[pid], tr)
			if err != nil {
				return err
			}
			if ok {
				cards = append(cards, core.ToKnowPersonValue(card))
			}
		}
		return nil
	})
	return cards, cut, err
}

// toKnowPersonCard reads one card; false for an unknown person or the owner.
func toKnowPersonCard(ctx context.Context, c *sql.Conn, pid int64, markers map[string]string,
	tr *core.Translator) (core.ToKnowPerson, bool, error) {
	people, err := rowMap(ctx, c, "SELECT * FROM personne WHERE id=?", pid)
	if err != nil || len(people) == 0 || mustInt(people[0], "est_titulaire") != 0 {
		return core.ToKnowPerson{}, false, err
	}
	person := people[0]
	card := core.ToKnowPerson{ID: pid, Name: personNameOf(person), History: core.HistoryFields(markers)}
	view, err := rowMap(ctx, c, "SELECT fonction, organisation, confiance FROM v_index WHERE personne_id=?", pid)
	if err != nil {
		return card, false, err
	}
	if len(view) > 0 {
		card.Function, card.Organization = rowString(view[0], "fonction"), rowString(view[0], "organisation")
		card.Trust = rowString(view[0], "confiance")
	}
	facts, err := rowMap(ctx, c, "SELECT attribut, valeur, source FROM fait_personne WHERE personne_id=? AND "+
		"valide_au IS NULL ORDER BY attribut, id", pid)
	if err != nil {
		return card, false, err
	}
	recipient := make([]core.RecipientFact, 0, len(facts))
	for _, fact := range facts {
		recipient = append(recipient, core.RecipientFact{Attribute: rowString(fact, "attribut"),
			Value: rowString(fact, "valeur"), Source: rowString(fact, "source")})
		if source := rowString(fact, "source"); source == "suppose" || source == "deduit" {
			card.Uncertain = append(card.Uncertain, core.UncertainFactLine(tr, rowString(fact, "attribut"),
				rowString(fact, "valeur"), source))
		}
	}
	stated := core.StatedFactsOf(recipient, false, rowString(person, "slug"), tr)
	card.Instructions, card.StatedFacts = stated.Instructions, stated.Facts
	notes, err := rowMap(ctx, c, "SELECT texte FROM note WHERE objet_table='personne' AND objet_id=? AND "+
		"valide_au IS NULL AND "+unsealedNoteCondition("note")+" ORDER BY id DESC", pid)
	if err != nil {
		return card, false, err
	}
	if len(notes) > 0 {
		card.Note = core.NoteExcerpt(rowString(notes[0], "texte"))
		if len(notes) > 1 {
			card.MoreNotes = core.MoreNotesLine(tr, len(notes)-1, rowString(person, "slug"))
		}
	}
	return card, true, nil
}

// toKnowForgottenOnConn is `_oublis`: the topic, the unread files, the unlisted attachments and the missing
// ticket of the last message of the situation.
func (d *DB) toKnowForgottenOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, tr *core.Translator) ([]string, error) {
	m := sit.Message
	opts := core.ForgottenOptions{}
	if m != nil {
		id := mustInt(m, "id")
		opts.MessageID = &id
		rows, err := rowMap(ctx, c, "SELECT id FROM piece WHERE message_id=? AND lue_le IS NULL ORDER BY id", id)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			opts.Attachments = append(opts.Attachments, mustInt(row, "id"))
		}
		if opts.ToList, err = piecesToListNote(ctx, c, id, mustInt(m, "a_pieces") != 0, tr); err != nil {
			return nil, err
		}
	}
	sender := textPtr(m, "emetteur")
	fromOthers := m == nil || sender == nil || *sender == "autrui"
	opts.TopicAbsent = fromOthers && intPtr(m, "sujet_id") == nil
	if opts.TopicAbsent {
		var err error
		if opts.KnownTopics, err = d.toKnowTopicSlugs(ctx, c, sit); err != nil {
			return nil, err
		}
	}
	if fromOthers && m != nil {
		var err error
		if opts.TicketAbsent, err = isMessageTicketAbsent(ctx, c, m); err != nil {
			return nil, err
		}
	}
	return core.ForgottenNotes(tr, opts), nil
}

// toKnowTopicSlugs is `_sujets_connus`: the topics already seen in the conversation, then those of the first
// people, each once.
func (d *DB) toKnowTopicSlugs(ctx context.Context, c *sql.Conn, sit ToKnowSituation) ([]string, error) {
	slugs, seen := []string{}, map[string]bool{}
	take := func(rows []map[string]any) {
		for _, row := range rows {
			if slug := rowString(row, "slug"); !seen[slug] {
				seen[slug] = true
				slugs = append(slugs, slug)
			}
		}
	}
	if sit.Channel != nil {
		rows, err := rowMap(ctx, c, "SELECT s.slug FROM message m JOIN sujet s ON s.id=m.sujet_id WHERE m.canal_id=? AND "+d.reachTopicCondition("s")+" "+
			"GROUP BY s.id ORDER BY MAX(m.recu_le) DESC", mustInt(sit.Channel, "id"))
		if err != nil {
			return nil, err
		}
		take(rows)
	}
	first, _ := core.CutList(sit.People, core.ToKnowMaxPeople)
	for _, pid := range first {
		rows, err := rowMap(ctx, c, "SELECT s.slug FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
			"WHERE ps.personne_id=? AND ps.valide_au IS NULL AND "+d.reachTopicCondition("s")+" ORDER BY ps.id", pid)
		if err != nil {
			return nil, err
		}
		take(rows)
	}
	return slugs, nil
}
