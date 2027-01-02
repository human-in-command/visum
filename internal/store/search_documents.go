// Read only: what the reference indexes on the fly is left to the next indexing pass,
// so the history journal never moves under a search.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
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

func loadSearchEventDocuments(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter, docs map[core.SearchKey]core.IndexedDocument) error {
	rows, err := rowMap(ctx, c,
		"SELECT id, sujet, organisateur_nom FROM evenement WHERE annule=0 ORDER BY id")
	if err != nil {
		return err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return err
	}
	if err := seal.loadOnConn(ctx, c); err != nil {
		return err
	}
	for _, row := range rows {
		closed, err := seal.closesOnConn(ctx, c, rowIntValue(row, "id"))
		if err != nil {
			return err
		}
		if closed {
			continue // a closed event is found by nothing it says
		}
		doc, ok := core.EventDocument(rowIntValue(row, "id"), rowTextValue(row, "sujet"), rowTextValue(row, "organisateur_nom"))
		addSearchDocument(docs, admitted, doc, ok)
	}
	return nil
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
	return "SELECT id, destinataires, texte, reponse, texte_final, message_id, canal_id, etat='envoyee' AS envoyee, " +
		"EXISTS (SELECT 1 FROM envoi e JOIN message m ON m.ref_message=e.ref_message AND m.canal_id=e.canal_id " +
		"WHERE e.proposition_id=p.id AND e.simule=0) AS collectee " +
		"FROM proposition p LEFT JOIN (SELECT proposition_id AS answered_id, reponse, texte_final, MAX(id) FROM reponse_titulaire " +
		"GROUP BY proposition_id) r ON r.answered_id=p.id WHERE texte IS NOT NULL AND action<>'rien' AND " + unsealedProposalCondition("p") + " ORDER BY id"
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
	if p.notes, err = groupSearchRows(ctx, c, "objet_id", searchColumnText("texte"), searchPersonNoteSQL()); err != nil {
		return nil, err
	}
	if p.subjects, err = groupSearchRows(ctx, c, "personne_id", searchPersonSubject,
		"SELECT ps.personne_id, s.libelle, s.slug, ps.role FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
			"WHERE ps.valide_au IS NULL ORDER BY ps.personne_id, ps.id"); err != nil {
		return nil, err
	}
	if p.relations, err = loadSearchPersonRelations(ctx, c); err != nil {
		return nil, err
	}
	if p.facts, err = groupSearchRows(ctx, c, "personne_id", searchPersonFact,
		"SELECT personne_id, attribut, valeur FROM fait_personne WHERE valide_au IS NULL ORDER BY personne_id, id"); err != nil {
		return nil, err
	}
	if p.aliases, err = groupSearchRows(ctx, c, "personne_id", searchColumnText("alias"),
		"SELECT personne_id, alias FROM personne_alias WHERE "+
			d.shownElement(elementAlias, "id")+" ORDER BY personne_id, id"); err != nil {
		return nil, err
	}
	if p.groups, err = groupSearchRows(ctx, c, "personne_id", searchColumnText("nom"),
		"SELECT gm.personne_id, g.nom FROM groupe_membre gm JOIN groupe g ON g.id=gm.groupe_id "+
			"WHERE gm.valide_au IS NULL ORDER BY gm.personne_id, gm.id"); err != nil {
		return nil, err
	}
	if p.cases, err = groupSearchRows(ctx, c, "personne_id", searchColumnText("titre"), searchPersonCaseSQL()); err != nil {
		return nil, err
	}
	return p, nil
}

func loadSearchPersonConfidence(ctx context.Context, c *sql.Conn) (map[int64]string, error) {
	rows, err := rowMap(ctx, c, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL ORDER BY personne_id, id")
	if err != nil {
		return nil, err
	}
	confidence := map[int64]string{}
	for _, row := range rows {
		if id, ok := mapInt(row, "personne_id"); ok {
			if _, seen := confidence[id]; !seen {
				confidence[id] = rowTextValue(row, "niveau")
			}
		}
	}
	return confidence, nil
}

func groupSearchRows[T any](ctx context.Context, c *sql.Conn, idColumn string, value func(row map[string]any) T, query string) (map[int64][]T, error) {
	rows, err := rowMap(ctx, c, query)
	if err != nil {
		return nil, err
	}
	out := map[int64][]T{}
	for _, row := range rows {
		if id, ok := mapInt(row, idColumn); ok {
			out[id] = append(out[id], value(row))
		}
	}
	return out, nil
}

func searchColumnText(column string) func(row map[string]any) string {
	return func(row map[string]any) string { return rowTextValue(row, column) }
}

func searchPersonSubject(row map[string]any) core.PersonSubject {
	var role string
	if text := rowTextPtr(row, "role"); text != nil {
		role = *text
	}
	return core.PersonSubject{Label: rowTextValue(row, "libelle"), Slug: rowTextValue(row, "slug"), Role: role}
}

func searchPersonFact(row map[string]any) core.PersonFact {
	return core.PersonFact{Attribute: rowTextValue(row, "attribut"), Value: rowTextValue(row, "valeur")}
}

func loadSearchPersonRelations(ctx context.Context, c *sql.Conn) (map[int64][]string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT r.de_personne_id, r.vers_personne_id, r.type, a.nom AS de_nom, b.nom AS vers_nom "+
			"FROM relation r JOIN personne a ON a.id=r.de_personne_id JOIN personne b ON b.id=r.vers_personne_id "+
			"WHERE r.valide_au IS NULL ORDER BY r.id")
	if err != nil {
		return nil, err
	}
	relations := map[int64][]string{}
	for _, row := range rows {
		fromID := rowIntValue(row, "de_personne_id")
		toID := rowIntValue(row, "vers_personne_id")
		relations[toID] = append(relations[toID],
			core.RelationText(rowTextValue(row, "type"), rowTextValue(row, "de_nom"), false))
		relations[fromID] = append(relations[fromID],
			core.RelationText(rowTextValue(row, "type"), rowTextValue(row, "vers_nom"), true))
	}
	return relations, nil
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
