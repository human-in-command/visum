//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type aboutSaid struct {
	id         int64
	channel    int64
	receivedAt string
	passage    string
}

type aboutNear struct {
	id      int64
	channel int64
}

type aboutFound struct {
	said      []aboutSaid
	nearby    []aboutNear
	automated []AboutAutomated
	aside     map[int64]bool
}

func (r *aboutRun) loadPeople() (people []core.AboutPerson, names map[int64]string, err error) {
	if r.peopleLoaded {
		return r.peopleList, r.peopleNames, nil
	}
	rows, err := r.c.QueryContext(r.ctx,
		"SELECT p.id, p.nom, p.slug, a.alias FROM personne p LEFT JOIN personne_alias a "+
			"ON a.personne_id=p.id WHERE p.archive_le IS NULL AND p.fusionnee_dans_id IS NULL "+
			"AND p.nature='humain' AND p.est_titulaire=0 AND "+r.db.reachPersonCondition("p")+" ORDER BY p.id")
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	people = []core.AboutPerson{}
	names = map[int64]string{}
	index := map[int64]int{}
	for rows.Next() {
		var id int64
		var nom, slug, alias sql.NullString
		if scanErr := rows.Scan(&id, &nom, &slug, &alias); scanErr != nil {
			return nil, nil, scanErr
		}
		at, known := index[id]
		if !known {
			at = len(people)
			index[id] = at
			people = append(people, core.AboutPerson{ID: id})
			names[id] = nom.String
		}
		for _, value := range []string{nom.String, slug.String, alias.String} {
			if value != "" {
				people[at].Names = append(people[at].Names, value)
			}
		}
	}
	if rowErr := rows.Err(); rowErr != nil {
		return nil, nil, rowErr
	}
	r.peopleLoaded, r.peopleList, r.peopleNames = true, people, names
	return people, names, nil
}

func (r *aboutRun) peopleNamed(text string) ([]AboutPersonRef, error) {
	people, names, err := r.loadPeople()
	if err != nil {
		return nil, err
	}
	out := []AboutPersonRef{}
	for _, id := range core.AboutPeopleNamed(text, people) {
		out = append(out, AboutPersonRef{ID: id, Name: names[id]})
	}
	return out, nil
}

func (r *aboutRun) topicIDs() ([]int64, error) {
	rows, err := rowMap(r.ctx, r.c, "SELECT id, slug, libelle FROM sujet WHERE "+r.db.reachTopicListed("sujet"))
	if err != nil {
		return nil, err
	}
	wanted := core.WithoutAccent(r.subject)
	ids := []int64{}
	for _, row := range rows {
		if wanted == core.WithoutAccent(rowString(row, "slug")) || wanted == core.WithoutAccent(rowString(row, "libelle")) {
			ids = append(ids, mustInt(row, "id"))
		}
	}
	return ids, nil
}

func (r *aboutRun) card(person AboutPersonRef) (AboutCard, error) {
	card := AboutCard{ID: person.ID, Name: person.Name}
	index, err := oneRow(r.ctx, r.c, "SELECT fonction, organisation FROM v_index WHERE personne_id=?", person.ID)
	if err != nil {
		return card, err
	}
	function, organization := "", ""
	if index != nil {
		function, organization = rowString(index, "fonction"), rowString(index, "organisation")
	}
	card.Function, card.Organization = function, organization
	facts, err := rowMap(r.ctx, r.c, "SELECT valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL AND "+
		"source='dit_titulaire' ORDER BY id DESC", person.ID)
	if err != nil {
		return card, err
	}
	said := []string{}
	for _, row := range facts {
		value := rowString(row, "valeur")
		if value != function && value != organization {
			said = append(said, value)
		}
	}
	if text := core.FirstWords(strings.Join(said, " ; "), core.ViewWords); text != "" {
		card.SaidByOwner = core.MaskSecrets(text)
	}
	return card, nil
}

func (r *aboutRun) messages() (aboutFound, error) {
	found := aboutFound{aside: map[int64]bool{}, automated: []AboutAutomated{}}
	if len(r.answer.Results) == 0 {
		return found, nil
	}
	rowsByID, err := r.resultMessages()
	if err != nil {
		return found, err
	}
	r.resultRows = rowsByID
	oneWay, err := r.oneWayMessages(rowsByID)
	if err != nil {
		return found, err
	}
	senders := aboutSenders{byName: map[string][]aboutSaid{}}
	for _, item := range r.answer.Results {
		if row := rowsByID[item.ID]; row != nil {
			r.sortResult(&found, &senders, row, item, oneWay)
		}
	}
	for _, message := range found.said {
		delete(found.aside, message.channel)
	}
	found.automated = senders.summary()
	return found, nil
}

func (r *aboutRun) resultMessages() (map[int64]map[string]any, error) {
	ids := make([]int64, 0, len(r.answer.Results))
	seen := make(map[int64]bool, len(r.answer.Results))
	for _, item := range r.answer.Results {
		if !seen[item.ID] {
			seen[item.ID] = true
			ids = append(ids, item.ID)
		}
	}
	byID := make(map[int64]map[string]any, len(ids))
	for _, chunk := range core.ChunkSlice(ids, 500) {
		rows, err := rowMap(r.ctx, r.c,
			"SELECT "+aboutMessageCols+", auteur_personne_id FROM message WHERE id IN ("+
				placeHolders(len(chunk))+") AND "+unsealedMessageCondition("message"),
			intArgs(chunk)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			byID[mustInt(row, "id")] = row
		}
	}
	return byID, nil
}

type aboutSenders struct {
	order  []string
	byName map[string][]aboutSaid
}

func (s *aboutSenders) add(name string, message aboutSaid) {
	if _, seen := s.byName[name]; !seen {
		s.order = append(s.order, name)
	}
	s.byName[name] = append(s.byName[name], message)
}

func (s *aboutSenders) summary() []AboutAutomated {
	out := []AboutAutomated{}
	for _, name := range s.order {
		list := s.byName[name]
		last := list[0]
		for _, m := range list[1:] {
			if m.receivedAt > last.receivedAt || (m.receivedAt == last.receivedAt && m.id > last.id) {
				last = m
			}
		}
		out = append(out, AboutAutomated{Author: name, Messages: len(list), Last: last.id})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Messages > out[j].Messages })
	return out
}

func (r *aboutRun) sortResult(found *aboutFound, senders *aboutSenders, row map[string]any, item SearchResultItem,
	oneWay map[int64]bool) {
	body := core.MaskSecrets(core.ReadableSearchText(core.StripBanner(rowString(row, "corps_texte"))))
	whole := rowString(row, "objet") + " " + body
	message := aboutSaid{id: mustInt(row, "id"), channel: mustInt(row, "canal_id"), receivedAt: rowString(row, "recu_le")}
	says := r.said(whole)
	if r.automatedIDs[message.id] || oneWay[message.id] {
		if says {
			senders.add(firstText(rowString(row, "auteur_nom"), rowString(row, "auteur_mail"), "?"), message)
			found.aside[message.channel] = true
		}
		return
	}
	if len(found.nearby) < core.ViewShortList && !nearHas(found.nearby, message.channel) {
		found.nearby = append(found.nearby, aboutNear{id: message.id, channel: message.channel})
	}
	if !says {
		return
	}
	passage := ""
	if item.Excerpt != nil {
		passage = *item.Excerpt
	}
	message.passage = body
	if r.said(passage) {
		message.passage = passage
	}
	found.said = append(found.said, message)
}

func nearHas(list []aboutNear, channel int64) bool {
	for _, item := range list {
		if item.channel == channel {
			return true
		}
	}
	return false
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// One-way: writing in three conversations or more, the owner in none.
func (r *aboutRun) oneWayMessages(rowsByID map[int64]map[string]any) (map[int64]bool, error) {
	authors, mailMsgs := r.unknownMailAuthors(rowsByID)
	if len(authors) == 0 {
		return map[int64]bool{}, nil
	}
	byAuthor, err := r.authorMailChannels(authors)
	if err != nil {
		return nil, err
	}
	candidates, channels := oneWayCandidates(byAuthor)
	if len(candidates) == 0 {
		return map[int64]bool{}, nil
	}
	owner, err := r.ownerChannels(channels)
	if err != nil {
		return nil, err
	}
	oneWayAuthor := map[int64]bool{}
	for _, author := range candidates {
		if !touchesAny(byAuthor[author], owner) {
			oneWayAuthor[author] = true
		}
	}
	out := map[int64]bool{}
	for id, author := range mailMsgs {
		if oneWayAuthor[author] {
			out[id] = true
		}
	}
	return out, nil
}

func (r *aboutRun) unknownMailAuthors(rowsByID map[int64]map[string]any) ([]int64, map[int64]int64) {
	seen := map[int64]bool{}
	authors := []int64{}
	mailMsgs := map[int64]int64{}
	for id, row := range rowsByID {
		if r.automatedIDs[id] || r.scope.channels[mustInt(row, "canal_id")].Type != core.ChannelMail {
			continue
		}
		author, ok := mapInt(row, "auteur_personne_id")
		if !ok || r.known[author] {
			continue
		}
		mailMsgs[id] = author
		if !seen[author] {
			seen[author] = true
			authors = append(authors, author)
		}
	}
	return authors, mailMsgs
}

func oneWayCandidates(byAuthor map[int64]map[int64]bool) ([]int64, []int64) {
	candidates := []int64{}
	seenChannels := map[int64]bool{}
	channels := []int64{}
	for author, authorChannels := range byAuthor {
		if len(authorChannels) < core.AboutOneWayThreads {
			continue
		}
		candidates = append(candidates, author)
		for cid := range authorChannels {
			if !seenChannels[cid] {
				seenChannels[cid] = true
				channels = append(channels, cid)
			}
		}
	}
	return candidates, channels
}

func (r *aboutRun) authorMailChannels(authors []int64) (map[int64]map[int64]bool, error) {
	byAuthor := map[int64]map[int64]bool{}
	for _, chunk := range core.ChunkSlice(authors, 500) {
		if err := r.collectAuthorMailChannels(chunk, byAuthor); err != nil {
			return nil, err
		}
	}
	return byAuthor, nil
}

func (r *aboutRun) collectAuthorMailChannels(chunk []int64, byAuthor map[int64]map[int64]bool) (err error) {
	rows, err := r.c.QueryContext(r.ctx,
		"SELECT DISTINCT m.auteur_personne_id, m.canal_id FROM message m JOIN canal c ON c.id=m.canal_id "+
			"WHERE c.type='conversation_mail' AND m.auteur_personne_id IN ("+placeHolders(len(chunk))+")",
		intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var author, channel int64
		if scanErr := rows.Scan(&author, &channel); scanErr != nil {
			return scanErr
		}
		if byAuthor[author] == nil {
			byAuthor[author] = map[int64]bool{}
		}
		byAuthor[author][channel] = true
	}
	return rows.Err()
}

func (r *aboutRun) ownerChannels(channels []int64) (map[int64]bool, error) {
	owner := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(channels, 500) {
		if err := r.collectOwnerChannels(chunk, owner); err != nil {
			return nil, err
		}
	}
	return owner, nil
}

func (r *aboutRun) collectOwnerChannels(chunk []int64, owner map[int64]bool) (err error) {
	rows, err := r.c.QueryContext(r.ctx,
		"SELECT DISTINCT canal_id FROM message WHERE canal_id IN ("+placeHolders(len(chunk))+") "+
			"AND (de_titulaire=1 OR emetteur IN ('titulaire','assistant','assistant_presume'))",
		intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var channel int64
		if scanErr := rows.Scan(&channel); scanErr != nil {
			return scanErr
		}
		owner[channel] = true
	}
	return rows.Err()
}

func touchesAny(channels, owner map[int64]bool) bool {
	for cid := range channels {
		if owner[cid] {
			return true
		}
	}
	return false
}

func (r *aboutRun) ofPerson() ([]int64, error) {
	now, err := core.ParseUTC(r.opts.NowISO)
	if err != nil {
		return nil, err
	}
	since := core.ToUTCISO(now.Add(-time.Duration(core.AboutPersonDays) * 24 * time.Hour))
	rows, err := rowMap(r.ctx, r.c, "SELECT canal_id, MAX(recu_le) AS le FROM message WHERE auteur_personne_id=? "+
		"AND recu_le>=? GROUP BY canal_id ORDER BY le DESC", r.personID, since)
	if err != nil {
		return nil, err
	}
	return r.visibleChannels(rows), nil
}

func (r *aboutRun) ofTopics(topics []int64) ([]int64, error) {
	out := []int64{}
	for _, id := range topics {
		rows, err := rowMap(r.ctx, r.c, "SELECT canal_id, MAX(recu_le) AS le FROM message WHERE sujet_id=? "+
			"GROUP BY canal_id ORDER BY le DESC", id)
		if err != nil {
			return nil, err
		}
		out = append(out, r.visibleChannels(rows)...)
	}
	return out, nil
}

func (r *aboutRun) visibleChannels(rows []map[string]any) []int64 {
	out := []int64{}
	for _, row := range rows {
		if id := mustInt(row, "canal_id"); r.scope.visible[id] {
			out = append(out, id)
		}
	}
	return out
}

func (r *aboutRun) knownNames() ([]string, error) {
	rows, err := rowMap(r.ctx, r.c, "SELECT nom FROM personne WHERE archive_le IS NULL AND "+
		"fusionnee_dans_id IS NULL AND est_titulaire=0 AND "+r.db.reachPersonCondition("personne"))
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, row := range rows {
		names = append(names, rowString(row, "nom"))
	}
	topics, err := rowMap(r.ctx, r.c, "SELECT libelle FROM sujet WHERE "+r.db.reachTopicListed("sujet"))
	if err != nil {
		return nil, err
	}
	for _, row := range topics {
		names = append(names, rowString(row, "libelle"))
	}
	for id := range r.scope.visible {
		if title := r.scope.channels[id].Title; title != nil && *title != "" {
			names = append(names, *title)
		}
	}
	return names, nil
}

func (r *aboutRun) similarPeople(closeNames []string) ([]AboutPersonRef, error) {
	_, byID, best, _, err := scoredPersons(r.ctx, r.c, r.subject)
	if err != nil {
		return nil, err
	}
	sealed, err := r.hiddenPeople()
	if err != nil {
		return nil, err
	}
	scored := []int64{}
	for id, score := range best {
		if score >= SearchScoreThreshold && !sealed[id] {
			scored = append(scored, id)
		}
	}
	sort.Slice(scored, func(i, j int) bool {
		if best[scored[i]] != best[scored[j]] {
			return best[scored[i]] > best[scored[j]]
		}
		return personNameOf(byID[scored[i]]) < personNameOf(byID[scored[j]])
	})
	list := append([]int64{}, scored...)
	names := map[int64]string{}
	for _, id := range scored {
		names[id] = personNameOf(byID[id])
	}
	if len(closeNames) > 0 {
		people, byPerson, nerr := r.loadPeople()
		if nerr != nil {
			return nil, nerr
		}
		for _, name := range closeNames {
			for _, id := range core.AboutPeopleNamed(name, people) {
				list = append(list, id)
				names[id] = byPerson[id]
			}
		}
	}
	out := []AboutPersonRef{}
	for _, id := range core.AboutSimilarIDs(list) {
		out = append(out, AboutPersonRef{ID: id, Name: names[id]})
	}
	return out, nil
}

// The sealed persons a key with a reach is not told of. Read on the connection of the reading:
// a second one would never be free.
func (r *aboutRun) hiddenPeople() (map[int64]bool, error) {
	out := map[int64]bool{}
	if r.db.reach == nil {
		return out, nil
	}
	rows, err := rowMap(r.ctx, r.c, sealedPersonIDsSQL)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[mustInt(row, "id")] = true
	}
	return out, nil
}
