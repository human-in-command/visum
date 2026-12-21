// The conversations of `brief --about` (`_discussion`, `_message` and `_suite_notee` of
// `assistant/services_propos.py` and `assistant/services_vues.py`): the last messages of each
// conversation, the passage that says the subject when they do not, and what was noted as a follow-up.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// briefMessageLine renders one message for the brief (`_message`): the beginning of what it says,
// without the quoted end (for `conversation_mail`) nor the secrets, falling back to the subject when
// empty after stripping any banner. words caps the length (0: the default); said, when set, shows
// the text around the place where it holds.
func briefMessageLine(ctx context.Context, c *sql.Conn, row map[string]any, channelType string, words int, said func(string) bool, loc *time.Location, tr *core.Translator) (BriefMessageLine, error) {
	body := rowString(row, "corps_texte")
	if body != "" {
		if channelType == "" {
			channelRow, err := oneRow(ctx, c, "SELECT type FROM canal WHERE id=?", mustInt(row, "canal_id"))
			if err != nil {
				return BriefMessageLine{}, err
			}
			if channelRow != nil {
				channelType = rowString(channelRow, "type")
			}
		}
		if channelType == "conversation_mail" { //nolint:misspell // stored channel type, shared with Python
			var err error
			body, err = readableBodyOnConn(ctx, c, row, body)
			if err != nil {
				return BriefMessageLine{}, err
			}
		}
	}
	text := core.StripBanner(body)
	if text == "" {
		text = rowString(row, "objet")
	}
	text = core.MaskSecrets(core.ReadableSearchText(text))
	limit := core.ViewWords
	if fromOwnerRow(row) {
		limit = core.ViewOwnerWords
	}
	if words <= 0 {
		words = core.ViewWords
	}
	words = min(words, limit)
	excerpt := core.FirstWords(text, words)
	if said != nil {
		excerpt = core.WordsAround(text, said, words)
	}
	line := BriefMessageLine{ID: mustInt(row, "id"), Author: briefAuthorLabel(row, tr), Excerpt: excerpt}
	if parsed, perr := core.ParseUTC(rowString(row, "recu_le")); perr == nil {
		line.AtLocal = core.LocalISO(parsed, loc)
	}
	return line, nil
}

// messageLine is one message in brief (`_message`): the beginning of what it says, without the quoted
// end nor the secrets. words caps the length (0: the default); said, when set, shows the text around the
// place where it holds.
func (r *aboutRun) messageLine(id int64, words int, said func(string) bool) (AboutMessage, error) {
	row, err := oneRow(r.ctx, r.c, readableMessageByIDSQL(), id)
	if err != nil || row == nil {
		return AboutMessage{}, err
	}
	line, err := briefMessageLine(r.ctx, r.c, row, r.scope.channels[mustInt(row, "canal_id")].Type, words, said, r.opts.Location, r.opts.Translator)
	if err != nil {
		return AboutMessage{}, err
	}
	return AboutMessage(line), nil
}

// fromOwnerRow is `_du_titulaire`: the owner's own message, or the agent's in their name.
func fromOwnerRow(row map[string]any) bool {
	if mustInt(row, "de_titulaire") != 0 {
		return true
	}
	switch rowString(row, "emetteur") {
	case "titulaire", "assistant", "assistant_presume":
		return true
	}
	return false
}

// readableBodyOnConn is `corps_lisible` of a mail: only the new part when its end surely repeats an
// earlier mail of the conversation.
func readableBodyOnConn(ctx context.Context, c *sql.Conn, row map[string]any, body string) (string, error) {
	rows, err := rowMap(ctx, c, "SELECT id, objet, corps_texte FROM message WHERE canal_id=? AND id<>? AND recu_le<? "+
		"ORDER BY recu_le DESC LIMIT 50", mustInt(row, "canal_id"), mustInt(row, "id"), rowString(row, "recu_le"))
	if err != nil {
		return "", err
	}
	precedents := make([]core.QuotedPrecedent, 0, len(rows))
	for _, precedent := range rows {
		precedents = append(precedents, core.QuotedPrecedent{
			ID: mustInt(precedent, "id"), Subject: rowString(precedent, "objet"), Body: rowString(precedent, "corps_texte"),
		})
	}
	readable, _ := readableBody(body, rowString(row, "objet"), precedents)
	return readable, nil
}

// discussion is one conversation shown (`_discussion`), nil when it holds no message of anyone.
func (r *aboutRun) discussion(id int64, atCore bool, found aboutFound, sure bool) (*AboutDiscussion, error) {
	rows, err := rowMap(r.ctx, r.c, "SELECT id FROM message WHERE canal_id=? AND emetteur IS NOT NULL AND "+unsealedMessageCondition("message")+" "+
		"ORDER BY recu_le DESC, id DESC LIMIT ?", id, core.AboutHistoryMessages)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = mustInt(row, "id")
	}
	channel := r.scope.channels[id]
	count, words := core.AboutMessagesMany, core.AboutWordsMany
	if atCore {
		count, words = core.AboutMessagesFew, core.ViewWords
	}
	shown := ids[:min(count, len(ids))]
	messages := make([]AboutMessage, 0, len(shown))
	for i := len(shown) - 1; i >= 0; i-- {
		line, lerr := r.messageLine(shown[i], words, r.said)
		if lerr != nil {
			return nil, lerr
		}
		messages = append(messages, line)
	}
	title := ""
	if channel.Title != nil {
		title = *channel.Title
	}
	discussion := &AboutDiscussion{
		Conversation: id, Title: channel.Title, Messages: messages, LastWord: messages[len(messages)-1].Author,
		State: r.states[id], Uncertain: !sure && !r.said(title),
	}
	if channel.SpaceID != nil {
		space, serr := oneRow(r.ctx, r.c, "SELECT nom FROM espace WHERE id=?", *channel.SpaceID)
		if serr != nil {
			return nil, serr
		}
		if space != nil {
			discussion.Space = rowString(space, "nom")
		}
	}
	if err := r.followNote(discussion, ids); err != nil {
		return nil, err
	}
	return discussion, r.passage(discussion, shown, found, sure, title)
}

// passage adds what says the subject when the messages shown do not (`_discussion`).
func (r *aboutRun) passage(discussion *AboutDiscussion, shown []int64, found aboutFound, sure bool, title string) error {
	shownSet := map[int64]bool{}
	for _, id := range shown {
		shownSet[id] = true
	}
	var hit *aboutSaid
	for i := range found.said {
		if found.said[i].channel == discussion.Conversation {
			hit = &found.said[i]
			break
		}
	}
	seen := false
	for _, m := range discussion.Messages {
		seen = seen || r.said(m.Excerpt)
	}
	if !seen && r.said(title) {
		for _, m := range found.said {
			seen = seen || shownSet[m.id]
		}
	}
	switch {
	case hit != nil && (r.personID == 0 || !sure) && !seen:
		line, err := r.messageLine(hit.id, 0, nil)
		if err != nil {
			return err
		}
		line.Excerpt = core.WordsAround(hit.passage, r.said, core.ViewOwnerWords)
		discussion.Passage = &line
	case r.personID != 0 && sure:
		row, err := oneRow(r.ctx, r.c, "SELECT id FROM message WHERE canal_id=? AND auteur_personne_id=? AND "+unsealedMessageCondition("message")+" "+
			"ORDER BY recu_le DESC, id DESC LIMIT 1", discussion.Conversation, r.personID)
		if err != nil || row == nil || shownSet[mustInt(row, "id")] {
			return err
		}
		line, err := r.messageLine(mustInt(row, "id"), 0, nil)
		if err != nil {
			return err
		}
		discussion.Passage = &line
	}
	return nil
}

// followNote is what was noted about these messages (`_suite_notee`): the follow-up to do and the ticket.
func (r *aboutRun) followNote(discussion *AboutDiscussion, ids []int64) error {
	for _, id := range ids {
		history, err := oneRow(r.ctx, r.c, "SELECT apres FROM historique WHERE table_nom='message' AND ligne_id=? "+
			"AND champ='suite' ORDER BY id DESC LIMIT 1", id)
		if err != nil {
			return err
		}
		if history == nil || rowString(history, "apres") == "" {
			continue
		}
		journal, err := oneRow(r.ctx, r.c, "SELECT titre, ticket FROM journal WHERE id=?", rowString(history, "apres"))
		if err != nil {
			return err
		}
		if journal != nil {
			discussion.ToDo = textPtr(journal, "titre")
			if discussion.ToDo == nil {
				empty := ""
				discussion.ToDo = &empty
			}
		}
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	ticket, err := oneRow(r.ctx, r.c, "SELECT ticket FROM journal WHERE ticket IS NOT NULL AND message_id IN ("+marks+
		") ORDER BY id DESC LIMIT 1", args...)
	if err != nil {
		return err
	}
	if ticket == nil {
		ticket, err = oneRow(r.ctx, r.c, "SELECT valeur AS ticket FROM lien WHERE objet_table='message' AND "+
			"systeme IN ('tracker','forge') AND objet_id IN ("+marks+") ORDER BY id DESC LIMIT 1", args...)
		if err != nil {
			return err
		}
	}
	if ticket != nil {
		value := rowString(ticket, "ticket")
		discussion.Ticket = &value
	}
	return nil
}
