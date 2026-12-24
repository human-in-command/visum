// The rest of `brief --about` (`_reunions`, `_traces` and `_regles` of `assistant/services_propos.py`):
// the meetings, the cases, notes and log entries, and the rules that say the subject or aim at it.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// meetings is the meetings of the month either side that say the subject, or that the person attends
// (`_reunions`): the last passed ones and the next ones, three of each.
func (r *aboutRun) meetings() ([]AboutMeeting, *string, error) {
	now, err := core.ParseUTC(r.opts.NowISO)
	if err != nil {
		return nil, nil, err
	}
	window := time.Duration(core.AboutMeetingDays) * 24 * time.Hour
	events, err := agendaEventsQuery(r.ctx, r.c, core.ToUTCISO(now.Add(-window)), core.ToUTCISO(now.Add(window)),
		r.opts.NowISO, true, r.opts.Location)
	if err != nil {
		return nil, nil, err
	}
	decisions, err := agendaDecisionsOnConn(r.ctx, r.c)
	if err != nil {
		return nil, nil, err
	}
	infos, err := newAgendaPeopleInfo(r.ctx, r.c)
	if err != nil {
		return nil, nil, err
	}
	past, future := []AboutMeeting{}, []AboutMeeting{}
	for _, event := range events {
		if r.opts.SpaceID != nil && (event.SpaceID == nil || *event.SpaceID != *r.opts.SpaceID) {
			continue
		}
		subject := ""
		if event.Subject != nil {
			subject = *event.Subject
		}
		if !r.said(subject) {
			attends, aerr := r.attends(event, infos)
			if aerr != nil {
				return nil, nil, aerr
			}
			if !attends {
				continue
			}
		}
		meeting := AboutMeeting{ID: event.ID, Subject: event.Subject, Cancelled: event.Cancelled,
			StartLocal: localPtr(event.StartISO, r.opts.Location)}
		if current := core.CurrentAgendaDecision(event, decisions); current != nil {
			meeting.Decision = &AboutDecision{Decision: current.Decision, Label: core.AgendaDecisionLabel(current.Decision),
				Source: current.Source, Reason: nonEmptyText(current.Reason)}
		}
		if event.EndISO < r.opts.NowISO {
			past = append(past, meeting)
		} else {
			future = append(future, meeting)
		}
	}
	left := max(0, len(past)-core.ViewShortList) + max(0, len(future)-core.ViewShortList)
	list := append(append([]AboutMeeting{}, past[max(0, len(past)-core.ViewShortList):]...),
		future[:min(len(future), core.ViewShortList)]...)
	if left > 0 {
		return list, r.more(left), nil
	}
	return list, nil, nil
}

// nonEmptyText is the text when it says something.
func nonEmptyText(text *string) *string {
	if text == nil || *text == "" {
		return nil
	}
	return text
}

// attends reports whether the person the subject names attends the event.
func (r *aboutRun) attends(event core.AgendaEvent, infos *agendaPeopleInfo) (bool, error) {
	if r.personID == 0 {
		return false, nil
	}
	attendees, err := shownAgendaAttendees(r.ctx, r.c, event, infos)
	if err != nil {
		return false, err
	}
	for _, attendee := range attendees {
		if attendee.PersonID != nil && *attendee.PersonID == r.personID {
			return true, nil
		}
	}
	return false, nil
}

// traces is the cases, the notes and the log entries that say the subject, the open cases first then the
// latest (`_traces`). With a space: those of its messages.
func (r *aboutRun) traces() ([]AboutTrace, error) {
	out := []AboutTrace{}
	for _, table := range []string{"dossier", "note", "journal"} {
		documents, err := r.db.loadSearchFicheDocuments(r.ctx, r.c, []string{table}, func(core.SearchKey) bool { return true })
		if err != nil {
			return nil, err
		}
		ordered := make([]core.IndexedDocument, 0, len(documents))
		for _, doc := range documents {
			ordered = append(ordered, doc)
		}
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
		for _, doc := range ordered {
			trace, keep, terr := r.trace(doc)
			if terr != nil {
				return nil, terr
			}
			if keep {
				out = append(out, trace)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		openI, openJ := out[i].State != nil && *out[i].State == "ouvert", out[j].State != nil && *out[j].State == "ouvert"
		if openI != openJ {
			return openI
		}
		return derefText(out[i].AtLocal) > derefText(out[j].AtLocal)
	})
	return out, nil
}

func derefText(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// trace is one document as a trace, and whether it says the subject in the space asked.
func (r *aboutRun) trace(doc core.IndexedDocument) (AboutTrace, bool, error) {
	if !r.said(core.FullDocumentText(doc)) {
		return AboutTrace{}, false, nil
	}
	// under a reach, as with a space, a trace shows only when a message the call sees holds it
	if r.opts.SpaceID != nil || r.db.reach != nil {
		inSpace, err := r.inSpace(doc)
		if err != nil || !inSpace {
			return AboutTrace{}, false, err
		}
	}
	trace := AboutTrace{Type: doc.Table, ID: doc.ID,
		Excerpt: core.WordsAround(core.MaskSecrets(core.ReadableSearchText(doc.Text)), r.said, core.ViewOwnerWords)}
	meta, err := r.db.searchMetaOnConn(r.ctx, r.c, core.SearchKey{Table: doc.Table, ID: doc.ID}, r.opts.Location)
	if err != nil {
		return trace, false, err
	}
	if meta != nil {
		trace.AtLocal = meta.Date
	}
	if doc.Table == "dossier" {
		row, qerr := oneRow(r.ctx, r.c, "SELECT etat FROM dossier WHERE id=?", doc.ID)
		if qerr != nil {
			return trace, false, qerr
		}
		if row != nil {
			state := rowString(row, "etat")
			trace.State = &state
		}
	}
	return trace, true, nil
}

// inSpace reports whether a trace belongs to a message of a visible conversation.
func (r *aboutRun) inSpace(doc core.IndexedDocument) (bool, error) {
	ids := []string{"0"}
	if len(r.scope.visible) > 0 {
		ids = ids[:0]
		for id := range r.scope.visible {
			ids = append(ids, strconv.FormatInt(id, 10))
		}
	}
	list := strings.Join(ids, ",")
	id := strconv.FormatInt(doc.ID, 10)
	var query string
	switch doc.Table {
	case "dossier":
		query = "SELECT 1 FROM message m WHERE m.dossier_id=" + id
	case "journal":
		query = "SELECT 1 FROM journal j JOIN message m ON m.id=j.message_id WHERE j.id=" + id
	default:
		query = "SELECT 1 FROM note n LEFT JOIN piece q ON n.objet_table='piece' AND q.id=n.objet_id JOIN message m " +
			"ON m.id=CASE n.objet_table WHEN 'message' THEN n.objet_id ELSE q.message_id END " +
			"WHERE n.objet_table IN ('message','piece') AND n.id=" + id
	}
	row, err := oneRow(r.ctx, r.c, query+" AND m.canal_id IN ("+list+")")
	return row != nil, err
}

// rules is the rules in force that aim at the person or the topics, or say the subject, the latest first
// (`_regles`).
func (r *aboutRun) rules(topics []int64) ([]BriefRuleLine, error) {
	loaded, err := loadRulesOnConn(r.ctx, r.c)
	if err != nil {
		return nil, err
	}
	out := []BriefRuleLine{}
	for i := len(loaded) - 1; i >= 0; i-- {
		rule := loaded[i].rule
		if !core.RuleIsActive(rule, r.opts.NowISO) {
			continue
		}
		if r.opts.SpaceID != nil && len(rule.Targets.Space) > 0 && !containsID(rule.Targets.Space, *r.opts.SpaceID) {
			continue
		}
		aimed := (r.personID != 0 && containsID(rule.Targets.Person, r.personID)) || anyID(rule.Targets.Topic, topics)
		if aimed || r.said(rule.Text) {
			out = append(out, BriefRuleLine{ID: rule.ID, Text: core.FirstWords(rule.Text, core.ViewOwnerWords),
				ToSort: rule.ToSort, EndsAt: localPtr(rule.EndsAt, r.opts.Location)})
		}
	}
	return out, nil
}

func anyID(ids, wanted []int64) bool {
	for _, id := range ids {
		if containsID(wanted, id) {
			return true
		}
	}
	return false
}
