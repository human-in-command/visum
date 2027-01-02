// Read only: what the reference indexes on the fly is left to the next indexing pass,
// so the history journal never moves under a search.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"maps"

	"github.com/human-in-command/visum/internal/core"
)

type searchDocAdmitter func(key core.SearchKey) bool

func (d *DB) loadSearchFicheDocuments(ctx context.Context, c *sql.Conn, types []string, admitted searchDocAdmitter) (map[core.SearchKey]core.IndexedDocument, error) {
	docs := map[core.SearchKey]core.IndexedDocument{}
	for _, table := range types {
		if err := d.loadSearchFicheType(ctx, c, table, admitted, docs); err != nil {
			return nil, err
		}
	}
	return docs, nil
}

func (d *DB) loadSearchFicheType(ctx context.Context, c *sql.Conn, table string, admitted searchDocAdmitter, docs map[core.SearchKey]core.IndexedDocument) error {
	load := func(build searchDocBuilder, query string, args ...any) error {
		return loadSearchRowDocuments(ctx, c, admitted, docs, build, query, args...)
	}
	switch table {
	case "personne":
		return d.loadSearchPersonDocuments(ctx, c, admitted, docs)
	case "sujet":
		return load(searchTopicDocument, "SELECT id, libelle, mots_cles FROM sujet ORDER BY id")
	case "dossier":
		return load(searchCaseDocument, searchFicheCaseSQL())
	case "rule":
		return load(searchRuleDocument,
			"SELECT id, texte FROM rule WHERE retiree_le IS NULL AND (fin_le IS NULL OR fin_le>?) ORDER BY id",
			d.nowISO())
	case "note":
		return load(searchNoteDocument, searchFicheNoteSQL())
	case "journal":
		return load(searchLogDocument, searchFicheJournalSQL())
	case "proposition":
		proposals, err := d.loadSearchProposalDocuments(ctx, c, admitted)
		if err != nil {
			return err
		}
		maps.Copy(docs, proposals)
	case "evenement":
		return loadSearchEventDocuments(ctx, c, admitted, docs)
	}
	return nil
}

type searchDocBuilder func(row map[string]any) (core.IndexedDocument, bool)

func addSearchDocument(docs map[core.SearchKey]core.IndexedDocument, admitted searchDocAdmitter, doc core.IndexedDocument, ok bool) {
	if !ok {
		return
	}
	key := core.SearchKey{Table: doc.Table, ID: doc.ID}
	if admitted(key) {
		docs[key] = doc
	}
}

func loadSearchRowDocuments(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter, docs map[core.SearchKey]core.IndexedDocument, build searchDocBuilder, query string, args ...any) error {
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return err
	}
	for _, row := range rows {
		doc, ok := build(row)
		addSearchDocument(docs, admitted, doc, ok)
	}
	return nil
}

func searchTopicDocument(row map[string]any) (core.IndexedDocument, bool) {
	return core.TopicDocument(rowIntValue(row, "id"), rowTextValue(row, "libelle"), rowTextValue(row, "mots_cles"))
}

func searchCaseDocument(row map[string]any) (core.IndexedDocument, bool) {
	return core.CaseDocument(rowIntValue(row, "id"), rowTextValue(row, "titre"), rowTextValue(row, "sujet_libelle"))
}

func searchRuleDocument(row map[string]any) (core.IndexedDocument, bool) {
	return core.RuleDocument(rowIntValue(row, "id"), rowTextValue(row, "texte"))
}

func searchNoteDocument(row map[string]any) (core.IndexedDocument, bool) {
	return core.NoteDocument(rowIntValue(row, "id"), rowTextValue(row, "piece"), rowTextValue(row, "texte"))
}

func searchLogDocument(row map[string]any) (core.IndexedDocument, bool) {
	return core.LogDocument(rowIntValue(row, "id"), rowTextValue(row, "titre"), rowTextValue(row, "texte"))
}

type searchEventRow struct {
	id        int64
	subject   string
	organizer string
}

func loadSearchEventDocuments(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter, docs map[core.SearchKey]core.IndexedDocument) error {
	events, err := loadAdmittedSearchEvents(ctx, c, admitted)
	if err != nil || len(events) == 0 {
		return err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return err
	}
	if err := seal.loadOnConn(ctx, c); err != nil {
		return err
	}
	for _, ev := range events {
		closed, err := seal.closesOnConn(ctx, c, ev.id)
		if err != nil {
			return err
		}
		if closed {
			continue // a closed event is found by nothing it says
		}
		doc, ok := core.EventDocument(ev.id, ev.subject, ev.organizer)
		addSearchDocument(docs, admitted, doc, ok)
	}
	return nil
}

func loadAdmittedSearchEvents(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter) (events []searchEventRow, err error) {
	rows, err := c.QueryContext(ctx, "SELECT id, sujet, organisateur_nom FROM evenement WHERE annule=0 ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id int64
		var subject, organizer sql.NullString
		if err := rows.Scan(&id, &subject, &organizer); err != nil {
			return nil, err
		}
		if !admitted(core.SearchKey{Table: "evenement", ID: id}) {
			continue
		}
		events = append(events, searchEventRow{id: id, subject: subject.String, organizer: organizer.String})
	}
	return events, rows.Err()
}

// Sealed-only cases are hidden (#695): their titles exist solely for sealed persons.
func searchFicheCaseSQL() string {
	return "SELECT d.id, d.titre, s.libelle AS sujet_libelle FROM dossier d LEFT JOIN sujet s ON s.id=d.sujet_id " +
		"WHERE " + unsealedCaseCondition("d") + " ORDER BY d.id"
}

// Hidden (#695): notes on sealed persons, sealed conversations, sealed-only cases, or missing or sealed
// messages or attachments, dangling notes included.
func searchFicheNoteSQL() string {
	return "SELECT n.id, n.texte, p.nom AS piece FROM note n LEFT JOIN piece p ON n.objet_table='piece' AND p.id=n.objet_id " +
		"WHERE n.valide_au IS NULL AND " + unsealedNoteCondition("n") + " ORDER BY n.id"
}

// Sealed log entries are hidden (#695).
func searchFicheJournalSQL() string {
	return "SELECT id, titre, texte FROM journal WHERE " + unsealedJournalCondition("journal") + " ORDER BY id"
}

// Proposals already collected as messages are left out: their message is searched instead.
func (d *DB) loadSearchProposalDocuments(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter) (map[core.SearchKey]core.IndexedDocument, error) {
	rows, err := rowMap(ctx, c, searchProposalVersionsSQL())
	if err != nil {
		return nil, err
	}
	versions := make([]core.ProposalVersion, 0, len(rows))
	byID := map[int64]map[string]any{}
	for _, row := range rows {
		id := rowIntValue(row, "id")
		byID[id] = row
		versions = append(versions, core.ProposalVersion{
			ID:        id,
			ChannelID: rowIntValue(row, "canal_id"),
			MessageID: optIntPtr(row, "message_id"),
			Text:      shownTextOf(row),
			Sent:      rowIntValue(row, "envoyee") != 0,
		})
	}
	out := map[core.SearchKey]core.IndexedDocument{}
	for _, version := range core.LatestProposalVersions(versions) {
		row := byID[version.ID]
		if row == nil || rowIntValue(row, "collectee") != 0 {
			continue
		}
		doc, ok := core.ProposalDocument(version.ID, rowTextValue(row, "destinataires"), shownTextOf(row))
		if !ok {
			continue
		}
		key := core.SearchKey{Table: doc.Table, ID: doc.ID}
		if admitted(key) {
			out[key] = doc
		}
	}
	return out, nil
}

// Proposals of sealed conversations or sealed messages are hidden (#695).
func searchProposalVersionsSQL() string {
	return "WITH collected(proposition_id) AS MATERIALIZED (" +
		"SELECT DISTINCT e.proposition_id FROM envoi e CROSS JOIN message m ON m.ref_message=e.ref_message AND m.canal_id=e.canal_id " +
		"WHERE e.proposition_id IS NOT NULL AND e.simule=0) " +
		"SELECT p.id, p.destinataires, p.texte, r.reponse, r.texte_final, p.message_id, p.canal_id, p.etat='envoyee' AS envoyee, " +
		"col.proposition_id IS NOT NULL AS collectee " +
		"FROM proposition p LEFT JOIN (SELECT proposition_id AS answered_id, reponse, texte_final, MAX(id) FROM reponse_titulaire " +
		"GROUP BY proposition_id) r ON r.answered_id=p.id " +
		"LEFT JOIN collected col ON col.proposition_id=p.id " +
		"WHERE p.texte IS NOT NULL AND p.action<>'rien' AND " + unsealedProposalCondition("p") + " ORDER BY p.id"
}

func (d *DB) loadSearchPersonDocuments(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter, docs map[core.SearchKey]core.IndexedDocument) error {
	parts, err := d.loadSearchPersonParts(ctx, c)
	if err != nil {
		return err
	}
	people, err := rowMap(ctx, c,
		"SELECT id, nom, "+d.shownColumn("nature", "id", "'humain'")+" AS nature FROM personne "+
			"WHERE archive_le IS NULL AND fusionnee_dans_id IS NULL ORDER BY id")
	if err != nil {
		return err
	}
	for _, row := range people {
		id := rowIntValue(row, "id")
		key := core.SearchKey{Table: "personne", ID: id}
		if !admitted(key) {
			continue
		}
		doc, ok := core.PersonDocument(parts.input(id, row))
		if ok {
			docs[key] = doc
		}
	}
	return nil
}

type searchPersonParts struct {
	confidence map[int64]string
	notes      map[int64][]string
	subjects   map[int64][]core.PersonSubject
	relations  map[int64][]string
	facts      map[int64][]core.PersonFact
	aliases    map[int64][]string
	groups     map[int64][]string
	cases      map[int64][]string
}

func firstPersonFact(facts []core.PersonFact, attribute string) string {
	for _, fact := range facts {
		if fact.Attribute == attribute {
			return fact.Value
		}
	}
	return ""
}

func (p *searchPersonParts) input(id int64, row map[string]any) core.PersonDocumentInput {
	facts := p.facts[id]
	return core.PersonDocumentInput{
		ID:           id,
		Name:         rowTextValue(row, "nom"),
		Nature:       rowTextValue(row, "nature"),
		Aliases:      p.aliases[id],
		Function:     firstPersonFact(facts, "fonction"),
		Organisation: firstPersonFact(facts, "organisation"),
		Facts:        facts,
		Subjects:     p.subjects[id],
		Notes:        p.notes[id],
		Relations:    p.relations[id],
		Groups:       p.groups[id],
		Cases:        p.cases[id],
		Confidence:   p.confidence[id],
	}
}

func (d *DB) loadSearchPersonParts(ctx context.Context, c *sql.Conn) (*searchPersonParts, error) {
	p := &searchPersonParts{}
	var err error
	if p.confidence, err = loadSearchPersonConfidence(ctx, c); err != nil {
		return nil, err
	}
	if p.notes, err = loadSearchPersonTextMap(ctx, c, searchPersonNoteSQL()); err != nil {
		return nil, err
	}
	if p.subjects, err = loadSearchPersonSubjects(ctx, c); err != nil {
		return nil, err
	}
	if p.relations, err = loadSearchPersonRelations(ctx, c); err != nil {
		return nil, err
	}
	if p.facts, err = loadSearchPersonFacts(ctx, c); err != nil {
		return nil, err
	}
	if p.aliases, err = loadSearchPersonTextMap(ctx, c,
		"SELECT personne_id, alias FROM personne_alias WHERE "+
			d.shownElement(elementAlias, "id")+" ORDER BY personne_id, id"); err != nil {
		return nil, err
	}
	if p.groups, err = loadSearchPersonTextMap(ctx, c,
		"SELECT gm.personne_id, g.nom FROM groupe_membre gm JOIN groupe g ON g.id=gm.groupe_id "+
			"WHERE gm.valide_au IS NULL ORDER BY gm.personne_id, gm.id"); err != nil {
		return nil, err
	}
	if p.cases, err = loadSearchPersonTextMap(ctx, c, searchPersonCaseSQL()); err != nil {
		return nil, err
	}
	return p, nil
}

func loadSearchPersonConfidence(ctx context.Context, c *sql.Conn) (confidence map[int64]string, err error) {
	rows, err := c.QueryContext(ctx, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL ORDER BY personne_id, id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	confidence = map[int64]string{}
	var id sql.NullInt64
	var level sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &level); err != nil {
			return nil, err
		}
		if id.Valid {
			if _, seen := confidence[id.Int64]; !seen {
				confidence[id.Int64] = level.String
			}
		}
	}
	return confidence, rows.Err()
}

func loadSearchPersonTextMap(ctx context.Context, c *sql.Conn, query string) (out map[int64][]string, err error) {
	rows, err := c.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out = map[int64][]string{}
	var id sql.NullInt64
	var text sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		if id.Valid {
			out[id.Int64] = append(out[id.Int64], text.String)
		}
	}
	return out, rows.Err()
}

func loadSearchPersonSubjects(ctx context.Context, c *sql.Conn) (out map[int64][]core.PersonSubject, err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT ps.personne_id, s.libelle, s.slug, ps.role FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
			"WHERE ps.valide_au IS NULL ORDER BY ps.personne_id, ps.id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out = map[int64][]core.PersonSubject{}
	var id sql.NullInt64
	var label, slug, role sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &label, &slug, &role); err != nil {
			return nil, err
		}
		if id.Valid {
			out[id.Int64] = append(out[id.Int64], core.PersonSubject{
				Label: label.String, Slug: slug.String, Role: role.String,
			})
		}
	}
	return out, rows.Err()
}

func loadSearchPersonFacts(ctx context.Context, c *sql.Conn) (out map[int64][]core.PersonFact, err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT personne_id, attribut, valeur FROM fait_personne WHERE valide_au IS NULL ORDER BY personne_id, id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out = map[int64][]core.PersonFact{}
	var id sql.NullInt64
	var attr, val sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &attr, &val); err != nil {
			return nil, err
		}
		if id.Valid {
			out[id.Int64] = append(out[id.Int64], core.PersonFact{Attribute: attr.String, Value: val.String})
		}
	}
	return out, rows.Err()
}

func loadSearchPersonRelations(ctx context.Context, c *sql.Conn) (relations map[int64][]string, err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT r.de_personne_id, r.vers_personne_id, r.type, a.nom AS de_nom, b.nom AS vers_nom "+
			"FROM relation r JOIN personne a ON a.id=r.de_personne_id JOIN personne b ON b.id=r.vers_personne_id "+
			"WHERE r.valide_au IS NULL ORDER BY r.id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	relations = map[int64][]string{}
	var fromID, toID sql.NullInt64
	var relType, fromName, toName sql.NullString
	for rows.Next() {
		if err := rows.Scan(&fromID, &toID, &relType, &fromName, &toName); err != nil {
			return nil, err
		}
		relations[toID.Int64] = append(relations[toID.Int64],
			core.RelationText(relType.String, fromName.String, false))
		relations[fromID.Int64] = append(relations[fromID.Int64],
			core.RelationText(relType.String, toName.String, true))
	}
	return relations, rows.Err()
}

// Notes on sealed persons are hidden (#695).
func searchPersonNoteSQL() string {
	return "SELECT objet_id, texte FROM note WHERE objet_table='personne' AND valide_au IS NULL AND " +
		unsealedNoteCondition("note") + " ORDER BY id"
}

// Sealed-only cases are hidden (#695).
func searchPersonCaseSQL() string {
	return "SELECT dp.personne_id, d.titre FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id " +
		"WHERE d.etat NOT IN ('clos','abandonne') AND " + unsealedCaseCondition("d") + " ORDER BY dp.personne_id, d.id"
}

func (d *DB) loadSearchMessageDocuments(ctx context.Context, c *sql.Conn, ids map[int64]bool) (map[core.SearchKey]core.IndexedDocument, error) {
	sorted := sortedInt64Keys(ids)
	out := map[core.SearchKey]core.IndexedDocument{}
	for _, chunk := range core.ChunkSlice(sorted, 500) {
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := rowMap(ctx, c,
			"SELECT id, objet, corps_texte FROM message WHERE id IN ("+placeHolders(len(chunk))+") AND "+unsealedMessageCondition("message"), args...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			doc, ok := core.MessageDocument(rowIntValue(row, "id"),
				rowTextValue(row, "objet"), rowTextValue(row, "corps_texte"))
			if ok {
				out[core.SearchKey{Table: doc.Table, ID: doc.ID}] = doc
			}
		}
	}
	return out, nil
}
