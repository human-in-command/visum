//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const aboutMessageCols = "id, canal_id, recu_le, objet, corps_texte, de_titulaire, emetteur, auteur_nom, auteur_mail"

// The text carries neither the quoted end (for `conversation_mail`) nor the secrets; the subject stands in
// when nothing is left. words 0 is the default length.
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

// Without the quoted end nor the secrets; words 0 is the default length.
func (r *aboutRun) messageLineFromRow(row map[string]any, words int, said func(string) bool) (AboutMessage, error) {
	if row == nil {
		return AboutMessage{}, nil
	}
	line, err := briefMessageLine(r.ctx, r.c, row, r.scope.channels[mustInt(row, "canal_id")].Type, words, said, r.opts.Location, r.opts.Translator)
	if err != nil {
		return AboutMessage{}, err
	}
	return AboutMessage(line), nil
}

// The agent's message in the owner's name counts as the owner's.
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

// nil when the conversation holds no message of anyone.
func (r *aboutRun) discussion(id int64, atCore bool, found aboutFound, sure bool) (*AboutDiscussion, error) {
	rows, err := rowMap(r.ctx, r.c, "SELECT "+aboutMessageCols+" FROM message WHERE canal_id=? AND emetteur IS NOT NULL AND "+unsealedMessageCondition("message")+" "+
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
	shownCount := min(count, len(ids))
	shown := ids[:shownCount]
	messages := make([]AboutMessage, 0, shownCount)
	for i := shownCount - 1; i >= 0; i-- {
		line, lerr := r.messageLineFromRow(rows[i], words, r.said)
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
	space, serr := r.spaceName(channel.SpaceID)
	if serr != nil {
		return nil, serr
	}
	discussion.Space = space
	if err := r.followNote(discussion, ids); err != nil {
		return nil, err
	}
	return discussion, r.passage(discussion, shown, found, sure, title)
}

func (r *aboutRun) spaceName(spaceID *int64) (string, error) {
	if spaceID == nil {
		return "", nil
	}
	if !r.spacesLoaded {
		names, err := r.loadSpaceNames()
		if err != nil {
			return "", err
		}
		r.spacesLoaded, r.spaceNames = true, names
	}
	return r.spaceNames[*spaceID], nil
}

func (r *aboutRun) loadSpaceNames() (names map[int64]string, err error) {
	rows, err := r.c.QueryContext(r.ctx, "SELECT id, nom FROM espace")
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	names = map[int64]string{}
	for rows.Next() {
		var id int64
		var name sql.NullString
		if scanErr := rows.Scan(&id, &name); scanErr != nil {
			return nil, scanErr
		}
		names[id] = name.String
	}
	return names, rows.Err()
}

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
		line, err := r.messageLineFromRow(r.resultRows[hit.id], 0, nil)
		if err != nil {
			return err
		}
		line.Excerpt = core.WordsAround(hit.passage, r.said, core.ViewOwnerWords)
		discussion.Passage = &line
	case r.personID != 0 && sure:
		row, err := oneRow(r.ctx, r.c, "SELECT "+aboutMessageCols+" FROM message WHERE canal_id=? AND auteur_personne_id=? AND "+unsealedMessageCondition("message")+" "+
			"ORDER BY recu_le DESC, id DESC LIMIT 1", discussion.Conversation, r.personID)
		if err != nil || row == nil || shownSet[mustInt(row, "id")] {
			return err
		}
		line, err := r.messageLineFromRow(row, 0, nil)
		if err != nil {
			return err
		}
		discussion.Passage = &line
	}
	return nil
}

func (r *aboutRun) followNote(discussion *AboutDiscussion, ids []int64) error {
	if err := r.followToDo(discussion, ids); err != nil {
		return err
	}
	marks := placeHolders(len(ids))
	args := intArgs(ids)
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

func (r *aboutRun) followToDo(discussion *AboutDiscussion, ids []int64) error {
	latest, err := r.latestFollowAfter(ids)
	if err != nil {
		return err
	}
	journalIDs := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		jid, ok := followJournalID(latest[id])
		if ok && !seen[jid] {
			seen[jid] = true
			journalIDs = append(journalIDs, jid)
		}
	}
	if len(journalIDs) == 0 {
		return nil
	}
	titles, err := r.journalTitles(journalIDs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		jid, ok := followJournalID(latest[id])
		if !ok {
			continue
		}
		if title, found := titles[jid]; found {
			value := title
			discussion.ToDo = &value
		}
	}
	return nil
}

func (r *aboutRun) latestFollowAfter(ids []int64) (latest map[int64]string, err error) {
	rows, err := r.c.QueryContext(r.ctx,
		"SELECT ligne_id, apres FROM historique WHERE table_nom='message' AND champ='suite' "+
			"AND ligne_id IN ("+placeHolders(len(ids))+") ORDER BY id DESC", intArgs(ids)...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	latest = map[int64]string{}
	for rows.Next() {
		var lineID int64
		var after sql.NullString
		if scanErr := rows.Scan(&lineID, &after); scanErr != nil {
			return nil, scanErr
		}
		if _, seen := latest[lineID]; !seen {
			latest[lineID] = after.String
		}
	}
	return latest, rows.Err()
}

func (r *aboutRun) journalTitles(ids []int64) (titles map[int64]string, err error) {
	titles = map[int64]string{}
	rows, err := r.c.QueryContext(r.ctx,
		"SELECT id, titre FROM journal WHERE id IN ("+placeHolders(len(ids))+")", intArgs(ids)...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var id int64
		var title sql.NullString
		if scanErr := rows.Scan(&id, &title); scanErr != nil {
			return nil, scanErr
		}
		titles[id] = title.String
	}
	return titles, rows.Err()
}

func followJournalID(after string) (int64, bool) {
	trimmed := strings.TrimSpace(after)
	if trimmed == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}
