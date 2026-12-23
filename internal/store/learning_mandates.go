// Collecting the mandate candidates and the rule signals (ported from `signaux_rules`
// and `_paires_proches` of `assistant/services_apprentissage.py`). The mandate
// coverage reads the mode matrix the way `regles.resoudre_mode` decides it for one interlocutor —
// the shared matrix resolution itself belongs to the governance unit; here only its winning send
// mode matters. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// learningMatrixRow is one row of the mode matrix as the coverage read uses it.
type learningMatrixRow struct {
	id            int64
	channelID     *int64
	channelType   *string
	personID      *int64
	groupID       *int64
	topicID       *int64
	send          string
	mark          string
	mandateID     *int64
	mandateState  *string
	systemDefault bool
}

// learningMatrixRowOf reads one v_matrice row.
func learningMatrixRowOf(row map[string]any) learningMatrixRow {
	return learningMatrixRow{
		id: mustInt(row, "id"), channelID: intPtr(row, "canal_id"), channelType: textPtr(row, "canal_type"),
		personID: intPtr(row, "personne_id"), groupID: intPtr(row, "groupe_id"), topicID: intPtr(row, "sujet_id"),
		send: rowString(row, "envoi"), mark: rowString(row, "marque"), mandateID: intPtr(row, "mandat_id"),
		mandateState: textPtr(row, "mandat_etat"), systemDefault: mustInt(row, "defaut_systeme") != 0,
	}
}

// learningMatrixSpecificity is `_specificite`: (topic, interlocutor, channel).
func learningMatrixSpecificity(row learningMatrixRow) [3]int {
	specificity := [3]int{}
	if row.topicID != nil {
		specificity[0] = 1
	}
	if row.personID != nil {
		specificity[1] = 2
	} else if row.groupID != nil {
		specificity[1] = 1
	}
	if row.channelID != nil {
		specificity[2] = 2
	} else if row.channelType != nil {
		specificity[2] = 1
	}
	return specificity
}

func learningSendRank(send string) int {
	switch send {
	case "jamais":
		return 0
	case "auto":
		return 2
	default:
		return 1
	}
}

func learningMarkRank(mark string) int {
	switch mark {
	case "marquee":
		return 0
	case "ninja":
		return 1
	default:
		return 1
	}
}

// learningMatrixMatches is `_correspond` plus `_regle_active` for one interlocutor.
func learningMatrixMatches(row learningMatrixRow, channelID int64, channelType string, topicID *int64, personID *int64, groups map[int64]bool) bool {
	if !row.systemDefault && row.mandateID != nil && (row.mandateState == nil || *row.mandateState != "actif") {
		return false
	}
	if row.channelID != nil && *row.channelID != channelID {
		return false
	}
	if row.channelType != nil && *row.channelType != channelType {
		return false
	}
	if row.personID != nil && (personID == nil || *row.personID != *personID) {
		return false
	}
	if row.groupID != nil && !groups[*row.groupID] {
		return false
	}
	if row.topicID != nil && (topicID == nil || *row.topicID != *topicID) {
		return false
	}
	return true
}

// learningMatrixContained is `_contenue_dans` over the matrix scopes.
func learningMatrixContained(precise, large learningMatrixRow) bool {
	type scopeValue struct {
		precise, large any
	}
	equals := func(a, b *int64) bool {
		if a == nil || b == nil {
			return a == b
		}
		return *a == *b
	}
	fields := []scopeValue{
		{precise.channelID, large.channelID}, {precise.personID, large.personID},
		{precise.groupID, large.groupID}, {precise.topicID, large.topicID},
	}
	for _, field := range fields {
		p, l := field.precise.(*int64), field.large.(*int64)
		if l != nil && !equals(p, l) {
			return false
		}
	}
	if large.channelType != nil {
		if precise.channelType == nil || *precise.channelType != *large.channelType {
			return false
		}
	}
	extra := false
	for _, field := range fields {
		p, l := field.precise.(*int64), field.large.(*int64)
		if l == nil && p != nil {
			extra = true
		}
	}
	if large.channelType == nil && precise.channelType != nil {
		extra = true
	}
	return extra
}

// learningMandateCovered decides the winning matrix row for one candidate (`resoudre_mode` for a
// single interlocutor, the mail default set aside for mail channels) and says whether it sends
// automatically under a mandate. The matrix was read as of nowISO (due mandates already excluded).
func learningMandateCovered(rows []learningMatrixRow, channelID *int64, channelType string, topicID, personID *int64, groups map[int64]bool) bool {
	cid := int64(0)
	if channelID != nil {
		cid = *channelID
	}
	candidates := []learningMatrixRow{}
	for _, row := range rows {
		if channelType == "conversation_mail" && row.systemDefault && row.channelType != nil &&
			*row.channelType == "conversation_mail" && row.send == "jamais" &&
			row.channelID == nil && row.personID == nil && row.groupID == nil && row.topicID == nil && row.mandateID == nil {
			continue
		}
		if learningMatrixMatches(row, cid, channelType, topicID, personID, groups) {
			candidates = append(candidates, row)
		}
	}
	if len(candidates) == 0 {
		return false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := learningMatrixSpecificity(candidates[i]), learningMatrixSpecificity(candidates[j])
		if a != b {
			return a[0] > b[0] || (a[0] == b[0] && (a[1] > b[1] || (a[1] == b[1] && a[2] > b[2])))
		}
		if learningSendRank(candidates[i].send) != learningSendRank(candidates[j].send) {
			return learningSendRank(candidates[i].send) < learningSendRank(candidates[j].send)
		}
		if learningMarkRank(candidates[i].mark) != learningMarkRank(candidates[j].mark) {
			return learningMarkRank(candidates[i].mark) < learningMarkRank(candidates[j].mark)
		}
		return candidates[i].id < candidates[j].id
	})
	// An explicit `jamais` on a scope wins over every specificity, unless a row of the same mandate
	// contained in its scope was granted with it.
	winner := candidates[0]
	for _, row := range candidates {
		if row.send != "jamais" || (row.channelID == nil && row.personID == nil && row.groupID == nil && row.topicID == nil) {
			continue
		}
		exception := false
		for _, other := range candidates {
			if other.send != "jamais" && other.mandateID != nil && row.mandateID != nil &&
				*other.mandateID == *row.mandateID && learningMatrixContained(other, row) {
				exception = true
			}
		}
		if !exception {
			winner = row
			break
		}
	}
	return winner.send == "auto" && winner.mandateID != nil
}

func learningTripleKey(channelID, personID, topicID *int64) string {
	value := func(id *int64) string {
		if id == nil {
			return "null"
		}
		return fmt.Sprintf("%d", *id)
	}
	return value(channelID) + "/" + value(personID) + "/" + value(topicID)
}

// learningCandidateRowsSQL reads the mandate candidate figures, groups tied to a sealed channel or person
// excluded (#695).
func learningCandidateRowsSQL() string {
	return "SELECT * FROM v_candidats WHERE validees_sans_engagement >= ? AND refusees = 0 AND " +
		unsealedCandidateGroupCondition("v_candidats")
}

// learningNamesOnConn are the conversations, the names of the people and the labels of the topics, by id.
func learningNamesOnConn(ctx context.Context, c *sql.Conn) (channels map[int64]map[string]any,
	personNames, topicLabels map[int64]string, err error) {
	channelRows, err := rowMap(ctx, c, "SELECT id, titre, type FROM canal")
	if err != nil {
		return nil, nil, nil, err
	}
	channels = map[int64]map[string]any{}
	for _, row := range channelRows {
		channels[mustInt(row, "id")] = row
	}
	personRows, err := rowMap(ctx, c, "SELECT id, nom FROM personne")
	if err != nil {
		return nil, nil, nil, err
	}
	personNames = map[int64]string{}
	for _, row := range personRows {
		personNames[mustInt(row, "id")] = rowString(row, "nom")
	}
	topicRows, err := rowMap(ctx, c, "SELECT id, libelle FROM sujet")
	if err != nil {
		return nil, nil, nil, err
	}
	topicLabels = map[int64]string{}
	for _, row := range topicRows {
		topicLabels[mustInt(row, "id")] = rowString(row, "libelle")
	}
	return channels, personNames, topicLabels, nil
}

// learningProposedTriplesOnConn are the conversation, person and topic of the mandates already proposed.
func learningProposedTriplesOnConn(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	proposedRows, err := rowMap(ctx, c,
		"SELECT rm.canal_id, rm.personne_id, rm.sujet_id FROM regle_mode rm "+
			"JOIN mandat m ON m.id=rm.mandat_id WHERE m.etat='propose'")
	if err != nil {
		return nil, err
	}
	proposed := map[string]bool{}
	for _, row := range proposedRows {
		proposed[learningTripleKey(intPtr(row, "canal_id"), intPtr(row, "personne_id"), intPtr(row, "sujet_id"))] = true
	}
	return proposed, nil
}

// learningGroupsOnConn are the groups of each person, by id.
func learningGroupsOnConn(ctx context.Context, c *sql.Conn) (map[int64]map[int64]bool, error) {
	groupRows, err := rowMap(ctx, c, "SELECT personne_id, groupe_id FROM groupe_membre WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	groupsByPerson := map[int64]map[int64]bool{}
	for _, row := range groupRows {
		pid, gid := mustInt(row, "personne_id"), mustInt(row, "groupe_id")
		if groupsByPerson[pid] == nil {
			groupsByPerson[pid] = map[int64]bool{}
		}
		groupsByPerson[pid][gid] = true
	}
	return groupsByPerson, nil
}

// learningMatrixOnConn are the mode lines that count for the caller.
func (d *DB) learningMatrixOnConn(ctx context.Context, c *sql.Conn, nowISO string) ([]learningMatrixRow, error) {
	matrixRows, err := d.modeLinesOnConn(ctx, c, nowISO)
	if err != nil {
		return nil, err
	}
	matrix := make([]learningMatrixRow, 0, len(matrixRows))
	for _, row := range matrixRows {
		matrix = append(matrix, learningMatrixRowOf(row))
	}
	return matrix, nil
}

// learningMandateCandidatesOnConn is `_donnees_mandats`.
func (d *DB) learningMandateCandidatesOnConn(ctx context.Context, c *sql.Conn, nowISO string) ([]core.LearningMandateCandidate, error) {
	candidateRows, err := rowMap(ctx, c, learningCandidateRowsSQL(), core.LearningMandateValidations)
	if err != nil {
		return nil, err
	}
	if len(candidateRows) == 0 {
		return []core.LearningMandateCandidate{}, nil
	}
	matrix, err := d.learningMatrixOnConn(ctx, c, nowISO)
	if err != nil {
		return nil, err
	}
	channels, personNames, topicLabels, err := learningNamesOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	proposed, err := learningProposedTriplesOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	groupsByPerson, err := learningGroupsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	candidates := []core.LearningMandateCandidate{}
	for _, row := range candidateRows {
		channelID := intPtr(row, "canal_id")
		personID := intPtr(row, "personne_id")
		topicID := intPtr(row, "sujet_id")
		channelType := ""
		var channelTitle *string
		if channelID != nil {
			if channel, ok := channels[*channelID]; ok {
				channelType = rowString(channel, "type")
				channelTitle = textPtr(channel, "titre")
			}
		}
		groups := map[int64]bool{}
		if personID != nil {
			groups = groupsByPerson[*personID]
		}
		covered := learningMandateCovered(matrix, channelID, channelType, topicID, personID, groups) ||
			proposed[learningTripleKey(channelID, personID, topicID)]
		var personName, topicLabel *string
		if personID != nil {
			if name, ok := personNames[*personID]; ok {
				personName = &name
			}
		}
		if topicID != nil {
			if label, ok := topicLabels[*topicID]; ok {
				topicLabel = &label
			}
		}
		candidates = append(candidates, core.LearningMandateCandidate{
			ChannelID: channelID, ChannelTitle: channelTitle, PersonID: personID, PersonName: personName,
			TopicID: topicID, TopicLabel: topicLabel,
			Proposals: int(mustInt(row, "propositions")), ValidatedAsIs: int(mustInt(row, "validees_telles_quelles")),
			NonCommitting: int(mustInt(row, "validees_sans_engagement")),
			Corrected:     int(mustInt(row, "corrigees")), Refused: int(mustInt(row, "refusees")),
			AlreadyCovered: covered,
		})
	}
	return candidates, nil
}

// learningCorrectionRowsSQL reads the corrected or refused proposals, sealed proposals excluded (#695).
func learningCorrectionRowsSQL(refus string) string {
	return "SELECT p.id, MAX(rt.cree_le) AS le, p.canal_id, m.auteur_personne_id AS auteur, m.sujet_id FROM " +
		"reponse_titulaire rt JOIN proposition p ON p.id=rt.proposition_id LEFT JOIN message m ON m.id=p.message_id " +
		"WHERE " + refus + " AND " + unsealedProposalCondition("p") + " GROUP BY p.id ORDER BY p.id"
}

// learningWrittenSQL reads the recently written rows of one table; styles scoped to a sealed person or
// conversation stay out of the signals (#695), owner facts alone carry no sealed condition.
func learningWrittenSQL(table string) string {
	query := "SELECT cree_le, personne_id FROM " + table + " WHERE cree_le>=?"
	if table == "style_titulaire" {
		query += " AND " + unsealedStyleCondition(table)
	}
	return query
}

// learningDormantSQL reads the dormant topics; only an unsealed pre-flight keeps a topic awake (#695). The recent
// messages are read once, not once per topic (#892).
func learningDormantSQL() string {
	return "SELECT id FROM sujet s WHERE cree_le<? AND s.id NOT IN (SELECT m.sujet_id FROM message m " +
		"WHERE m.sujet_id IS NOT NULL AND m.recu_le>=?) AND NOT EXISTS (SELECT 1 FROM preflight p WHERE p.sujet_id=s.id AND p.cree_le>=? " +
		"AND " + unsealedPreflightCondition("p") + ")"
}

// learningMisfollowedSQL reads the misfollowed-rule counts, sealed proposals excluded (#695).
func learningMisfollowedSQL(refus string) string {
	return "SELECT x.rule_id, COUNT(DISTINCT x.proposition_id) AS n FROM rule_shown x JOIN reponse_titulaire rt " +
		"ON rt.proposition_id=x.proposition_id WHERE " + refus + " AND EXISTS (SELECT 1 FROM proposition sdp " +
		"WHERE sdp.id=x.proposition_id AND " + unsealedProposalCondition("sdp") + ") GROUP BY x.rule_id"
}

// learningRuleSignalsOnConn is `signaux_rules`: the rule family signals from the stored facts.
func learningRuleSignalsOnConn(ctx context.Context, c *sql.Conn, nowISO, embeddingModel string, loc *time.Location, tr *core.Translator) ([]core.LearningSignal, error) {
	loaded, err := loadRulesOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, fmt.Errorf("read the current instant for the rule signals: %w", err)
	}
	sinceDays := func(days int) string {
		return core.ToUTCISO(now.AddDate(0, 0, -days))
	}
	refus := "rt.reponse IN ('corrige','refuse') AND rt.cree_le>=?"
	correctionRows, err := rowMap(ctx, c, learningCorrectionRowsSQL(refus), sinceDays(core.RuleSignalCorrectionDays))
	if err != nil {
		return nil, err
	}
	corrections := []core.RuleCorrection{}
	for _, row := range correctionRows {
		canalID := mustInt(row, "canal_id")
		memberRows, err := rowMap(ctx, c,
			"SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL", canalID)
		if err != nil {
			return nil, err
		}
		context := core.RuleTargetSet{Discussion: []int64{canalID}}
		for _, member := range memberRows {
			if pid, ok := mapInt(member, "personne_id"); ok {
				context.Person = append(context.Person, pid)
			}
		}
		if auteur, ok := mapInt(row, "auteur"); ok {
			context.Person = append(context.Person, auteur)
		}
		if topicID, ok := mapInt(row, "sujet_id"); ok {
			context.Topic = []int64{topicID}
		}
		corrections = append(corrections, core.RuleCorrection{ID: mustInt(row, "id"), At: rowString(row, "le"), Context: context})
	}
	written := []core.RuleWritten{}
	for _, entry := range loaded {
		written = append(written, core.RuleWritten{At: entry.rule.CreatedAt, Targets: entry.rule.Targets})
	}
	for _, table := range []string{"fait_personne", "style_titulaire"} {
		rows, err := rowMap(ctx, c, learningWrittenSQL(table), sinceDays(core.RuleSignalCorrectionDays))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			item := core.RuleWritten{At: rowString(row, "cree_le")}
			if pid, ok := mapInt(row, "personne_id"); ok {
				item.Targets.Person = []int64{pid}
			}
			written = append(written, item)
		}
	}
	spanRows, err := rowMap(ctx, c,
		"SELECT rule_id, moment, MIN(cree_le) AS debut, MAX(cree_le) AS fin FROM rule_shown GROUP BY rule_id, moment")
	if err != nil {
		return nil, err
	}
	spans := []core.RuleShownSpan{}
	for _, row := range spanRows {
		spans = append(spans, core.RuleShownSpan{
			RuleID: mustInt(row, "rule_id"), Moment: rowString(row, "moment"),
			Start: rowString(row, "debut"), End: rowString(row, "fin"),
		})
	}
	attachRows, err := rowMap(ctx, c,
		"SELECT ligne_id, MAX(le) AS le FROM historique WHERE table_nom='rule' AND champ='rattachement' GROUP BY ligne_id")
	if err != nil {
		return nil, err
	}
	attachedAt := map[int64]string{}
	for _, row := range attachRows {
		attachedAt[mustInt(row, "ligne_id")] = rowString(row, "le")
	}
	archivedRows, err := rowMap(ctx, c, "SELECT id FROM personne WHERE archive_le IS NOT NULL")
	if err != nil {
		return nil, err
	}
	archived := []int64{}
	for _, row := range archivedRows {
		archived = append(archived, mustInt(row, "id"))
	}
	dormantSince := sinceDays(core.RuleSignalDormantDays)
	dormantRows, err := rowMap(ctx, c, learningDormantSQL(), dormantSince, dormantSince, dormantSince)
	if err != nil {
		return nil, err
	}
	dormant := []int64{}
	for _, row := range dormantRows {
		dormant = append(dormant, mustInt(row, "id"))
	}
	misfollowedRows, err := rowMap(ctx, c, learningMisfollowedSQL(refus), sinceDays(core.RuleSignalMisfollowedDays))
	if err != nil {
		return nil, err
	}
	misfollowed := map[int64]int{}
	for _, row := range misfollowedRows {
		misfollowed[mustInt(row, "rule_id")] = int(mustInt(row, "n"))
	}
	pairs := []core.RuleDuplicatePair{}
	if embeddingModel != "" {
		pairs, err = learningDuplicatePairsOnConn(ctx, c, embeddingModel, loaded)
		if err != nil {
			return nil, err
		}
	}
	facts := core.RuleSignalFacts{
		Spans: spans, AttachedAt: attachedAt, ArchivedPeople: archived, DormantTopics: dormant,
		Misfollowed: misfollowed, Corrections: corrections, Written: written, DuplicatePairs: pairs,
	}
	return core.DetectRuleSignals(storedRulesOf(loaded), nowISO, facts, loc, tr), nil
}

// learningDuplicatePairsOnConn is `_paires_proches`: dot products of the stored rule vectors.
func learningDuplicatePairsOnConn(ctx context.Context, c *sql.Conn, model string, loaded []loadedRule) ([]core.RuleDuplicatePair, error) {
	eligible := map[int64]bool{}
	for _, entry := range loaded {
		if !entry.rule.ToSort && entry.rule.WithdrawnAt == "" {
			eligible[entry.rule.ID] = true
		}
	}
	rows, err := rowMap(ctx, c,
		"SELECT objet_id, vecteur FROM embedding WHERE objet_table='rule' AND modele=? ORDER BY objet_id", model)
	if err != nil {
		return nil, err
	}
	type vector struct {
		id     int64
		values []float32
	}
	vectors := []vector{}
	for _, row := range rows {
		id := mustInt(row, "objet_id")
		if !eligible[id] {
			continue
		}
		values, ok := learningVectorOf(row["vecteur"])
		if ok {
			vectors = append(vectors, vector{id: id, values: values})
		}
	}
	pairs := []core.RuleDuplicatePair{}
	for i := range vectors {
		for j := range vectors[i+1:] {
			other := vectors[i+1+j]
			pairs = append(pairs, core.RuleDuplicatePair{
				A: vectors[i].id, B: other.id, Similarity: learningDot(vectors[i].values, other.values),
			})
		}
	}
	return pairs, nil
}

// learningVectorOf decodes the stored float32 vector (`recherche.depuis_octets`).
func learningVectorOf(value any) ([]float32, bool) {
	var data []byte
	switch typed := value.(type) {
	case []byte:
		data = typed
	case string:
		data = []byte(typed)
	default:
		return nil, false
	}
	values := make([]float32, 0, len(data)/4)
	for offset := 0; offset+4 <= len(data); offset += 4 {
		bits := binary.LittleEndian.Uint32(data[offset : offset+4])
		values = append(values, float32FromBits(bits))
	}
	return values, true
}

func learningDot(a, b []float32) float64 {
	total := 0.0
	limit := len(a)
	if len(b) < limit {
		limit = len(b)
	}
	for i := 0; i < limit; i++ {
		total += float64(a[i]) * float64(b[i])
	}
	return total
}

func float32FromBits(bits uint32) float32 { return math.Float32frombits(bits) }
