// Derived processing state of a message (ported from `assistant/noyau/triage.py`, visum#24), pure: it
// says why a message is open (or why it is not) and what it needs, from the stored fields and a context
// handed in by the caller. Precedence, from strongest to weakest: a proposal, a reply of the owner that
// may cover the message, an explicit status, a case, urgency, a follow-up rule, then the code defaults
// (informational, to read, to handle). The small pieces of the rules module the state reads (coverage by
// a reply, a bare meeting answer, an automated sender) live here with it, as do the follow-up level
// defaults of `suivi.niveau_defaut`.

package core

import (
	"regexp"
	"strconv"
	"strings"
)

// The derived processing states (`ETATS`, in their canonical order).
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

// TriageStates is every derived state, in the order counts are reported.
var TriageStates = []string{
	StateToHandle, StateToValidate, StateToConfirm, StateToRead,
	StateInformational, StateHandledByOwner, StateHandledAuto, StateClosed,
}

// TriageVisibleStates is the main to-handle list; TriageSectionStates have their own sections;
// TriageWaitingStates still wait for someone (the wake-up planner).
var (
	TriageVisibleStates     = []string{StateToHandle, StateToValidate}
	TriageSectionStates     = []string{StateToConfirm, StateToRead}
	TriageWaitingStates     = []string{StateToHandle, StateToConfirm, StateToRead}
	OpenMessageStatuses     = []string{"nouveau", "a_lire", "a_repondre", "propose"}   //nolint:misspell // stored status values, shared with Python
	TerminalMessageStatuses = []string{"envoye", "clos", "ignore"}                     //nolint:misspell // stored status values, shared with Python
	ActiveCaseStates        = []string{"ouvert", "attente_titulaire", "attente_tiers"} //nolint:misspell // stored case states, shared with Python
	GroupChannelTypes       = []string{"chat_groupe", "canal_equipe"}                  //nolint:misspell // stored channel types, shared with Python
	AgentSenders            = []string{"assistant", "assistant_presume"}
	ReplySenders            = []string{"titulaire", "assistant", "assistant_presume"} //nolint:misspell // stored sender values, shared with Python
)

// TriageMessage is one message as the processing state reads it. StatusBy is nil when no status row
// exists; HasSender is false when the sender column is NULL (older rows fall back to FromOwner).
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

// TriageRuleLabel is `suivi.libelle_regle`: the rule that applies, named by id, axis and target.
type TriageRuleLabel struct {
	ID       *int64
	Axis     string
	Target   Value // string or int, or null (the rule's target)
	Implicit string
}

// TriageContext is everything around the message the state reads: the channel, the known people, the
// follow-up rule that applies, the send modes of traced sends, an owner reaction, a notification echo.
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
}

// ProcessingState is the derived state of one message (`processing_state`).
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

// MessageRecipient is one stored recipient of a mail, for RecipientRole.
type MessageRecipient struct {
	Mail string
	Role string
}

// RecipientRole is the owner's place among a mail's recipients (`role_titulaire`): "to", "cc", or ""
// when the owner is not listed (or the recipients are unknown).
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
	burstSendReasonPattern  = regexp.MustCompile(`^burst_of_send\s+#(\d+)\b`)
	caseClosedReasonPattern = regexp.MustCompile(`^case_closed\s+#(\d+)\b`)
	coveredByReasonPattern  = regexp.MustCompile(`^covered_by_reply\s+#(\d+)\b`)
)

// reasonID reads the id of a coded reason (`burst_of_send #N`), false when it names none.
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

// BurstSendIDFromReason is the send id of a `burst_of_send #N` reason, or false when it names none.
func BurstSendIDFromReason(reason string) (int64, bool) {
	return reasonID(burstSendReasonPattern, reason)
}

// CaseIDFromReason is the case id of a `case_closed #N` reason, or false when it names none.
func CaseIDFromReason(reason string) (int64, bool) { return reasonID(caseClosedReasonPattern, reason) }

// CoveringIDFromReason is the covering message id of a `covered_by_reply #N` reason, or false.
func CoveringIDFromReason(reason string) (int64, bool) {
	return reasonID(coveredByReasonPattern, reason)
}

// IsReplyMessage reports whether the message is a reply of the owner or the agent.
func IsReplyMessage(m TriageMessage) bool {
	if m.HasSender {
		return containsString(ReplySenders, m.Sender)
	}
	return m.FromOwner
}

// IsOwnerMessage reports whether the owner wrote the message: the stored sender first, the older
// owner flag as a fallback.
func IsOwnerMessage(m TriageMessage) bool {
	if m.HasSender {
		return m.Sender == "titulaire" //nolint:misspell // stored sender value, shared with Python
	}
	return m.FromOwner
}

var automatedSenderPattern = regexp.MustCompile(`(?i)(no[-_.]?reply|do[-_.]?not[-_.]?reply|mailer-daemon|postmaster|microsoftexchange[0-9a-f]{32}@|\bnews@)`)

// IsAutomatedSender reports whether a name or address shows a technical sender (noreply, mailer daemon).
func IsAutomatedSender(name, mail string) bool {
	parts := []string{}
	if name != "" {
		parts = append(parts, name)
	}
	if mail != "" {
		parts = append(parts, mail)
	}
	return automatedSenderPattern.MatchString(strings.Join(parts, " "))
}

// meetingAnswerKinds maps a meeting-answer kind to the subject prefixes that name it (English and
// French, as the mail client writes them).
var meetingAnswerKinds = map[string][]string{ //nolint:misspell // French subject words, shared with Python
	"accepted":  {"accepted", "accepté"},
	"declined":  {"declined", "refusé"},
	"tentative": {"tentative", "tentatively accepted", "provisoire", "accepté provisoirement"},
}

var meetingSubjectPattern = regexp.MustCompile(`^\s*([^:：]{1,40}?)[\s` + "\u00a0\u202f" + `]*[:：]`)

// MeetingAnswerFromSubject is the kind of meeting answer a subject prefix names, or false.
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

// IsBareMeetingResponse reports whether the message is a meeting answer without a comment.
func IsBareMeetingResponse(m TriageMessage) bool {
	if strings.TrimSpace(m.Body) != "" {
		return false
	}
	if containsString(meetingResponseValues, m.MeetingResponse) {
		return true
	}
	if m.ChannelType != "conversation_mail" {
		return false
	}
	_, ok := MeetingAnswerFromSubject(m.Subject)
	return ok
}

// terminalState is the state of a message whose stored status is sent, closed or ignored.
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

// expectedState is the state of an open message of others, replies of the owner left aside.
func expectedState(m TriageMessage, ctx TriageContext) ProcessingState {
	explicit := m.StatusBy != nil && *m.StatusBy != "code"
	if explicit && m.Status == "a_repondre" { //nolint:misspell // stored status values, shared with Python
		return ProcessingState{State: StateToHandle, Cause: "explicit_to_reply"}
	}
	if explicit && m.Status == "a_lire" { //nolint:misspell // stored status values, shared with Python
		return ProcessingState{State: StateToRead, Cause: "explicit_to_read"}
	}
	if m.CaseID != nil && containsString(ActiveCaseStates, m.CaseState) {
		return ProcessingState{State: StateToHandle, Cause: "case", CaseID: m.CaseID, CaseState: m.CaseState}
	}
	if ctx.EchoOf != nil {
		return ProcessingState{State: StateInformational, Cause: "notification_echo", EchoOf: ctx.EchoOf}
	}
	probe := m
	probe.ChannelType = ctx.ChannelType
	if IsBareMeetingResponse(probe) {
		return ProcessingState{State: StateInformational, Cause: "meeting_response"}
	}
	level, rule := ctx.Level, ctx.Rule
	if m.Urgency == "immediate" || m.Urgency == "point" || level == "urgent" {
		lvl, lbl := level, rule
		if level != "urgent" {
			lvl = "checkpoint"
			if m.Urgency == "immediate" {
				lvl = "urgent"
			}
			lbl = ctx.UrgencyRule
		}
		if lvl == "" {
			return ProcessingState{State: StateToHandle, Cause: "urgent"}
		}
		return ProcessingState{State: StateToHandle, Cause: "urgent", Level: lvl, HasLevel: true, Rule: lbl}
	}
	if mapped, ok := followLevelState[level]; ok {
		out := ProcessingState{State: mapped[0], Cause: mapped[1]}
		if level != "" {
			out.Level, out.HasLevel, out.Rule = level, true, rule
		}
		return out
	}
	known := m.AuthorPersonID != nil && ctx.Known[*m.AuthorPersonID]
	groupSilent := containsString(GroupChannelTypes, ctx.ChannelType) && !ctx.OwnerParticipates
	copie := m.OwnerRole == "cc"
	defaut := func(state, cause, niveau string) ProcessingState {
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
	switch {
	case ctx.ChannelType == "agenda" && m.Status == "nouveau": //nolint:misspell // stored status value, shared with Python
		return defaut(StateToHandle, "meeting_change", "")
	case m.AuthorNature == "machine" || m.AuthorNature == "liste" ||
		IsAutomatedSender(m.AuthorName, m.AuthorMail):
		return defaut(StateInformational, "automated_sender", "")
	case !known && ctx.SourceClass == "other":
		return defaut(StateInformational, "promotion", "")
	case !known && copie:
		return defaut(StateInformational, "copy_unknown_sender", "")
	case !known && groupSilent:
		return defaut(StateInformational, "group_unknown_sender", "")
	case copie:
		return defaut(StateToRead, "copy", "")
	case groupSilent:
		return defaut(StateToRead, "group_owner_silent", "")
	case m.Status == "a_lire": //nolint:misspell // stored status value, shared with Python
		return defaut(StateToRead, "to_read", "")
	case known:
		return defaut(StateToHandle, "known_sender", "")
	default:
		lvl := DefaultFollowLevel(FollowFeatures{
			ChannelType: ctx.ChannelType, OwnerParticipates: ctx.OwnerParticipates,
			SocialNetwork: ctx.SocialNetwork,
		})
		return defaut(StateToHandle, "first_contact", lvl)
	}
}

// ProcessingStateOf is the derived processing state of one message. conversation holds the messages
// of its conversation from the oldest open one on.
func ProcessingStateOf(m TriageMessage, conversation []TriageMessage, ctx TriageContext) ProcessingState {
	if ctx.ChannelType == "notes" && containsString(OpenMessageStatuses, m.Status) && IsOwnerMessage(m) {
		return ProcessingState{State: StateToHandle, Cause: "owner_note"}
	}
	if IsReplyMessage(m) {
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

// CountStates counts states over every state (zeros included).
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
