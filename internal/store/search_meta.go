// Excerpts have their secrets masked. A missing object or a rule no longer in force answers no metadata: the
// result is skipped.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// searchExcerptMaxRunes is how many characters of the source are masked before the excerpt is cut
// (`AVANT_MASQUE` of the reference): a secret cut by the excerpt limit itself never leaks.
const searchExcerptMaxRunes = 2000

const searchPassageExcerptChars = 350

const searchExcerptChars = 200

type searchInterlocutor struct {
	ID   int64
	Name *string
}

type SearchMeta struct {
	Date       *string
	Person     *string
	PersonID   *int64
	Channel    *string
	Sender     *string
	Agent      bool
	State      *string
	Answer     *string
	Attachment *string
	MessageID  *int64
	Author     *string
	RuleSource *string
	NoteAuthor *string
	Excerpt    *string
	Link       *string

	interlocutors []searchInterlocutor
}

// Secrets are masked before the excerpt is cut, so that a cut never leaves part of one.
func searchExcerpt(text string) string {
	readable := core.ReadableSearchText(text)
	readable = searchTextPrefix(readable, searchExcerptMaxRunes)
	return core.PreviewText(core.MaskSecrets(readable), searchExcerptChars)
}

// The passage before is read with this one, so that a secret whose label ends one and whose value starts the
// other is still hidden.
func searchPassageExcerpt(doc core.IndexedDocument, rank int) string {
	if rank < 0 {
		return ""
	}
	passages := core.PassageTexts(doc)
	if rank >= len(passages) {
		return ""
	}
	separator := "\u2029"
	join := func(text string) string {
		return strings.ReplaceAll(core.ReadableSearchText(text), separator, " ")
	}
	previous := ""
	if rank > 0 {
		previous = join(passages[rank-1])
	}
	masked := core.MaskSecrets(previous + separator + join(passages[rank]))
	parts := strings.SplitN(masked, separator, 2)
	text := parts[len(parts)-1]
	return core.PreviewText(text, searchPassageExcerptChars)
}

func searchMetaDate(row map[string]any, column string, loc *time.Location) *string {
	return localPtr(rowTextValue(row, column), loc)
}

func searchLinkText(link string) *string { return &link }

func noteLinkTable(table string) string {
	switch table {
	case "personne":
		return "person"
	case "piece":
		return "attachment"
	case "dossier":
		return "case"
	case "sujet":
		return "topic"
	case "evenement":
		return "event"
	case "journal":
		return "log"
	case "proposition":
		return "proposal"
	default:
		return table
	}
}

// nil when the object is not there or, for a rule, no longer in force: the caller skips the result.
func (d *DB) SearchMeta(ctx context.Context, key core.SearchKey, loc *time.Location) (*SearchMeta, error) {
	var meta *SearchMeta
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		meta, qerr = d.searchMetaOnConn(ctx, c, key, loc)
		return qerr
	})
	if err != nil {
		return nil, fmt.Errorf("read the metadata of %s %d: %w", key.Table, key.ID, err)
	}
	return meta, nil
}

func (d *DB) searchMetaOnConn(ctx context.Context, c *sql.Conn, key core.SearchKey, loc *time.Location) (*SearchMeta, error) {
	switch key.Table {
	case "message":
		return d.searchMessageMeta(ctx, c, key.ID, loc)
	case "personne":
		return searchPersonMeta(ctx, c, key.ID, loc)
	case "sujet":
		return searchTopicMeta(ctx, c, key.ID, loc)
	case "dossier":
		return searchCaseMeta(ctx, c, key.ID, loc)
	case "rule", "note":
		return d.searchObjectMeta(ctx, c, key, loc)
	case "journal":
		return searchLogMeta(ctx, c, key.ID, loc)
	case "proposition":
		return searchProposalMeta(ctx, c, key.ID, loc)
	case "evenement":
		return searchEventMeta(ctx, c, key.ID, loc)
	default:
		return nil, nil
	}
}

func searchJoinedExcerpt(row map[string]any, columns ...string) string {
	parts := []string{}
	for _, column := range columns {
		if value := rowTextValue(row, column); value != "" {
			parts = append(parts, value)
		}
	}
	return searchExcerpt(strings.Join(parts, " · "))
}

func searchPersonMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c, searchMetaPersonSQL, id)
	if err != nil || row == nil {
		return nil, err
	}
	meta := &SearchMeta{
		Date:     searchMetaDate(row, "derniere_interaction", loc),
		Person:   rowTextPtr(row, "nom"),
		PersonID: &id,
		Link:     searchLinkText("person show " + strconv.FormatInt(id, 10)),
	}
	excerpt := searchJoinedExcerpt(row, "nom", "fonction", "organisation")
	meta.Excerpt = &excerpt
	return meta, nil
}

func searchTopicMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM sujet WHERE id=?", id)
	if err != nil || row == nil {
		return nil, err
	}
	excerpt := searchExcerpt(rowTextValue(row, "libelle"))
	return &SearchMeta{
		Date:    searchMetaDate(row, "cree_le", loc),
		Excerpt: &excerpt,
		Link:    searchLinkText("topic list (slug " + rowTextValue(row, "slug") + ")"),
	}, nil
}

func searchCaseMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM dossier WHERE id=? AND "+unsealedCaseCondition("dossier"), id)
	if err != nil || row == nil {
		return nil, err
	}
	excerpt := searchExcerpt(rowTextValue(row, "titre") + " (" + core.StateWord(rowTextValue(row, "etat")) + ")")
	return &SearchMeta{
		Date:    searchMetaDate(row, "cree_le", loc),
		Excerpt: &excerpt,
		Link:    searchLinkText("case show " + strconv.FormatInt(id, 10)),
	}, nil
}

func (d *DB) searchObjectMeta(ctx context.Context, c *sql.Conn, key core.SearchKey, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c, searchMetaObjectSQL(key.Table), key.ID)
	if err != nil || row == nil {
		return nil, err
	}
	if key.Table == "rule" {
		return d.searchRuleMeta(ctx, c, row, key.ID, loc)
	}
	return d.searchNoteMeta(ctx, c, row, key.ID, loc)
}

func searchLogMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM journal WHERE id=? AND "+unsealedJournalCondition("journal"), id)
	if err != nil || row == nil {
		return nil, err
	}
	excerpt := searchJoinedExcerpt(row, "titre", "texte")
	return &SearchMeta{
		Date:     searchMetaDate(row, "le", loc),
		Excerpt:  &excerpt,
		Link:     searchLinkText("log list"),
		PersonID: optIntPtr(row, "personne_id"),
	}, nil
}

func searchProposalMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c,
		"SELECT p.*, (SELECT reponse FROM reponse_titulaire WHERE proposition_id=p.id ORDER BY id DESC LIMIT 1) AS reponse, "+ //nolint:misspell // SQL names shared with Python
			"(SELECT texte_final FROM reponse_titulaire WHERE proposition_id=p.id ORDER BY id DESC LIMIT 1) AS texte_final "+
			"FROM proposition p WHERE id=? AND "+unsealedProposalCondition("p"), id)
	if err != nil || row == nil {
		return nil, err
	}
	excerpt := searchExcerpt(shownTextOf(row))
	return &SearchMeta{
		Date:    searchMetaDate(row, "cree_le", loc),
		Person:  rowTextPtr(row, "destinataires"),
		State:   rowTextPtr(row, "etat"),
		Answer:  rowTextPtr(row, "reponse"), //nolint:misspell // SQL name shared with Python
		Excerpt: &excerpt,
		Link:    searchLinkText("proposal show " + strconv.FormatInt(id, 10)),
	}, nil
}

func searchEventMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM evenement WHERE id=?", id)
	if err != nil || row == nil {
		return nil, err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	if closed, err := seal.closesOnConn(ctx, c, id); err != nil || closed {
		return nil, err
	}
	excerpt := searchExcerpt(rowTextValue(row, "sujet"))
	return &SearchMeta{
		Date:    searchMetaDate(row, "debut", loc),
		Person:  rowTextPtr(row, "organisateur_nom"),
		Excerpt: &excerpt,
		Link:    searchLinkText("agenda list"),
	}, nil
}

const lastInteractionMessageFilter = "COALESCE(emetteur,'') NOT IN ('assistant','assistant_presume')"

func personLastInteractionExpr(personIDExpr, messageExtraCond string) string {
	return "(SELECT MAX(le) FROM (SELECT le FROM journal WHERE personne_id=" + personIDExpr + " AND type='interaction'" +
		" UNION ALL SELECT j.le FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id WHERE jp.personne_id=" + personIDExpr +
		" UNION ALL SELECT recu_le FROM message WHERE auteur_personne_id=" + personIDExpr + messageExtraCond +
		" AND " + lastInteractionMessageFilter + "))"
}

// The last interaction is read for this person alone: through v_index, SQLite works it out for everybody first.
var searchMetaPersonSQL = "SELECT p.nom," +
	" (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction," +
	" (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation," +
	" " + personLastInteractionExpr("p.id", " AND p.scelle_le IS NULL") + " AS derniere_interaction" +
	" FROM personne p WHERE p.id=? AND p.archive_le IS NULL"

func (d *DB) searchMessageMeta(ctx context.Context, c *sql.Conn, id int64, loc *time.Location) (*SearchMeta, error) {
	row, err := oneRow(ctx, c,
		"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id=? AND "+unsealedMessageCondition("m"), id)
	if err != nil || row == nil {
		return nil, err
	}
	source := core.StripBanner(rowTextValue(row, "corps_texte"))
	if source == "" {
		source = rowTextValue(row, "objet")
	}
	excerpt := searchExcerpt(source)
	sender := rowTextPtr(row, "emetteur")
	meta := &SearchMeta{
		Date:     searchMetaDate(row, "recu_le", loc),
		Person:   rowTextPtr(row, "auteur_nom"),
		PersonID: optIntPtr(row, "auteur_personne_id"),
		Channel:  rowTextPtr(row, "canal_titre"),
		Sender:   sender,
		Agent:    sender != nil && (*sender == "assistant" || *sender == "assistant_presume"),
		Excerpt:  &excerpt,
		Link:     searchLinkText("message show " + strconv.FormatInt(id, 10)),
	}
	if rowTextValue(row, "emetteur") == "autrui" && meta.PersonID != nil {
		meta.interlocutors = append(meta.interlocutors,
			searchInterlocutor{ID: *meta.PersonID, Name: meta.Person})
		return meta, nil
	}
	if rowTextValue(row, "canal_type") == "chat_1a1" {
		rows, qerr := rowMap(ctx, c,
			"SELECT cm.personne_id, pe.nom FROM canal_membre cm JOIN personne pe ON pe.id=cm.personne_id "+
				"WHERE cm.canal_id=? AND pe.est_titulaire=0 AND pe.archive_le IS NULL",
			rowIntValue(row, "canal_id"))
		if qerr != nil {
			return nil, qerr
		}
		for _, member := range rows {
			meta.interlocutors = append(meta.interlocutors, searchInterlocutor{
				ID: rowIntValue(member, "personne_id"), Name: rowTextPtr(member, "nom"),
			})
		}
	}
	return meta, nil
}

func (d *DB) searchRuleMeta(ctx context.Context, c *sql.Conn, row map[string]any, id int64, loc *time.Location) (*SearchMeta, error) {
	if rowTextValue(row, "retiree_le") != "" {
		return nil, nil
	}
	if finLe := rowTextValue(row, "fin_le"); finLe != "" && finLe <= d.nowISO() {
		return nil, nil
	}
	excerpt := searchExcerpt(rowTextValue(row, "texte"))
	meta := &SearchMeta{
		Date:       searchMetaDate(row, "cree_le", loc),
		RuleSource: rowTextPtr(row, "source"),
		Excerpt:    &excerpt,
		Link:       searchLinkText("rule show " + strconv.FormatInt(id, 10)),
	}
	targets, err := rowMap(ctx, c,
		"SELECT p.id, p.nom FROM rule_target t JOIN personne p ON p.id=t.personne_id WHERE t.rule_id=?", id)
	if err != nil {
		return nil, err
	}
	if len(targets) == 1 {
		targetID := rowIntValue(targets[0], "id")
		meta.Person = rowTextPtr(targets[0], "nom")
		meta.PersonID = &targetID
	}
	return meta, nil
}

// A note is hidden when it targets a sealed person or conversation, a sealed-only case, or a missing or sealed
// message or attachment (#695).
func searchMetaObjectSQL(table string) string {
	query := "SELECT * FROM " + table + " WHERE id=?"
	if table == "note" {
		query += " AND " + unsealedNoteCondition("note")
	}
	return query
}

func (d *DB) searchNoteMeta(ctx context.Context, c *sql.Conn, row map[string]any, id int64, loc *time.Location) (*SearchMeta, error) {
	excerpt := searchExcerpt(rowTextValue(row, "texte"))
	meta := &SearchMeta{
		Date:       searchMetaDate(row, "cree_le", loc),
		NoteAuthor: rowTextPtr(row, "auteur"),
		Excerpt:    &excerpt,
		Link: searchLinkText("note list --on " + noteLinkTable(rowTextValue(row, "objet_table")) +
			":" + strconv.FormatInt(rowIntValue(row, "objet_id"), 10)),
	}
	switch rowTextValue(row, "objet_table") {
	case "personne":
		ownerID := rowIntValue(row, "objet_id")
		person, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", ownerID)
		if err != nil {
			return nil, err
		}
		if person != nil {
			meta.Person = rowTextPtr(person, "nom")
		}
		meta.PersonID = &ownerID
	case "piece":
		// The message holds the real attachment: its author stands as the note author.
		piece, err := oneRow(ctx, c,
			"SELECT p.nom, p.message_id, m.auteur_nom, m.auteur_personne_id FROM piece p "+
				"JOIN message m ON m.id=p.message_id WHERE p.id=? AND "+unsealedMessageCondition("m"), rowIntValue(row, "objet_id"))
		if err != nil {
			return nil, err
		}
		if piece == nil {
			// The attachment's message is sealed or gone: the note says something about a sealed person,
			// the whole result is skipped (#695) rather than excerpting the note text.
			return nil, nil
		}
		meta.Attachment = rowTextPtr(piece, "nom")
		messageID := rowIntValue(piece, "message_id")
		meta.MessageID = &messageID
		meta.Author = rowTextPtr(piece, "auteur_nom")
		meta.Person = rowTextPtr(piece, "auteur_nom")
		meta.PersonID = optIntPtr(piece, "auteur_personne_id")
		meta.Link = searchLinkText("message show " + strconv.FormatInt(messageID, 10))
	}
	return meta, nil
}
