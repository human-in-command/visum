// The meeting view of `brief` (ported from `vue_reunion` of `assistant/services_vues.py`): what to
// have in mind for a meeting — the event, its people, their recent exchanges and open cases, and the
// rules for the meeting. Reading only. Recent exchanges are read through the ported exchange selection; the
// "open with them" triage mapping awaits the triage store unit, which owns the processing states.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// BriefMeetingEventLine is the event of the meeting view.
type BriefMeetingEventLine struct {
	ID          int64              `json:"id"`
	Subject     *string            `json:"subject"`
	StartLocal  *string            `json:"start_local"`
	EndLocal    *string            `json:"end_local"`
	Cancelled   bool               `json:"cancelled"`
	Organizer   *string            `json:"organizer"`
	OwnerAnswer *string            `json:"owner_answer"`
	Decision    *BriefDecisionLine `json:"decision"`
}

// BriefAttendeeLine is one person at the meeting.
type BriefAttendeeLine struct {
	Name   string  `json:"name"`
	Answer *string `json:"answer,omitempty"`
	Role   *string `json:"role,omitempty"`
}

// BriefMessageLine is one exchange shown in the meeting view (`_message`).
type BriefMessageLine struct {
	ID      int64  `json:"id"`
	Author  string `json:"author"`
	AtLocal string `json:"at_local"`
	Excerpt string `json:"excerpt"`
}

// BriefCaseRef is one open case of a person.
type BriefCaseRef struct {
	ID    int64   `json:"id"`
	Title *string `json:"title"`
}

// BriefPersonLine is one person of the meeting with what is open or recent with them.
type BriefPersonLine struct {
	ID        int64              `json:"id"`
	Name      string             `json:"name"`
	Slug      string             `json:"slug"`
	Exchanges []BriefMessageLine `json:"exchanges,omitempty"`
	Cases     []BriefCaseRef     `json:"cases,omitempty"`
}

// BriefMeetingResult is the answer of `brief meeting` (`vue_reunion`).
type BriefMeetingResult struct {
	View          string                `json:"view"`
	Event         BriefMeetingEventLine `json:"event"`
	Attendees     []BriefAttendeeLine   `json:"attendees"`
	MoreAttendees *string               `json:"more_attendees,omitempty"`
	NoExchanges   *string               `json:"no_exchanges,omitempty"`
	People        []BriefPersonLine     `json:"people,omitempty"`
	MorePeople    *string               `json:"more_people,omitempty"`
	Rules         []BriefRuleLine       `json:"rules"`
	MoreRules     *string               `json:"more_rules,omitempty"`
}

const briefNoSpaceText = "the space of this meeting is not known: no exchange is shown"

// briefMessageLineOf renders one message for the brief (`_message` without the readable-body cut:
// the stored text, banner and secrets removed, then the first words — more for the owner's own).
func briefMessageLineOf(row map[string]any, loc *time.Location) BriefMessageLine {
	author := rowString(row, "auteur_nom")
	if author == "" {
		author = rowString(row, "auteur_mail")
	}
	text := rowString(row, "corps_texte")
	if stripped := core.StripBanner(text); stripped != "" {
		text = stripped
	}
	if text == "" {
		text = rowString(row, "objet")
	}
	text = core.MaskSecrets(core.ReadableSearchText(text))
	fromOwner := mustInt(row, "de_titulaire") != 0
	sender := rowString(row, "emetteur")
	if sender == "titulaire" || sender == "assistant" || sender == "assistant_presume" { //nolint:misspell // stored sender values, shared with Python
		fromOwner = true
	}
	words := core.ViewWords
	if fromOwner {
		words = core.ViewOwnerWords
	}
	at := ""
	if parsed, err := core.ParseUTC(rowString(row, "recu_le")); err == nil {
		at = core.LocalISO(parsed, loc)
	}
	return BriefMessageLine{ID: mustInt(row, "id"), Author: author, AtLocal: at, Excerpt: core.FirstWords(text, words)}
}

func briefExchangesOf(ctx context.Context, c *sql.Conn, personID int64, nature string, spaceID *int64, closePerson bool, sinceISO string, seen map[int64]bool, loc *time.Location) ([]BriefMessageLine, error) {
	candidates, err := exchangeSelection(ctx, c, personID, nature, spaceID, &sinceISO, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(candidates) > 200 {
		candidates = candidates[len(candidates)-200:]
	}
	messages := make([]core.MeetingMessage, 0, len(candidates))
	for _, candidate := range candidates {
		messages = append(messages, core.MeetingMessage{
			ID: candidate.ID, ReceivedAt: candidate.ReceivedAt,
			FromOwner: candidate.FromOwner, Direct: candidate.ChannelType == "chat_1a1",
		})
	}
	kept := core.LatestMeetingMessages(messages, closePerson, sinceISO, seen)
	for _, item := range kept {
		seen[item.ID] = true
	}
	out := []BriefMessageLine{}
	for _, item := range kept {
		row, err := oneRow(ctx, c, "SELECT * FROM message WHERE id=?", item.ID)
		if err != nil {
			return nil, err
		}
		if row == nil {
			continue
		}
		out = append(out, briefMessageLineOf(row, loc))
	}
	return out, nil
}

func briefMeetingPeople(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, attendees []core.AgendaAttendee, nowISO string, loc *time.Location) ([]BriefPersonLine, *string, error) {
	presentIDs := []int64{}
	var organizerID *int64
	for _, attendee := range attendees {
		if attendee.PersonID != nil {
			presentIDs = append(presentIDs, *attendee.PersonID)
			if attendee.Role == "organizer" {
				id := *attendee.PersonID
				organizerID = &id
			}
		}
	}
	ordered := core.OrderAttendees(presentIDs, organizerID, map[int64]bool{})
	seen := map[int64]bool{}
	people := []BriefPersonLine{}
	leftPeople := 0
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, nil, err
	}
	for _, personID := range ordered {
		if len(people) >= core.ViewPeopleShown {
			leftPeople++
			continue
		}
		row, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", personID)
		if err != nil {
			return nil, nil, err
		}
		if row == nil {
			continue
		}
		closePerson := organizerID != nil && personID == *organizerID || len(attendees) == 1
		daysBack := core.ViewOtherDays
		if closePerson {
			daysBack = core.ViewNearDays
		}
		sinceISO := core.ToUTCISO(now.AddDate(0, 0, -daysBack))
		exchanges, err := briefExchangesOf(ctx, c, personID, rowString(row, "nature"), ev.SpaceID, closePerson, sinceISO, seen, loc)
		if err != nil {
			return nil, nil, err
		}
		caseRows, err := rowMap(ctx, c,
			"SELECT d.id, d.titre FROM dossier d JOIN dossier_personne x ON x.dossier_id=d.id "+
				"WHERE x.personne_id=? AND d.etat IN ('ouvert','attente_titulaire','attente_tiers') ORDER BY d.id DESC LIMIT ?",
			personID, core.ViewShortList) //nolint:misspell // stored case states, shared with Python
		if err != nil {
			return nil, nil, err
		}
		line := BriefPersonLine{ID: personID, Name: rowString(row, "nom"), Slug: rowString(row, "slug")}
		if len(exchanges) > 0 {
			line.Exchanges = exchanges
		}
		for _, caseRow := range caseRows {
			line.Cases = append(line.Cases, BriefCaseRef{ID: mustInt(caseRow, "id"), Title: textPtr(caseRow, "titre")})
		}
		people = append(people, line)
	}
	var more *string
	if leftPeople > 0 {
		more = briefMore(leftPeople)
	}
	return people, more, nil
}

// BriefMeeting is `brief meeting` (`vue_reunion`) for the event a reference names.
func (d *DB) BriefMeeting(ctx context.Context, ref string, nowISO string, loc *time.Location) (BriefMeetingResult, error) {
	result := BriefMeetingResult{View: "meeting", Attendees: []BriefAttendeeLine{}, Rules: []BriefRuleLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		ev, err := agendaEventByRefOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		if ev == nil {
			return agendaEventNotFound(ref)
		}
		decisions, err := agendaDecisionsOnConn(ctx, c)
		if err != nil {
			return err
		}
		result.Event = BriefMeetingEventLine{
			ID: ev.ID, Subject: ev.Subject, StartLocal: localPtr(ev.StartISO, loc),
			EndLocal: localPtr(ev.EndISO, loc), Cancelled: ev.Cancelled, Organizer: ev.OrganizerName,
			OwnerAnswer: ev.OwnerAnswer,
			Decision:    briefDecisionLineOf(core.CurrentAgendaDecision(*ev, decisions)),
		}
		infos, err := newAgendaPeopleInfo(ctx, c)
		if err != nil {
			return err
		}
		attendees, err := agendaAttendees(ctx, c, *ev, infos)
		if err != nil {
			return err
		}
		others := []core.AgendaAttendee{}
		for _, attendee := range attendees {
			if !attendee.IsOwner {
				others = append(others, attendee)
			}
		}
		shownAttendees, leftAttendees := core.CutList(others, core.ViewAttendeesShown)
		for _, attendee := range shownAttendees {
			line := BriefAttendeeLine{Name: attendee.Name, Answer: attendee.Answer}
			if attendee.Role != "" && attendee.Role != "required" {
				role := attendee.Role
				line.Role = &role
			}
			result.Attendees = append(result.Attendees, line)
		}
		if leftAttendees > 0 {
			result.MoreAttendees = briefMore(leftAttendees)
		}
		if ev.SpaceID == nil {
			text := briefNoSpaceText
			result.NoExchanges = &text
		} else {
			people, morePeople, err := briefMeetingPeople(ctx, c, *ev, others, nowISO, loc)
			if err != nil {
				return err
			}
			result.People = people
			result.MorePeople = morePeople
		}
		targetSet := core.RuleTargetSet{}
		for _, attendee := range others {
			if attendee.PersonID != nil {
				targetSet.Person = append(targetSet.Person, *attendee.PersonID)
			}
		}
		if ev.SpaceID != nil {
			targetSet.Space = []int64{*ev.SpaceID}
		}
		rules, moreRules, err := briefRulesFor(ctx, c, "meeting", targetSet, nowISO, loc)
		if err != nil {
			return err
		}
		result.Rules = rules
		result.MoreRules = moreRules
		return nil
	})
	if err != nil {
		return BriefMeetingResult{}, err
	}
	return result, nil
}

func agendaEventNotFound(ref string) error {
	short := strings.TrimSpace(ref)
	if len([]rune(short)) > 30 {
		short = string([]rune(short)[:30])
	}
	return &core.AppError{Code: "evenement_introuvable", Reason: "event \"" + short + "\": no match in the database (see `visum agenda list`)"} //nolint:misspell // catalogue internal code
}
