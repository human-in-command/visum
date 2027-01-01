// Stored values keep their spelling shared with the Python module: a change breaks stored rules.

package core

import (
	"fmt"
	"sort"
	"strings"
)

// Stored send modes and marks, shared with the Python schema byte for byte.
const (
	SendNever     = "jamais" //nolint:misspell // stored send mode shared with Python
	SendProposal  = "proposition"
	SendAuto      = "auto"
	MarkMarquee   = "marquee"
	MarkNinja     = "ninja"
	ChannelMail   = "conversation_mail"
	ChannelNotes  = "notes"
	ChannelAgenda = "agenda"
)

var ValidMarks = []string{MarkMarquee, MarkNinja}

var ValidSendModes = []string{SendAuto, SendProposal, SendNever}

const DefaultMarkText = "🤖 Assistant"

// Added by `mode show` to an automatic mode: automatic sending only ever answers a message.
const AutoConditionsNote = "sent alone only to answer a message received and still open, on this topic; otherwise, with the owner's agreement"

// An empty value is the marked mark; anything but a known mark is refused.
func normalizeDefaultMark(value string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return MarkMarquee, nil
	}
	if v != MarkMarquee && v != MarkNinja {
		return "", fmt.Errorf("unknown default mark %q (want %s)", value, fileWords("general", "marque_defaut", "marquee", "ninja"))
	}
	return v, nil
}

func CheckedDefaultMark(value string) (string, error) {
	return normalizeDefaultMark(value)
}

// Falls back to the marked mark on a bad configuration value, so a resolution never fails.
func effectiveDefaultMark(value string) string {
	if m, err := normalizeDefaultMark(value); err == nil {
		return m
	}
	return MarkMarquee
}

// A nil scope pointer is no scope on that axis; a nil MandateState means no mandate.
type SendRule struct {
	ID                int64
	ChannelID         *int64
	ChannelType       *string
	PersonID          *int64
	GroupID           *int64
	TopicID           *int64
	Send              string
	Mark              string
	MarkedText        *string
	SystemDefault     bool
	MandateID         *int64
	MandateTitle      *string
	MandateState      *string
	MandateCommitment bool
	MandateKeyID      *int64 // nil for none
	AccountID         *int64
	SpaceID           *int64
	Tool              *string
	Hidden            bool // about a topic the caller may not name (#929)
	KeyStopped        bool
}

type SendInterlocutor struct {
	PersonID *int64
	Groups   []int64
}

type SendContext struct {
	ChannelID     *int64
	ChannelType   *string
	TopicID       *int64
	Interlocutors []SendInterlocutor
}

// Commitment rule and mandate IDs are set only when a rule covers a commitment.
type SendMode struct {
	Send                string   `json:"send"`
	Mark                string   `json:"mark"`
	MarkedText          *string  `json:"marked_text"`
	RuleID              *int64   `json:"mode_rule_id"`
	MandateID           *int64   `json:"mandate_id"`
	TopicID             *int64   `json:"topic_id"`
	WithoutTopic        bool     `json:"without_topic"`
	OnOwnerAgreement    string   `json:"on_agreement,omitempty"`
	CommitmentRuleID    *int64   `json:"commitment_mode_rule_id"`
	CommitmentMandateID *int64   `json:"commitment_mandate_id"`
	Explanation         []string `json:"explanation"`
	HiddenRule          bool     `json:"-"` // the deciding line is a hidden one
	neverDefault        bool
	held                bool
	heldRuleID          *int64
}

func sendRank(send string) int {
	switch send {
	case SendNever:
		return 0
	case SendProposal:
		return 1
	case SendAuto:
		return 2
	default:
		return 1
	}
}

func (m SendMode) NeverCause() (bool, *int64) {
	switch {
	case m.neverDefault:
		return true, nil
	case m.held:
		return false, m.heldRuleID
	}
	return false, m.ShownRuleID()
}

func markRank(mark string) int {
	switch mark {
	case MarkMarquee:
		return 0
	case MarkNinja:
		return 1
	default:
		return 1
	}
}

// A rule under a mandate counts only while the mandate is active; a default or a rule with no mandate always counts.
func ruleActive(r SendRule) bool {
	if r.SystemDefault || r.MandateID == nil {
		return true
	}
	return r.MandateState != nil && *r.MandateState == MandateStateActive
}

// A set scope never matches an unset want (as in Python); an absent scope matches anything.
func int64ScopeMatches(scope, want *int64) bool {
	if scope == nil {
		return true
	}
	return want != nil && *scope == *want
}

func ruleMatches(r SendRule, ctx SendContext, who SendInterlocutor) bool {
	if !int64ScopeMatches(r.ChannelID, ctx.ChannelID) {
		return false
	}
	if r.ChannelType != nil && (ctx.ChannelType == nil || *r.ChannelType != *ctx.ChannelType) {
		return false
	}
	if !int64ScopeMatches(r.PersonID, who.PersonID) {
		return false
	}
	if r.GroupID != nil {
		found := false
		for _, g := range who.Groups {
			if g == *r.GroupID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if !int64ScopeMatches(r.TopicID, ctx.TopicID) {
		return false
	}
	return true
}

func ruleSpecificity(r SendRule) [3]int {
	spec := [3]int{}
	if r.TopicID != nil {
		spec[0] = 1
	}
	switch {
	case r.PersonID != nil:
		spec[1] = 2
	case r.GroupID != nil:
		spec[1] = 1
	}
	switch {
	case r.ChannelID != nil:
		spec[2] = 2
	case r.ChannelType != nil:
		spec[2] = 1
	}
	return spec
}

func compareSpecificity(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func ruleSortLess(rules []SendRule, a, b int) bool {
	sa, sb := ruleSpecificity(rules[a]), ruleSpecificity(rules[b])
	if c := compareSpecificity(sa, sb); c != 0 {
		return c > 0
	}
	if ra, rb := sendRank(rules[a].Send), sendRank(rules[b].Send); ra != rb {
		return ra < rb
	}
	if ma, mb := markRank(rules[a].Mark), markRank(rules[b].Mark); ma != mb {
		return ma < mb
	}
	return rules[a].ID < rules[b].ID
}

func sortedCandidates(rules []SendRule, ctx SendContext, who SendInterlocutor) []int {
	idx := []int{}
	for i, r := range rules {
		if ruleActive(r) && ruleMatches(r, ctx, who) {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return ruleSortLess(rules, idx[a], idx[b]) })
	return idx
}

func ruleScoped(r SendRule) bool {
	return r.ChannelID != nil || r.PersonID != nil || r.GroupID != nil || r.TopicID != nil
}

func ruleRefines(precise, large SendRule) bool {
	pairs := [][2]*int64{{precise.ChannelID, large.ChannelID}, {precise.PersonID, large.PersonID},
		{precise.GroupID, large.GroupID}, {precise.TopicID, large.TopicID}}
	for _, pair := range pairs {
		if pair[1] != nil && (pair[0] == nil || *pair[0] != *pair[1]) {
			return false
		}
	}
	if large.ChannelType != nil && (precise.ChannelType == nil || *precise.ChannelType != *large.ChannelType) {
		return false
	}
	extra := false
	for _, pair := range pairs {
		if pair[1] == nil && pair[0] != nil {
			extra = true
		}
	}
	if large.ChannelType == nil && precise.ChannelType != nil {
		extra = true
	}
	return extra
}

// The explicit never rule wins whatever the specificity of the others, or -1.
// The one exception: a sibling rule of the same mandate, refined inside its scope, may still speak.
func neverPriority(rules []SendRule, cand []int) int {
	for _, i := range cand {
		r := rules[i]
		if r.Send != SendNever || !ruleScoped(r) {
			continue
		}
		overridden := false
		for _, j := range cand {
			x := rules[j]
			if x.Send == SendNever || x.MandateID == nil || r.MandateID == nil {
				continue
			}
			if *x.MandateID == *r.MandateID && ruleRefines(x, r) {
				overridden = true
				break
			}
		}
		if !overridden {
			return i
		}
	}
	return -1
}

// Resolves one contact: the winning rule index, -1 when none.
func resolveOne(rules []SendRule, ctx SendContext, who SendInterlocutor) (int, []string) {
	cand := sortedCandidates(rules, ctx, who)
	if len(cand) == 0 {
		return -1, nil
	}
	neverIdx := neverPriority(rules, cand)
	if neverIdx >= 0 {
		reordered := []int{neverIdx}
		for _, i := range cand {
			if i != neverIdx {
				reordered = append(reordered, i)
			}
		}
		cand = reordered
	}
	winner := rules[cand[0]]
	lines := []string{fmt.Sprintf("%d -> %s", len(cand), describeRule(winner))}
	specWinner := ruleSpecificity(winner)
	for _, i := range cand[1:] {
		r := rules[i]
		spec := ruleSpecificity(r)
		switch {
		case neverIdx >= 0 && compareSpecificity(spec, specWinner) > 0:
			lines = append(lines, fmt.Sprintf("  discarded: %s (an explicit \"never\" always wins)", describeRule(r)))
		case spec != specWinner:
			lines = append(lines, fmt.Sprintf("  discarded: %s (less specific)", describeRule(r)))
		default:
			lines = append(lines, fmt.Sprintf("  discarded: %s (same specificity, less conservative)", describeRule(r)))
		}
	}
	tied := 0
	for _, i := range cand {
		if ruleSpecificity(rules[i]) == specWinner {
			tied++
		}
	}
	if tied > 1 {
		lines = append(lines, "specificity tie: most conservative rule selected (never > proposal > auto; marked > ninja)")
	}
	return cand[0], lines
}

func ruleCarriesCommitment(r SendRule) bool {
	return r.MandateID != nil && r.MandateState != nil && *r.MandateState == MandateStateActive &&
		r.MandateCommitment && r.Send != SendNever
}

// Every contact needs a carrying rule; a never mode leaves no way at all.
func commitmentForMode(rules []SendRule, ctx SendContext, send, defaultMark string) (int, string) {
	if send == SendNever {
		return -1, ""
	}
	carriers := []int{}
	for _, who := range interlocutorsOrUnknown(ctx) {
		best := commitmentCarrier(rules, ctx, who)
		if best < 0 {
			return -1, ""
		}
		carriers = append(carriers, best)
	}
	carrier := mostPrudentCarrier(rules, carriers, defaultMark)
	return carrier, commitmentExplanation(rules[carrier])
}

func interlocutorsOrUnknown(ctx SendContext) []SendInterlocutor {
	if len(ctx.Interlocutors) == 0 {
		return []SendInterlocutor{{PersonID: nil, Groups: nil}}
	}
	return ctx.Interlocutors
}

func commitmentCarrier(rules []SendRule, ctx SendContext, who SendInterlocutor) int {
	best := -1
	for i, r := range rules {
		if !ruleCarriesCommitment(r) || !ruleMatches(r, ctx, who) {
			continue
		}
		if best < 0 || ruleSortLess(rules, i, best) {
			best = i
		}
	}
	return best
}

func mostPrudentCarrier(rules []SendRule, carriers []int, defaultMark string) int {
	unknownMarkRank := markRank(effectiveDefaultMark(defaultMark))
	rankOf := func(m string) int {
		switch m {
		case MarkMarquee, MarkNinja:
			return markRank(m)
		default:
			return unknownMarkRank
		}
	}
	bestPos := 0
	for pos := 1; pos < len(carriers); pos++ {
		r, cur := rules[carriers[pos]], rules[carriers[bestPos]]
		if sendRank(r.Send) < sendRank(cur.Send) ||
			(sendRank(r.Send) == sendRank(cur.Send) && rankOf(r.Mark) < rankOf(cur.Mark)) {
			bestPos = pos
		}
	}
	return carriers[bestPos]
}

func commitmentExplanation(g SendRule) string {
	if g.Hidden {
		return "commitment allowed by a mandate of the owner"
	}
	line := fmt.Sprintf("commitment allowed: rule %d (mandate #%d", g.ID, *g.MandateID)
	if g.MandateTitle != nil && *g.MandateTitle != "" {
		line += fmt.Sprintf(" (%s)", *g.MandateTitle)
	}
	line += ")"
	return line
}

func resolveInternal(rules []SendRule, ctx SendContext, defaultMark string) SendMode {
	defMark := effectiveDefaultMark(defaultMark)
	winners, explanation := resolveEachContact(rules, ctx, defMark)
	best := mostPrudentWinner(rules, winners, defMark)
	if len(winners) > 1 {
		explanation = append(explanation, fmt.Sprintf("multiple contacts: most conservative rule applies (contact #%d)", best+1))
	}
	mode := modeOfWinner(rules, winners, winners[best], defMark)
	mode.Explanation = explanation
	if carrier, line := commitmentForMode(rules, ctx, mode.Send, defMark); carrier >= 0 {
		g := rules[carrier]
		mode.CommitmentRuleID = cloneInt64Ptr(&g.ID)
		mode.CommitmentMandateID = cloneInt64Ptr(g.MandateID)
		if line != "" {
			mode.Explanation = append(mode.Explanation, line)
		}
	}
	return mode
}

func resolveEachContact(rules []SendRule, ctx SendContext, defMark string) ([]int, []string) {
	explanation := []string{}
	winners := []int{}
	for _, who := range interlocutorsOrUnknown(ctx) {
		label := "unidentified contact"
		if who.PersonID != nil {
			label = fmt.Sprintf("contact %d", *who.PersonID)
		}
		w, lines := resolveOne(rules, ctx, who)
		winners = append(winners, w)
		if w < 0 {
			explanation = append(explanation, fmt.Sprintf("%s: no matching rule -> proposal/%s (coded default)",
				label, markEnglish(defMark)))
		} else {
			explanation = append(explanation, fmt.Sprintf("%s : %s", label, lines[0]))
			explanation = append(explanation, lines[1:]...)
		}
	}
	return winners, explanation
}

func mostPrudentWinner(rules []SendRule, winners []int, defMark string) int {
	prudenceOf := func(w int) [2]int {
		if w < 0 {
			return [2]int{sendRank(SendProposal), markRank(defMark)}
		}
		return [2]int{sendRank(rules[w].Send), markRank(rules[w].Mark)}
	}
	best := 0
	for i := 1; i < len(winners); i++ {
		p, cur := prudenceOf(winners[i]), prudenceOf(winners[best])
		if p[0] < cur[0] || (p[0] == cur[0] && p[1] < cur[1]) {
			best = i
		}
	}
	return best
}

func modeOfWinner(rules []SendRule, winners []int, winner int, defMark string) SendMode {
	if winner < 0 {
		return SendMode{Send: SendProposal, Mark: defMark}
	}
	g := rules[winner]
	mode := SendMode{Send: g.Send, Mark: g.Mark}
	if g.Mark == MarkMarquee {
		mode.MarkedText = cloneStringPtr(g.MarkedText)
	}
	mode.RuleID, mode.HiddenRule = cloneInt64Ptr(&g.ID), g.Hidden
	mode.MandateID = cloneInt64Ptr(g.MandateID)
	mode.TopicID = cloneInt64Ptr(g.TopicID)
	for _, w := range winners {
		if w >= 0 && rules[w].TopicID == nil {
			mode.WithoutTopic = true
			break
		}
	}
	return mode
}

// Drops the coded system-wide mail default that forbids mail; only a more specific rule may still forbid it.
func WithoutMailDefault(rules []SendRule) []SendRule {
	out := make([]SendRule, 0, len(rules))
	for _, r := range rules {
		if r.SystemDefault && r.ChannelType != nil && *r.ChannelType == ChannelMail && r.Send == SendNever &&
			r.ChannelID == nil && r.PersonID == nil && r.GroupID == nil && r.TopicID == nil && r.MandateID == nil {
			continue
		}
		out = append(out, r)
	}
	return out
}

func WithoutMailMark(mode SendMode) SendMode {
	out := mode
	out.Explanation = append([]string{}, mode.Explanation...)
	if mode.Mark == MarkMarquee {
		out.Explanation = append(out.Explanation, "email: signature mark only applies to chat messages (owner policy)")
	}
	out.Mark = MarkNinja
	out.MarkedText = nil
	return out
}

func ResolveSendMode(rules []SendRule, ctx SendContext, defaultMark string) SendMode {
	if ctx.ChannelType != nil && *ctx.ChannelType == ChannelMail {
		return WithoutMailMark(resolveInternal(WithoutMailDefault(rules), ctx, defaultMark))
	}
	return resolveInternal(rules, ctx, defaultMark)
}

func ResolveCommitment(rules []SendRule, ctx SendContext, mode *SendMode, defaultMark string) bool {
	source := rules
	if ctx.ChannelType != nil && *ctx.ChannelType == ChannelMail {
		source = WithoutMailDefault(rules)
	}
	send := ""
	if mode != nil {
		send = mode.Send
	} else {
		send = ResolveSendMode(rules, ctx, defaultMark).Send
	}
	carrier, _ := commitmentForMode(source, ctx, send, defaultMark)
	return carrier >= 0
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
