// What the subject of `brief --about` is and where it is said (`_personnes`, `_sujets`, `_fiche`,
// `_messages`, `_sens_unique`, `_de_la_personne`, `_des_sujets`, `_noms` of
// `assistant/services_propos.py`): the people and topics it names, the messages that say it, the
// automated senders among them, and the conversations known to be about it.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// aboutSaid is one message that says the subject: its conversation, its date and the passage that says it.
type aboutSaid struct {
	id         int64
	channel    int64
	receivedAt string
	passage    string
}

// aboutNear is one of the first messages the search gave, whether they say the subject or not.
type aboutNear struct {
	id      int64
	channel int64
}

// aboutFound is what the search gave, sorted.
type aboutFound struct {
	said      []aboutSaid
	nearby    []aboutNear
	automated []AboutAutomated
	aside     map[int64]bool
}

// peopleNamed is the people a text names (`_personnes`): the one with exactly this name, else those
// whose name or alias holds all its words.
func (r *aboutRun) peopleNamed(text string) ([]AboutPersonRef, error) {
	rows, err := rowMap(r.ctx, r.c,
		"SELECT p.id, p.nom, p.slug, p.est_titulaire, a.alias FROM personne p LEFT JOIN personne_alias a "+
			"ON a.personne_id=p.id WHERE p.archive_le IS NULL AND p.fusionnee_dans_id IS NULL "+
			"AND p.nature='humain' AND p.est_titulaire=0 AND "+r.db.reachPersonCondition("p")+" ORDER BY p.id")
	if err != nil {
		return nil, err
	}
	people := []core.AboutPerson{}
	names := map[int64]string{}
	index := map[int64]int{}
	for _, row := range rows {
		id := mustInt(row, "id")
		at, known := index[id]
		if !known {
			at = len(people)
			index[id] = at
			people = append(people, core.AboutPerson{ID: id})
			names[id] = rowString(row, "nom")
		}
		for _, column := range []string{"nom", "slug", "alias"} {
			if value := rowString(row, column); value != "" {
				people[at].Names = append(people[at].Names, value)
			}
		}
	}
	out := []AboutPersonRef{}
	for _, id := range core.AboutPeopleNamed(text, people) {
		out = append(out, AboutPersonRef{ID: id, Name: names[id]})
	}
	return out, nil
}

// topicIDs is the topics whose slug or label is the subject (`_sujets`).
func (r *aboutRun) topicIDs() ([]int64, error) {
	rows, err := rowMap(r.ctx, r.c, "SELECT id, slug, libelle FROM sujet WHERE "+r.db.reachTopicCondition("sujet"))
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

// card is the one person the subject names (`_fiche`).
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

// messages is the messages that say the subject (`_messages`): the best first; the ones closest in
// meaning; the automated senders that say it.
func (r *aboutRun) messages() (aboutFound, error) {
	found := aboutFound{aside: map[int64]bool{}}
	oneWay, err := r.oneWayMessages()
	if err != nil {
		return found, err
	}
	senders := aboutSenders{byName: map[string][]aboutSaid{}}
	for _, item := range r.answer.Results {
		row, qerr := oneRow(r.ctx, r.c, "SELECT id, canal_id, recu_le, objet, corps_texte, auteur_nom, auteur_mail "+
			"FROM message WHERE id=? AND "+unsealedMessageCondition("message"), item.ID)
		if qerr != nil {
			return found, qerr
		}
		if row != nil {
			r.sortResult(&found, &senders, row, item, oneWay)
		}
	}
	for _, message := range found.said {
		delete(found.aside, message.channel)
	}
	found.automated = senders.summary()
	return found, nil
}

// aboutSenders are the automated senders that say the subject, in the order they were met.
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

// summary is how many mails each sender sent and the last one, the most first.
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

// sortResult files one result of the search: an automated sender that says the subject, one of the
// closest messages, a message that says it.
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

// firstText is the first text that is not empty.
func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// oneWayMessages is the mails of those who write and write again to someone who never wrote to them: in
// three conversations or more, the owner in none (`_sens_unique`).
func (r *aboutRun) oneWayMessages() (map[int64]bool, error) {
	known, err := searchKnownPersonIDs(r.ctx, r.c)
	if err != nil {
		return nil, err
	}
	ownerRows, err := rowMap(r.ctx, r.c, "SELECT DISTINCT canal_id FROM message WHERE de_titulaire=1 OR emetteur IN "+
		"('titulaire','assistant','assistant_presume')")
	if err != nil {
		return nil, err
	}
	owner := map[int64]bool{}
	for _, row := range ownerRows {
		owner[mustInt(row, "canal_id")] = true
	}
	rows, err := rowMap(r.ctx, r.c, "SELECT m.id, m.canal_id, m.auteur_personne_id FROM message m JOIN canal c ON c.id=m.canal_id "+
		"WHERE c.type='conversation_mail' AND m.auteur_personne_id IS NOT NULL")
	if err != nil {
		return nil, err
	}
	byAuthor := map[int64][]aboutNear{}
	for _, row := range rows {
		author := mustInt(row, "auteur_personne_id")
		if !known[author] {
			byAuthor[author] = append(byAuthor[author], aboutNear{id: mustInt(row, "id"), channel: mustInt(row, "canal_id")})
		}
	}
	out := map[int64]bool{}
	for _, mails := range byAuthor {
		channels := map[int64]bool{}
		touchesOwner := false
		for _, mail := range mails {
			channels[mail.channel] = true
			touchesOwner = touchesOwner || owner[mail.channel]
		}
		if len(channels) >= core.AboutOneWayThreads && !touchesOwner {
			for _, mail := range mails {
				out[mail.id] = true
			}
		}
	}
	return out, nil
}

// ofPerson is the conversations the person wrote in lately, visible, the latest first
// (`_de_la_personne`).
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

// ofTopics is the conversations that hold messages of the topics, visible, the latest first
// (`_des_sujets`).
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

// knownNames is what the subject may be a misspelling of (`_noms`): the people, the topics and the
// conversations.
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
	topics, err := rowMap(r.ctx, r.c, "SELECT libelle FROM sujet WHERE "+r.db.reachTopicCondition("sujet"))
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

// similarPeople is the people the subject may be when nothing says it: those scoring at the search
// threshold, then those the close names designate.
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
	for _, name := range closeNames {
		named, nerr := r.peopleNamed(name)
		if nerr != nil {
			return nil, nerr
		}
		for _, person := range named {
			list = append(list, person.ID)
			names[person.ID] = person.Name
		}
	}
	out := []AboutPersonRef{}
	for _, id := range core.AboutSimilarIDs(list) {
		out = append(out, AboutPersonRef{ID: id, Name: names[id]})
	}
	return out, nil
}

// hiddenPeople is the sealed persons a key with a reach is not told of, none without a reach. On the connection of the
// reading: a second one would never be free.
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
