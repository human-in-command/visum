// The documents a search scores (ported from `documents` and `_docs_messages` of
// `assistant/services_recherche.py`): every non-message object of the asked types, built by the pure core
// builders, and the candidate messages. Read only: the rows are read, the documents built in memory, and
// nothing is written — what a search would index on the fly in the reference is left to the next indexing
// pass here, so the history journal never moves under a search.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// searchDocAdmitter says whether a key passes the filters of a search.
type searchDocAdmitter func(key core.SearchKey) bool

// loadSearchFicheDocuments is every non-message document of the types, admitted ones only, keyed by
// object. The message documents are loaded apart, for the candidates only.
func (d *DB) loadSearchFicheDocuments(ctx context.Context, c *sql.Conn, types []string, admitted searchDocAdmitter) (map[core.SearchKey]core.IndexedDocument, error) {
	docs := map[core.SearchKey]core.IndexedDocument{}
	add := func(doc core.IndexedDocument, ok bool) {
		if !ok {
			return
		}
		key := core.SearchKey{Table: doc.Table, ID: doc.ID}
		if admitted(key) {
			docs[key] = doc
		}
	}
	for _, table := range types {
		switch table {
		case "personne":
			if err := d.loadSearchPersonDocuments(ctx, c, admitted, docs); err != nil {
				return nil, err
			}
		case "sujet":
			rows, err := rowMap(ctx, c, "SELECT id, libelle, mots_cles FROM sujet ORDER BY id")
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				add(core.TopicDocument(rowIntValue(row, "id"), rowTextValue(row, "libelle"), rowTextValue(row, "mots_cles")))
			}
		case "dossier":
			rows, err := rowMap(ctx, c, searchFicheCaseSQL())
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				add(core.CaseDocument(rowIntValue(row, "id"), rowTextValue(row, "titre"), rowTextValue(row, "sujet_libelle")))
			}
		case "rule":
			rows, err := rowMap(ctx, c,
				"SELECT id, texte FROM rule WHERE retiree_le IS NULL AND (fin_le IS NULL OR fin_le>?) ORDER BY id",
				d.nowISO())
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				add(core.RuleDocument(rowIntValue(row, "id"), rowTextValue(row, "texte")))
			}
		case "note":
			rows, err := rowMap(ctx, c, searchFicheNoteSQL())
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				add(core.NoteDocument(rowIntValue(row, "id"), rowTextValue(row, "piece"), rowTextValue(row, "texte")))
			}
		case "journal":
			rows, err := rowMap(ctx, c, searchFicheJournalSQL())
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				add(core.LogDocument(rowIntValue(row, "id"), rowTextValue(row, "titre"), rowTextValue(row, "texte")))
			}
		case "proposition":
			docs2, err := d.loadSearchProposalDocuments(ctx, c, admitted)
			if err != nil {
				return nil, err
			}
			for key, doc := range docs2 {
				docs[key] = doc
			}
		case "evenement":
			rows, err := rowMap(ctx, c,
				"SELECT id, sujet, organisateur_nom FROM evenement WHERE annule=0 ORDER BY id")
			if err != nil {
				return nil, err
			}
			seal, err := agendaSealOnConn(ctx, c)
			if err != nil {
				return nil, err
			}
			if err := seal.loadOnConn(ctx, c); err != nil {
				return nil, err
			}
			for _, row := range rows {
				closed, err := seal.closesOnConn(ctx, c, rowIntValue(row, "id"))
				if err != nil {
					return nil, err
				}
				if closed {
					continue // a closed event is found by nothing it says
				}
				add(core.EventDocument(rowIntValue(row, "id"), rowTextValue(row, "sujet"), rowTextValue(row, "organisateur_nom")))
			}
		}
	}
	return docs, nil
}

// searchFicheCaseSQL is the case documents of a search, sealed-only cases hidden (#695): their titles exist
// solely for sealed persons. Pure SQL text.
func searchFicheCaseSQL() string {
	return "SELECT d.id, d.titre, s.libelle AS sujet_libelle FROM dossier d LEFT JOIN sujet s ON s.id=d.sujet_id " +
		"WHERE " + unsealedCaseCondition("d") + " ORDER BY d.id"
}

// searchFicheNoteSQL is the note documents of a search, notes on sealed persons, sealed conversations,
// sealed-only cases or missing/sealed messages or attachments hidden (#695), dangling notes included.
// Pure SQL text.
func searchFicheNoteSQL() string {
	return "SELECT n.id, n.texte, p.nom AS piece FROM note n LEFT JOIN piece p ON n.objet_table='piece' AND p.id=n.objet_id " +
		"WHERE n.valide_au IS NULL AND " + unsealedNoteCondition("n") + " ORDER BY n.id"
}

// searchFicheJournalSQL is the log documents of a search, sealed log entries hidden (#695). Pure SQL text.
func searchFicheJournalSQL() string {
	return "SELECT id, titre, texte FROM journal WHERE " + unsealedJournalCondition("journal") + " ORDER BY id"
}

// loadSearchProposalDocuments is the proposal documents the reference indexes: the latest version of each
// text, except the ones already collected as messages (their message is searched instead).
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
			Text:      rowTextValue(row, "texte"),
			Sent:      rowIntValue(row, "envoyee") != 0,
		})
	}
	out := map[core.SearchKey]core.IndexedDocument{}
	for _, version := range core.LatestProposalVersions(versions) {
		row := byID[version.ID]
		if row == nil || rowIntValue(row, "collectee") != 0 {
			continue
		}
		doc, ok := core.ProposalDocument(version.ID, rowTextValue(row, "destinataires"), rowTextValue(row, "texte"))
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

// searchProposalVersionsSQL is the proposal versions a search indexes, proposals of sealed conversations or
// sealed messages hidden (#695). Pure SQL text.
func searchProposalVersionsSQL() string {
	return "SELECT id, destinataires, texte, message_id, canal_id, etat='envoyee' AS envoyee, " +
		"EXISTS (SELECT 1 FROM envoi e JOIN message m ON m.ref_message=e.ref_message AND m.canal_id=e.canal_id " +
		"WHERE e.proposition_id=p.id AND e.simule=0) AS collectee " +
		"FROM proposition p WHERE texte IS NOT NULL AND action<>'rien' AND " + unsealedProposalCondition("p") + " ORDER BY id"
}

// loadSearchPersonDocuments builds the person documents from their rows, as the reference aggregates them:
// index facts, current notes, topics with their role, relations in both directions, aliases, groups and
// open cases.
func (d *DB) loadSearchPersonDocuments(ctx context.Context, c *sql.Conn, admitted searchDocAdmitter, docs map[core.SearchKey]core.IndexedDocument) error {
	indexRows, err := rowMap(ctx, c, "SELECT personne_id, fonction, organisation, confiance FROM v_index")
	if err != nil {
		return err
	}
	indexed := map[int64]map[string]any{}
	for _, row := range indexRows {
		if id, ok := mapInt(row, "personne_id"); ok {
			indexed[id] = row
		}
	}
	notes := map[int64][]string{}
	noteRows, err := rowMap(ctx, c, searchPersonNoteSQL())
	if err != nil {
		return err
	}
	for _, row := range noteRows {
		if id, ok := mapInt(row, "objet_id"); ok {
			notes[id] = append(notes[id], rowTextValue(row, "texte"))
		}
	}
	subjects := map[int64][]core.PersonSubject{}
	subjectRows, err := rowMap(ctx, c,
		"SELECT ps.personne_id, s.libelle, s.slug, ps.role FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
			"WHERE ps.valide_au IS NULL ORDER BY ps.personne_id, ps.id")
	if err != nil {
		return err
	}
	for _, row := range subjectRows {
		if id, ok := mapInt(row, "personne_id"); ok {
			var role string
			if text := rowTextPtr(row, "role"); text != nil {
				role = *text
			}
			subjects[id] = append(subjects[id], core.PersonSubject{
				Label: rowTextValue(row, "libelle"), Slug: rowTextValue(row, "slug"), Role: role,
			})
		}
	}
	relations := map[int64][]string{}
	relationRows, err := rowMap(ctx, c,
		"SELECT r.de_personne_id, r.vers_personne_id, r.type, a.nom AS de_nom, b.nom AS vers_nom "+
			"FROM relation r JOIN personne a ON a.id=r.de_personne_id JOIN personne b ON b.id=r.vers_personne_id "+
			"WHERE r.valide_au IS NULL ORDER BY r.id")
	if err != nil {
		return err
	}
	for _, row := range relationRows {
		fromID := rowIntValue(row, "de_personne_id")
		toID := rowIntValue(row, "vers_personne_id")
		relations[toID] = append(relations[toID],
			core.RelationText(rowTextValue(row, "type"), rowTextValue(row, "de_nom"), false))
		relations[fromID] = append(relations[fromID],
			core.RelationText(rowTextValue(row, "type"), rowTextValue(row, "vers_nom"), true))
	}
	facts := map[int64][]core.PersonFact{}
	factRows, err := rowMap(ctx, c,
		"SELECT personne_id, attribut, valeur FROM fait_personne WHERE valide_au IS NULL ORDER BY personne_id, id")
	if err != nil {
		return err
	}
	for _, row := range factRows {
		if id, ok := mapInt(row, "personne_id"); ok {
			facts[id] = append(facts[id], core.PersonFact{
				Attribute: rowTextValue(row, "attribut"), Value: rowTextValue(row, "valeur"),
			})
		}
	}
	aliases := map[int64][]string{}
	aliasRows, err := rowMap(ctx, c, "SELECT personne_id, alias FROM personne_alias WHERE "+
		d.shownElement(elementAlias, "id")+" ORDER BY personne_id, id")
	if err != nil {
		return err
	}
	for _, row := range aliasRows {
		if id, ok := mapInt(row, "personne_id"); ok {
			aliases[id] = append(aliases[id], rowTextValue(row, "alias"))
		}
	}
	groups := map[int64][]string{}
	groupRows, err := rowMap(ctx, c,
		"SELECT gm.personne_id, g.nom FROM groupe_membre gm JOIN groupe g ON g.id=gm.groupe_id "+
			"WHERE gm.valide_au IS NULL ORDER BY gm.personne_id, gm.id")
	if err != nil {
		return err
	}
	for _, row := range groupRows {
		if id, ok := mapInt(row, "personne_id"); ok {
			groups[id] = append(groups[id], rowTextValue(row, "nom"))
		}
	}
	cases := map[int64][]string{}
	caseRows, err := rowMap(ctx, c, searchPersonCaseSQL())
	if err != nil {
		return err
	}
	for _, row := range caseRows {
		if id, ok := mapInt(row, "personne_id"); ok {
			cases[id] = append(cases[id], rowTextValue(row, "titre"))
		}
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
		view := indexed[id]
		doc, ok := core.PersonDocument(core.PersonDocumentInput{
			ID:           id,
			Name:         rowTextValue(row, "nom"),
			Nature:       rowTextValue(row, "nature"),
			Aliases:      aliases[id],
			Function:     rowTextValue(view, "fonction"),
			Organisation: rowTextValue(view, "organisation"),
			Facts:        facts[id],
			Subjects:     subjects[id],
			Notes:        notes[id],
			Relations:    relations[id],
			Groups:       groups[id],
			Cases:        cases[id],
			Confidence:   rowTextValue(view, "confiance"),
		})
		if ok {
			docs[key] = doc
		}
	}
	return nil
}

// searchPersonNoteSQL is the current notes of the person documents, notes on sealed persons hidden (#695).
// Pure SQL text.
func searchPersonNoteSQL() string {
	return "SELECT objet_id, texte FROM note WHERE objet_table='personne' AND valide_au IS NULL AND " +
		unsealedNoteCondition("note") + " ORDER BY id"
}

// searchPersonCaseSQL is the open case titles of the person documents, sealed-only cases hidden (#695).
// Pure SQL text.
func searchPersonCaseSQL() string {
	return "SELECT dp.personne_id, d.titre FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id " +
		"WHERE d.etat NOT IN ('clos','abandonne') AND " + unsealedCaseCondition("d") + " ORDER BY dp.personne_id, d.id"
}

// loadSearchMessageDocuments is the documents of the candidate messages, by chunks of ids
// (`_docs_messages` of the reference).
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
