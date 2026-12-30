package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	StateToHandle       = "to_handle"
	StateToValidate     = "to_validate"
	StateToConfirm      = "to_confirm"
	StateToRead         = "to_read"
	StateInformational  = "informational"
	StateHandledByOwner = "handled_by_owner"
	StateHandledAuto    = "handled_auto"
	StateClosed         = "closed"
)

var TriageStates = []string{
	StateToHandle, StateToValidate, StateToConfirm, StateToRead,
	StateInformational, StateHandledByOwner, StateHandledAuto, StateClosed,
}

var (
	TriageVisibleStates     = []string{StateToHandle, StateToValidate}
	TriageSectionStates     = []string{StateToConfirm, StateToRead}
	TriageWaitingStates     = []string{StateToHandle, StateToConfirm, StateToRead}
	TerminalMessageStatuses = []string{"envoye", "clos", "ignore"}    //nolint:misspell // stored status values, shared with Python
	GroupChannelTypes       = []string{"chat_groupe", "canal_equipe"} //nolint:misspell // stored channel types, shared with Python
	AgentSenders            = []string{"assistant", "assistant_presume"}
)

// StatusBy is nil when no status row exists; HasSender is false when the sender column is NULL
// (older rows fall back to FromOwner).
type TriageMessage struct {
	ID              int64
	Status          string
	StatusReason    string
	StatusBy        *string
	StatusAt        string
	ReceivedAt      string
	Sender          string
	HasSender       bool
	FromOwner       bool
	AuthorPersonID  *int64
	AuthorName      string
	AuthorMail      string
	AuthorNature    string
	Urgency         string
	CaseID          *int64
	CaseState       string
	OwnerRole       string // "to", "cc" or "" (see RecipientRole)
	ChannelType     string
	MeetingResponse string
	Subject         string
	Body            string
	FollowRuleID    *int64
	UrgencyRuleID   *int64
}

type TriageRuleLabel struct {
	ID       *int64
	Axis     string
	Target   Value // string or int, or null (the rule's target)
	Implicit string
}

type TriageContext struct {
	ChannelType        string
	Known              map[int64]bool
	OwnerParticipates  bool
	Level              string // "" when no rule applies
	Rule               *TriageRuleLabel
	UrgencyRule        *TriageRuleLabel
	SourceClass        string
	SocialNetwork      bool
	SendModes          map[int64]string
	SendModesByMessage map[int64]string
	OwnerReacted       bool
	EchoOf             *int64
	LevelIsDefault     bool
	// AnswerFromBeforeDefaults: collected before the upgrade, a refusal without text stays as hidden as it was.
	AnswerFromBeforeDefaults bool
}

type ProcessingState struct {
	State     string
	Cause     string
	CoveredBy *int64
	CaseID    *int64
	CaseState string
	SendID    *int64
	EchoOf    *int64
	Level     string
	HasLevel  bool
	Rule      *TriageRuleLabel
}

type MessageRecipient struct {
	Mail string
	Role string
}

// "" when the owner is not listed or the recipients are unknown.
func RecipientRole(recipients []MessageRecipient, ownerAddresses []string) string {
	mine := map[string]bool{}
	for _, a := range ownerAddresses {
		mine[strings.ToLower(a)] = true
	}
	role := ""
	for _, d := range recipients {
		if !mine[strings.ToLower(d.Mail)] {
			continue
		}
		if d.Role == "to" {
			return "to"
		}
		if d.Role == "cc" {
			role = "cc"
		}
	}
	return role
}

var (
	burstSendReasonPattern = regexp.MustCompile(`^burst_of_send\s+#(\d+)\b`)
	coveredByReasonPattern = regexp.MustCompile(`^covered_by_reply\s+#(\d+)\b`)
)

func reasonID(pattern *regexp.Regexp, reason string) (int64, bool) {
	m := pattern.FindStringSubmatch(strings.TrimSpace(reason))
	if m == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

func BurstSendIDFromReason(reason string) (int64, bool) {
	return reasonID(burstSendReasonPattern, reason)
}

func CaseIDFromReason(reason string) (int64, bool) { return reasonID(caseClosedReasonPattern, reason) }

func CoveringIDFromReason(reason string) (int64, bool) {
	return reasonID(coveredByReasonPattern, reason)
}

const SettledByReplyReason = "settled_by_reply"

func SettledByReplyText(coveringID int64) string {
	return fmt.Sprintf("%s #%d", SettledByReplyReason, coveringID)
}

func IsTriageReplyMessage(m TriageMessage) bool {
	if m.HasSender {
		return containsString(ReplySenders, m.Sender)
	}
	return m.FromOwner
}

func IsOwnerMessage(m TriageMessage) bool {
	if m.HasSender {
		return m.Sender == "titulaire" //nolint:misspell // stored sender value, shared with Python
	}
	return m.FromOwner
}

var meetingAnswerKinds = map[string][]string{ //nolint:misspell // French subject words, shared with Python
	"accepted":  {"accepted", "accepté"},
	"declined":  {"declined", "refusé"},
	"tentative": {"tentative", "tentatively accepted", "provisoire", "accepté provisoirement"},
}

var meetingSubjectPattern = regexp.MustCompile(`^\s*([^:：]{1,40}?)[\s` + "\u00a0\u202f" + `]*[:：]`)

func MeetingAnswerFromSubject(subject string) (string, bool) {
	m := meetingSubjectPattern.FindStringSubmatch(subject)
	if m == nil {
		return "", false
	}
	prefix := strings.ToLower(strings.TrimSpace(m[1]))
	for kind, prefixes := range meetingAnswerKinds {
		for _, p := range prefixes {
			if prefix == p {
				return kind, true
			}
		}
	}
	return "", false
}

var meetingResponseValues = []string{"accepted", "declined", "tentative", "unknown"}

func MeetingAnswerWithoutText(m TriageMessage) (string, bool) {
	if strings.TrimSpace(m.Body) != "" {
		return "", false
	}
	if containsString(meetingResponseValues, m.MeetingResponse) {
		return m.MeetingResponse, true
	}
	if m.ChannelType != "conversation_mail" {
		return "", false
	}
	return MeetingAnswerFromSubject(m.Subject)
}

func IsBareMeetingResponse(m TriageMessage) bool {
	kind, ok := MeetingAnswerWithoutText(m)
	return ok && kind == "accepted"
}

// A converted rule never hides an agenda change, nor an answer to an invitation.
func ConvertedRulesSetAside(m TriageMessage, channelType string) bool {
	m.ChannelType = channelType
	_, answer := MeetingAnswerWithoutText(m)
	return answer || (channelType == "agenda" && m.Status == "nouveau") //nolint:misspell // stored status value, shared with Python
}

func terminalState(m TriageMessage, ctx TriageContext) ProcessingState {
	if covering, ok := CoveringIDFromReason(m.StatusReason); ok {
		return ProcessingState{State: StateHandledByOwner, Cause: "covered_by_reply", CoveredBy: &covering}
	}
	if caseID, ok := CaseIDFromReason(m.StatusReason); ok {
		return ProcessingState{State: StateClosed, Cause: "case_closed", CaseID: &caseID}
	}
	if sendID, ok := BurstSendIDFromReason(m.StatusReason); ok {
		state := StateHandledByOwner
		if ctx.SendModes[sendID] == "auto" {
			state = StateHandledAuto
		}
		return ProcessingState{State: state, Cause: "burst_of_send", SendID: &sendID}
	}
	if m.Status == "envoye" { //nolint:misspell // stored status value, shared with Python
		state := StateHandledByOwner
		if ctx.SendModesByMessage[m.ID] == "auto" {
			state = StateHandledAuto
		}
		return ProcessingState{State: state, Cause: "sent"}
	}
	if strings.TrimSpace(m.StatusReason) == "seen_per_owner" {
		return ProcessingState{State: StateClosed, Cause: "seen_per_owner"}
	}
	byCode := m.StatusBy != nil && *m.StatusBy == "code"
	if byCode && ctx.OwnerReacted {
		return ProcessingState{State: StateHandledByOwner, Cause: "owner_reaction"}
	}
	if byCode {
		return ProcessingState{State: StateClosed, Cause: "closed_by_code"}
	}
	return ProcessingState{State: StateClosed, Cause: "explicit_status"}
}

func expectedState(m TriageMessage, ctx TriageContext) ProcessingState {
	if out, ok := explicitState(m); ok {
		return out
	}
	if m.CaseID != nil && containsString(ActiveCaseStates, m.CaseState) {
		return ProcessingState{State: StateToHandle, Cause: "case", CaseID: m.CaseID, CaseState: m.CaseState}
	}
	if ctx.EchoOf != nil {
		return ProcessingState{State: StateInformational, Cause: "notification_echo", EchoOf: ctx.EchoOf}
	}
	probe := m
	probe.ChannelType = ctx.ChannelType
	_, answer := MeetingAnswerWithoutText(probe)
	if IsBareMeetingResponse(probe) || (answer && ctx.AnswerFromBeforeDefaults) {
		return ProcessingState{State: StateInformational, Cause: "meeting_response"}
	}
	level, rule := ctx.Level, ctx.Rule
	if ctx.LevelIsDefault && ConvertedRulesSetAside(m, ctx.ChannelType) {
		rule, level = nil, ""
	}
	if m.Urgency == "immediate" || m.Urgency == "point" || level == "urgent" {
		return urgentState(m.Urgency, level, rule, ctx.UrgencyRule)
	}
	if mapped, ok := followLevelState[level]; ok {
		return followedState(mapped[0], mapped[1], level, rule)
	}
	return defaultState(m, ctx, answer)
}

func explicitState(m TriageMessage) (ProcessingState, bool) {
	explicit := m.StatusBy != nil && *m.StatusBy != "code"
	if explicit && m.Status == "a_repondre" { //nolint:misspell // stored status values, shared with Python
		return ProcessingState{State: StateToHandle, Cause: "explicit_to_reply"}, true
	}
	if explicit && m.Status == "a_lire" { //nolint:misspell // stored status values, shared with Python
		return ProcessingState{State: StateToRead, Cause: "explicit_to_read"}, true
	}
	return ProcessingState{}, false
}

func urgentState(urgency, level string, rule, urgencyRule *TriageRuleLabel) ProcessingState {
	lvl, lbl := level, rule
	if level != "urgent" {
		lvl = "checkpoint"
		if urgency == "immediate" {
			lvl = "urgent"
		}
		lbl = urgencyRule
	}
	if lvl == "" {
		return ProcessingState{State: StateToHandle, Cause: "urgent"}
	}
	return ProcessingState{State: StateToHandle, Cause: "urgent", Level: lvl, HasLevel: true, Rule: lbl}
}

func followedState(state, cause, level string, rule *TriageRuleLabel) ProcessingState {
	out := ProcessingState{State: state, Cause: cause}
	if level != "" {
		out.Level, out.HasLevel, out.Rule = level, true, rule
	}
	return out
}

func fallbackState(state, cause, niveau string) ProcessingState {
	lvl := niveau
	if lvl == "" {
		if cause == "first_contact" {
			lvl = "checkpoint"
		} else {
			lvl = followDefaultLevel[state]
		}
	}
	return ProcessingState{State: state, Cause: cause, Level: lvl, HasLevel: true}
}

func defaultState(m TriageMessage, ctx TriageContext, answer bool) ProcessingState {
	known := m.AuthorPersonID != nil && ctx.Known[*m.AuthorPersonID]
	groupSilent := containsString(GroupChannelTypes, ctx.ChannelType) && !ctx.OwnerParticipates
	copie := m.OwnerRole == "cc"
	switch {
	case ctx.ChannelType == "agenda" && m.Status == "nouveau": //nolint:misspell // stored status value, shared with Python
		return fallbackState(StateToHandle, "meeting_change", "")
	case answer:
		return fallbackState(StateToHandle, "meeting_response", "checkpoint")
	// visum#960: nothing is mute without a rule; these only label and place.
	case containsString(AutomatedPersonNatures, m.AuthorNature): // visum#687: declared nature only, never the address
		return fallbackState(StateToRead, "automated_sender", "")
	case !known && ctx.SourceClass == "other":
		return fallbackState(StateToHandle, "first_contact", "checkpoint")
	case !known && copie:
		return fallbackState(StateToRead, "copy_unknown_sender", "")
	case !known && groupSilent:
		return fallbackState(StateToRead, "group_unknown_sender", "")
	case copie:
		return fallbackState(StateToRead, "copy", "")
	case groupSilent:
		return fallbackState(StateToRead, "group_owner_silent", "")
	case m.Status == "a_lire": //nolint:misspell // stored status value, shared with Python
		return fallbackState(StateToRead, "to_read", "")
	case known:
		return fallbackState(StateToHandle, "known_sender", "")
	default:
		lvl := DefaultFollowLevel(FollowFeatures{
			ChannelType: ctx.ChannelType, OwnerParticipates: ctx.OwnerParticipates,
			SocialNetwork: ctx.SocialNetwork,
		})
		return fallbackState(StateToHandle, "first_contact", lvl)
	}
}

func ProcessingStateOf(m TriageMessage, conversation []TriageMessage, ctx TriageContext) ProcessingState {
	if ctx.ChannelType == "notes" && containsString(OpenMessageStatuses, m.Status) && IsOwnerMessage(m) {
		return ProcessingState{State: StateToHandle, Cause: "owner_note"}
	}
	if IsTriageReplyMessage(m) {
		state := StateHandledByOwner
		if m.HasSender && containsString(AgentSenders, m.Sender) {
			state = StateHandledAuto
		}
		return ProcessingState{State: state, Cause: "own_message"}
	}
	if containsString(TerminalMessageStatuses, m.Status) {
		return terminalState(m, ctx)
	}
	if m.Status == "propose" { //nolint:misspell // stored status value, shared with Python
		return ProcessingState{State: StateToValidate, Cause: "proposal"}
	}
	etat := expectedState(m, ctx)
	if etat.State == StateInformational {
		return etat
	}
	covering, ok := Coverage(m, conversation, ctx.ChannelType)
	if !ok {
		return etat
	}
	// The owner may have answered: nothing is closed, the agent reads the reply and decides.
	out := ProcessingState{State: StateToConfirm, Cause: covering.Cause, CoveredBy: &covering.CoveringID}
	if etat.CaseID != nil {
		out.CaseID, out.CaseState = etat.CaseID, etat.CaseState
	}
	return out
}

// Zeros included: every state has a key.
func CountStates(results []ProcessingState) map[string]int {
	out := map[string]int{}
	for _, s := range TriageStates {
		out[s] = 0
	}
	for _, r := range results {
		out[r.State]++
	}
	return out
}
