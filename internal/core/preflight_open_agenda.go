// Pure helpers for opening a calendar pre-flight (`preflight open --action agenda`, ported from
// `services_agenda.preparer_ouverture`, `analyse_action`, `_virtuel`, `pids_pour_le_mode`, `contexte_rendu`,
// `_resume_decision`, `rendu_reunion`, `_declare`, and `services_preflight.cmd_ouvrir` calendar hooks).
// Pure: events, decisions, attendees and fields in; conflicts, alerts and ordered JSON values out.

package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Constants for the calendar pseudo-channel (`canal_agenda`).
const (
	AgendaChannelRef   = "agenda"
	AgendaChannelTitle = "Agenda"
)

// agendaScheduleFields are the `--fields` tokens that change schedule or availability (`CHAMPS_HORAIRE`).
var agendaScheduleFields = map[string]bool{
	"debut": true, "fin": true, "montre_comme": true, "journee": true, //nolint:misspell // stored French field names
	"start": true, "end": true, "shown_as": true, "shown-as": true, "day": true,
}

// AgendaOpenPrepared holds the pure analysis output for opening a calendar pre-flight.
type AgendaOpenPrepared struct {
	Operation         string
	Answer            string
	Event             *AgendaEvent
	Fields            CalendarFields
	IsMeeting         bool
	Invitees          []CalendarInvitee
	InviteeDetails    map[string]MailRecipientDetail
	OwnerDomains      []string
	Outside           []CalendarInvitee
	Attendees         []AgendaAttendee
	Decision          *AgendaDecision
	Commitment        CalendarCommitment
	Committed         []AgendaOverlap
	Lifted            []AgendaOverlap
	LinkedBlock       *LinkedEvent
	Alerts            []PreflightAlert
	ToAsk             []string
	ModePIDs          []int64
	DefaultRecipients []string
}

// ParseAgendaTimeTranslated parses a user-supplied timestamp to UTC ISO with translated errors (`parse_heure`).
func ParseAgendaTimeTranslated(text string, loc *time.Location, tr *Translator) (string, error) {
	t := strings.TrimSpace(text)
	if i := strings.IndexByte(t, ' '); i >= 0 {
		t = t[:i] + "T" + t[i+1:]
	}
	if !agendaTimePattern.MatchString(t) {
		return "", &AppError{Reason: tr.T("msg.agenda.time_unreadable", StringParam("text", text))}
	}
	parsed, err := ParseAgendaTime(text, loc)
	if err != nil {
		return "", &AppError{Reason: err.Error()}
	}
	return parsed, nil
}

// DayWindowTranslated parses `YYYY-MM-DD` or `YYYY-MM-DD..YYYY-MM-DD` to a local midnight UTC ISO window with
// translated errors (`plage_journee`).
func DayWindowTranslated(text string, loc *time.Location, maxDays int, tr *Translator) (string, string, error) {
	if maxDays <= 0 {
		maxDays = 366
	}
	t := strings.TrimSpace(text)
	match := agendaDatePattern.FindStringSubmatch(t)
	if match == nil {
		return "", "", &AppError{Reason: tr.T("msg.agenda.day_unreadable", StringParam("text", text))}
	}
	first, err := time.Parse("2006-01-02", match[1])
	if err != nil {
		return "", "", &AppError{Reason: tr.T("msg.agenda.day_nonexistent", StringParam("text", text))}
	}
	lastText := match[2]
	if lastText == "" {
		lastText = match[1]
	}
	last, err := time.Parse("2006-01-02", lastText)
	if err != nil {
		return "", "", &AppError{Reason: tr.T("msg.agenda.day_nonexistent", StringParam("text", text))}
	}
	if last.Before(first) {
		return "", "", &AppError{Reason: tr.T("msg.agenda.day_reversed",
			StringParam("last", lastText), StringParam("first", match[1]))}
	}
	if int(last.Sub(first).Hours()/24)+1 > maxDays {
		return "", "", &AppError{Reason: tr.T("msg.agenda.day_too_long", IntParam("max", int64(maxDays)))}
	}
	return agendaDayMidnight(first, loc), agendaDayMidnight(last.AddDate(0, 0, 1), loc), nil
}

// AgendaModifyTimeFlags converts `--fields` (defaulting to `debut,fin,montre_comme`) into CalendarFields carrying a
// schedule marker iff any field touches schedule or availability (`CHAMPS_HORAIRE`).
func AgendaModifyTimeFlags(rawFields string) CalendarFields {
	spec := strings.TrimSpace(rawFields)
	if spec == "" {
		spec = "debut,fin,montre_comme" //nolint:misspell // internal default field names shared with Python
	}
	for _, token := range strings.Split(spec, ",") {
		if agendaScheduleFields[strings.TrimSpace(token)] {
			marker := "1"
			return CalendarFields{Start: &marker}
		}
	}
	return CalendarFields{}
}

// virtualAgendaEvent returns the event shape after applying `fields` (`_virtuel`).
func virtualAgendaEvent(ev *AgendaEvent, fields CalendarFields) AgendaEvent {
	var v AgendaEvent
	if ev != nil {
		v = *ev
	} else {
		ans := agendaOrganizerAnswer
		shown := "busy"
		v = AgendaEvent{
			Ref: "creation", OwnerAnswer: &ans, Block: true, IsOrganizer: true, ShownAs: &shown,
		}
	}
	if fields.Start != nil && *fields.Start != "" {
		v.StartISO = *fields.Start
	}
	if fields.End != nil && *fields.End != "" {
		v.EndISO = *fields.End
	}
	if fields.ShownAs != nil && *fields.ShownAs != "" {
		s := *fields.ShownAs
		v.ShownAs = &s
	}
	if fields.AllDay != nil && *fields.AllDay {
		v.AllDay = true
	}
	return v
}

// AgendaActionConflicts computes overlaps committed and lifted by a calendar action (`analyse_action`).
func AgendaActionConflicts(operation, answer string, ev *AgendaEvent, fields CalendarFields,
	allEvents []AgendaEvent, linked [][2]int64, loc *time.Location) ([]AgendaOverlap, []AgendaOverlap, error) {
	if ev == nil && operation != CalendarCreate && operation != CalendarMeeting {
		return nil, nil, nil
	}
	var before []AgendaOverlap
	if ev != nil {
		var err error
		if before, err = OverlapsWith(*ev, allEvents, linked, loc); err != nil {
			return nil, nil, err
		}
	}
	switch operation {
	case CalendarReply:
		if answer == CalendarAnswerAccept || answer == CalendarAnswerTentative {
			return before, nil, nil
		}
		return nil, before, nil
	case CalendarDelete:
		return nil, before, nil
	case CalendarCreate, CalendarModify, CalendarMeeting:
		return agendaVirtualConflicts(operation == CalendarModify, ev, fields, before, allEvents, linked, loc)
	default:
		return nil, nil, nil
	}
}

func agendaVirtualConflicts(isModify bool, ev *AgendaEvent, fields CalendarFields, before []AgendaOverlap,
	allEvents []AgendaEvent, linked [][2]int64, loc *time.Location) ([]AgendaOverlap, []AgendaOverlap, error) {
	after := virtualAgendaEvent(ev, fields)
	var committed []AgendaOverlap
	if after.StartISO != "" && after.EndISO != "" {
		var err error
		if committed, err = OverlapsWith(after, allEvents, linked, loc); err != nil {
			return nil, nil, err
		}
	}
	if !isModify {
		return committed, nil, nil
	}
	return committed, excludeOverlapIDs(before, committed), nil
}

func excludeOverlapIDs(overlaps, drop []AgendaOverlap) []AgendaOverlap {
	if len(overlaps) == 0 || len(drop) == 0 {
		return overlaps
	}
	dropIDs := make(map[int64]bool, len(drop))
	for _, c := range drop {
		dropIDs[c.Event.ID] = true
	}
	kept := make([]AgendaOverlap, 0, len(overlaps))
	for _, l := range overlaps {
		if !dropIDs[l.Event.ID] {
			kept = append(kept, l)
		}
	}
	return kept
}

// AgendaModePIDs returns the interlocutor IDs kept by the send-mode matrix (`pids_pour_le_mode`): the organizer alone
// when known and not the owner, otherwise empty.
func AgendaModePIDs(attendees []AgendaAttendee) []int64 {
	for _, a := range attendees {
		if a.Role == "organisateur" { //nolint:misspell // stored role name shared with Python
			if a.PersonID != nil && !a.IsOwner {
				return []int64{*a.PersonID}
			}
			return nil
		}
	}
	return nil
}

// AgendaDefaultRecipients returns the default recipient references for a calendar pre-flight (`destinataires_defaut`):
// known non-owner attendee IDs, or the first owner person ID when none.
func AgendaDefaultRecipients(attendees []AgendaAttendee, ownerIDs []int64) []string {
	out := []string{}
	for _, a := range attendees {
		if a.PersonID != nil && !a.IsOwner {
			out = append(out, strconv.FormatInt(*a.PersonID, 10))
		}
	}
	if len(out) > 0 {
		return out
	}
	if len(ownerIDs) > 0 {
		return []string{strconv.FormatInt(ownerIDs[0], 10)}
	}
	return out
}

// FilterDefaultAgendaTopicAlerts strips the free-topic framing alert and its question when the topic is the synthetic
// default `agenda : <operation>` (`cmd_ouvrir`).
func FilterDefaultAgendaTopicAlerts(alerts []PreflightAlert, toAsk []string, topicText string, tr *Translator) ([]PreflightAlert, []string) {
	keptAlerts := make([]PreflightAlert, 0, len(alerts))
	for _, a := range alerts {
		if a.Code != "sujet_a_cadrer" { //nolint:misspell // alert code shared with Python
			keptAlerts = append(keptAlerts, a)
		}
	}
	dropQ := tr.T("preflight.demander_sujet", StringParam("sujet", topicText)) //nolint:misspell // catalogue key shared with Python
	keptAsk := make([]string, 0, len(toAsk))
	for _, q := range toAsk {
		if q != dropQ {
			keptAsk = append(keptAsk, q)
		}
	}
	return keptAlerts, keptAsk
}

// AgendaOpenNextStep renders `etape_suivante` for a calendar pre-flight (`msg.services_preflight.next_step_agenda`).
func AgendaOpenNextStep(reference string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_step_agenda", StringParam("ref", reference))
}

// AgendaDecisionSummaryValue renders one standing meeting decision (`_resume_decision`).
func AgendaDecisionSummaryValue(d *AgendaDecision, loc *time.Location, tr *Translator) Value {
	if d == nil {
		return NullValue()
	}
	scope := tr.T("msg.services_agenda.scope_occurrence")
	if strings.HasPrefix(d.Key, "serie:") {
		scope = tr.T("msg.services_agenda.scope_series")
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "id", Value: IntValue(d.ID)},
		Field{Key: "decision", Value: StringValue(d.Decision)},
		Field{Key: "libelle", Value: StringValue(decisionLabel(d.Decision, tr))}, //nolint:misspell // stored key shared with Python
		Field{Key: "source", Value: StringValue(d.Source)},
		Field{Key: "raison", Value: optString(d.Reason)}, //nolint:misspell // stored key shared with Python
		Field{Key: "depuis_paris", Value: agendaLocalValue(d.ValidFrom, loc)},
		Field{Key: "portee", Value: StringValue(scope)}, //nolint:misspell // stored key shared with Python
	))
}

// AgendaDeclaredValue renders what the pre-flight declaration announces of the event (`_declare`).
func AgendaDeclaredValue(fields CalendarFields, loc *time.Location, tr *Translator) Value {
	obj := NewOrderedObject()
	if fields.Private != nil && *fields.Private {
		obj.Set("prive", StringValue(tr.T("msg.services_agenda.private_yes"))) //nolint:misspell // stored key shared with Python
	}
	if fields.Calendar != nil && *fields.Calendar != "" {
		obj.Set("agenda", StringValue(*fields.Calendar))
	}
	if fields.AllDay != nil && *fields.AllDay && fields.Start != nil && fields.End != nil {
		startLocal := formatAgendaLocal(*fields.Start, loc)
		endLocal := formatAgendaLocal(*fields.End, loc)
		if len(startLocal) >= 10 {
			startLocal = startLocal[:10]
		}
		if len(endLocal) >= 10 {
			endLocal = endLocal[:10]
		}
		obj.Set("journee_entiere", StringValue(tr.T("msg.services_agenda.all_day_yes", //nolint:misspell // stored key shared with Python
			StringParam("start", startLocal), StringParam("end", endLocal))))
	} else if fields.Start != nil && *fields.Start != "" && fields.End != nil && *fields.End != "" {
		obj.Set("horaire_paris", StringValue(fmt.Sprintf("%s -> %s", //nolint:misspell // stored key shared with Python
			formatAgendaLocal(*fields.Start, loc), formatAgendaLocal(*fields.End, loc))))
	}
	return ObjectValue(obj)
}

// AgendaMeetingRenderValue renders the meeting preview block (`rendu_reunion`).
func AgendaMeetingRenderValue(fields CalendarFields, details map[string]MailRecipientDetail,
	ownerDomains []string, loc *time.Location, tr *Translator) Value {
	outsideSet := map[string]bool{}
	for _, inv := range InviteesOutside(fields.Invitees, ownerDomains) {
		outsideSet[inv.Address] = true
	}
	schedule := NullValue()
	if fields.Start != nil && *fields.Start != "" && fields.End != nil && *fields.End != "" {
		schedule = StringValue(fmt.Sprintf("%s -> %s",
			formatAgendaLocal(*fields.Start, loc), formatAgendaLocal(*fields.End, loc)))
	}
	participants := make([]Value, len(fields.Invitees))
	for i, inv := range fields.Invitees {
		name := inv.Address
		if det, ok := details[inv.Address]; ok && det.Name != "" {
			name = det.Name
		}
		participants[i] = ObjectValue(NewOrderedObject(
			Field{Key: "adresse", Value: StringValue(inv.Address)}, //nolint:misspell // stored key shared with Python
			Field{Key: "role", Value: StringValue(inv.Role)},
			Field{Key: "nom", Value: StringValue(name)},
			Field{Key: "hors_domaine", Value: BoolValue(outsideSet[inv.Address])}, //nolint:misspell // stored key shared with Python
		))
	}
	teamsText := tr.T("msg.services_agenda.teams_no")
	if fields.Teams != nil && *fields.Teams {
		teamsText = tr.T("msg.services_agenda.teams_yes")
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "objet", Value: optString(fields.Subject)},
		Field{Key: "horaire_paris", Value: schedule}, //nolint:misspell // stored key shared with Python
		Field{Key: "participants", Value: ListValue(participants)},
		Field{Key: "corps", Value: optString(fields.Body)},
		Field{Key: "lieu", Value: optString(fields.Location)},
		Field{Key: "montre_comme", Value: optString(fields.ShownAs)},
		Field{Key: "lien_teams", Value: StringValue(teamsText)},
	))
}

// AgendaContextValue renders the `agenda` block stored in `preflight.contexte` and returned in `data.agenda`
// (`contexte_rendu` plus operation, answer, declared fields, and meeting fields when `IsMeeting`).
func AgendaContextValue(prep AgendaOpenPrepared, loc *time.Location, tr *Translator) Value {
	attendees := make([]Value, 0, len(prep.Attendees))
	for _, a := range prep.Attendees {
		if a.IsOwner {
			continue
		}
		attendees = append(attendees, ObjectValue(NewOrderedObject(
			Field{Key: "nom", Value: StringValue(a.Name)},
			Field{Key: "role", Value: StringValue(a.Role)},
			Field{Key: "reponse", Value: optString(a.Answer)}, //nolint:misspell // stored key shared with Python
			Field{Key: "etiquettes", Value: stringSlice(a.Labels)},
		)))
	}
	overlapVal := func(overlaps []AgendaOverlap) Value {
		items := make([]Value, len(overlaps))
		for i, c := range overlaps {
			items[i] = ObjectValue(NewOrderedObject(
				Field{Key: "id", Value: IntValue(c.Event.ID)},
				Field{Key: "sujet", Value: optString(c.Event.Subject)}, //nolint:misspell // stored key shared with Python
				Field{Key: "minutes", Value: IntValue(int64(c.Minutes))},
				Field{Key: "debut_paris", Value: agendaLocalValue(c.Event.StartISO, loc)},
				Field{Key: "reponse_titulaire", Value: optString(c.Event.OwnerAnswer)}, //nolint:misspell // stored key shared with Python
			))
		}
		return ListValue(items)
	}
	linkedBlock := NullValue()
	if prep.LinkedBlock != nil {
		var subj *string
		if prep.LinkedBlock.Subject != "" {
			s := prep.LinkedBlock.Subject
			subj = &s
		}
		linkedBlock = ObjectValue(NewOrderedObject(
			Field{Key: "id", Value: IntValue(prep.LinkedBlock.ID)},
			Field{Key: "sujet", Value: optString(subj)}, //nolint:misspell // stored key shared with Python
		))
	}
	obj := NewOrderedObject(
		Field{Key: "engagement", Value: ObjectValue(NewOrderedObject(
			Field{Key: "requis", Value: StringValue(prep.Commitment.Required)},
			Field{Key: "raison", Value: StringValue(prep.Commitment.Reason)}, //nolint:misspell // stored key shared with Python
		))},
		Field{Key: "decision_en_cours", Value: AgendaDecisionSummaryValue(prep.Decision, loc, tr)},
		Field{Key: "presents", Value: ListValue(attendees)},
		Field{Key: "presents_importants", Value: stringSlice(ImportantAttendeeLabels(prep.Attendees))},
		Field{Key: "conflits_engages", Value: overlapVal(prep.Committed)}, //nolint:misspell // stored key shared with Python
		Field{Key: "conflits_leves", Value: overlapVal(prep.Lifted)},      //nolint:misspell // stored key shared with Python
		Field{Key: "bloc_lie", Value: linkedBlock},
		Field{Key: "operation", Value: StringValue(prep.Operation)},
		Field{Key: "reponse", Value: optNonEmptyString(prep.Answer)}, //nolint:misspell // stored key shared with Python
		Field{Key: "declare", Value: AgendaDeclaredValue(prep.Fields, loc, tr)},
	)
	if prep.IsMeeting {
		invVals := make([]Value, len(prep.Invitees))
		for i, inv := range prep.Invitees {
			invVals[i] = ObjectValue(NewOrderedObject(
				Field{Key: "adresse", Value: StringValue(inv.Address)}, //nolint:misspell // stored key shared with Python
				Field{Key: "role", Value: StringValue(inv.Role)},
			))
		}
		outAddrs := make([]string, len(prep.Outside))
		for i, inv := range prep.Outside {
			outAddrs[i] = inv.Address
		}
		meetingFields := prep.Fields
		meetingFields.Invitees = slices.Clone(prep.Invitees)
		obj.Set("invites", ListValue(invVals))
		obj.Set("reunion", AgendaMeetingRenderValue(meetingFields, prep.InviteeDetails, prep.OwnerDomains, loc, tr))
		obj.Set("hors_domaine", stringSlice(outAddrs)) //nolint:misspell // stored key shared with Python
	}
	return ObjectValue(obj)
}

func formatAgendaLocal(iso string, loc *time.Location) string {
	t, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return LocalISO(t, loc)
}

func agendaLocalValue(iso string, loc *time.Location) Value {
	if iso == "" {
		return NullValue()
	}
	return StringValue(formatAgendaLocal(iso, loc))
}
