// Reading approvals, mandates, suggestions, the automatic-send switch and the phase
// (ported from `assistant/services_regles.py`): who approved what, which mandates stand
// and which reviews fall due, the figures behind a suggestion, and the switch state.
// Strictly read-only: an expired mandate reads as expired here and is written nowhere.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrInvalidApprovalStatus refuses an approval check status outside the known ones.
	ErrInvalidApprovalStatus = errors.New("unknown approval status")
	// ErrInvalidMandateFilter is kept for symmetry with the other invalid filters.
	ErrInvalidMandateFilter = errors.New("unknown mandate state")
)

// ApprovalLine is one recorded approval (`approval list`).
type ApprovalLine struct {
	ID            int64   `json:"id"`
	CreatedAt     string  `json:"created_at"`
	ChannelThread int64   `json:"channel_thread"`
	ChannelMsg    int64   `json:"channel_msg"`
	Author        *string `json:"author"`
	StatedAt      *string `json:"stated_at"`
	Citation      *string `json:"citation"`
	CheckStatus   string  `json:"check_status"`
	VerifiedAt    *string `json:"verified_at"`
	Source        string  `json:"source"`
	ExternalRef   *string `json:"external_ref"`
}

// ApprovalListOptions is the read of `approval list`.
type ApprovalListOptions struct {
	Status string // a check status, "" for all
	Limit  *int   // nil reads 20; 0 lists all
	Warn   func(string)
}

// ApprovalListResult is the answer of `approval list`, with its cutoff summary.
type ApprovalListResult struct {
	Approvals []ApprovalLine `json:"approvals"`
	Total     int            `json:"total"`
	Truncated bool           `json:"truncated"`
}

// ApprovalList is `approval list` (cmd_parole_lister).
func (d *DB) ApprovalList(ctx context.Context, opts ApprovalListOptions) (ApprovalListResult, error) {
	where := ""
	args := []any{}
	if opts.Status != "" {
		if !containsString(core.ApprovalCheckStatuses, opts.Status) {
			return ApprovalListResult{}, fmt.Errorf("%w: %q", ErrInvalidApprovalStatus, opts.Status)
		}
		where = "WHERE statut_verif=? "
		args = append(args, opts.Status)
	}
	limit := listLimitValue(opts.Limit, 20)
	result := ApprovalListResult{Approvals: []ApprovalLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT * FROM parole "+where+"ORDER BY id DESC LIMIT ?", append(args, limit)...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			line := ApprovalLine{
				ID: mustInt(row, "id"), CreatedAt: rowString(row, "cree_le"),
				ChannelThread: mustInt(row, "canal_fil"), ChannelMsg: mustInt(row, "canal_msg"),
				StatedAt: textPtr(row, "dite_le"), Citation: textPtr(row, "citation"),
				CheckStatus: rowString(row, "statut_verif"), VerifiedAt: textPtr(row, "verifiee_le"),
				Source: rowString(row, "source"), ExternalRef: textPtr(row, "ref_externe"),
			}
			if author, ok := mapText(row, "auteur"); ok {
				label := core.ApprovalAuthorLabel(author)
				line.Author = &label
			}
			result.Approvals = append(result.Approvals, line)
		}
		return nil
	})
	if err != nil {
		return ApprovalListResult{}, err
	}
	info, err := d.ListCutoff(ctx, len(result.Approvals), "parole "+where, args, opts.Warn)
	if err != nil {
		return ApprovalListResult{}, err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

// MandateRuleLine is one matrix rule of a mandate (`regle_mode` rows of the mandate).
type MandateRuleLine struct {
	ID            int64    `json:"id"`
	CreatedAt     string   `json:"created_at"`
	MandateID     *int64   `json:"mandate_id"`
	ChannelID     *int64   `json:"channel_id"`
	ChannelType   *string  `json:"channel_type"`
	PersonID      *int64   `json:"person_id"`
	GroupID       *int64   `json:"group_id"`
	TopicID       *int64   `json:"topic_id"`
	Send          string   `json:"send"`
	Mark          string   `json:"mark"`
	MarkedText    *string  `json:"marked_text"`
	SystemDefault bool     `json:"system_default"`
	AccountID     *int64   `json:"account_id"`
	SpaceID       *int64   `json:"space_id"`
	Tool          *string  `json:"tool"`
	Group         *string  `json:"group,omitempty"`
	GroupMembers  []string `json:"members,omitempty"`
}

// MandateLine is one mandate of `mandate list`, expiry and review computed at the reading
// instant, its lines attached.
type MandateLine struct {
	ID             int64             `json:"id"`
	CreatedAt      string            `json:"created_at"`
	Title          string            `json:"title"`
	Text           *string           `json:"text"`
	Origin         string            `json:"origin"`
	State          string            `json:"state"`
	ApprovalID     *int64            `json:"approval_id"`
	ActiveFrom     *string           `json:"active_from"`
	ExpiresAt      *string           `json:"expires_at"`
	Supervision    string            `json:"supervision"`
	Justification  *string           `json:"justification"`
	Ticket         *string           `json:"ticket"`
	Commitment     bool              `json:"commitment"`
	KeyID          *int64            `json:"client_key_id"` // the client key it serves (#797), nil for none
	KeyLabel       *string           `json:"client_key_label"`
	ComputedExpiry bool              `json:"computed_expiry,omitempty"`
	ExpiresLocal   *string           `json:"expires_local"`
	Lines          []MandateRuleLine `json:"lines"`
	LastReview     *string           `json:"last_review,omitempty"`
	ToReview       bool              `json:"to_review,omitempty"`
}

// MandateListOptions is the read of `mandate list`.
type MandateListOptions struct {
	All      bool // the full history, not only active and proposed
	Now      string
	Location *time.Location
	Warn     func(string)
}

// MandateListResult is the answer of `mandate list`.
type MandateListResult struct {
	Mandates []MandateLine `json:"mandates"`
	Total    int           `json:"total"`
	ToReview []int64       `json:"to_review"`
}

// mandateRuleLines reads the rules of one mandate, group slugs and members attached.
func mandateRuleLines(ctx context.Context, c *sql.Conn, mandateID int64) ([]MandateRuleLine, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM regle_mode WHERE mandat_id=? ORDER BY id", mandateID)
	if err != nil {
		return nil, err
	}
	lines := []MandateRuleLine{}
	for _, row := range rows {
		line := MandateRuleLine{
			ID: mustInt(row, "id"), CreatedAt: rowString(row, "cree_le"), MandateID: intPtr(row, "mandat_id"),
			ChannelID: intPtr(row, "canal_id"), ChannelType: textPtr(row, "canal_type"),
			PersonID: intPtr(row, "personne_id"), GroupID: intPtr(row, "groupe_id"), TopicID: intPtr(row, "sujet_id"),
			Send: rowString(row, "envoi"), Mark: rowString(row, "marque"), MarkedText: textPtr(row, "texte_marque"),
			SystemDefault: mustInt(row, "defaut_systeme") != 0, AccountID: intPtr(row, "compte_id"),
			SpaceID: intPtr(row, "espace_id"), Tool: textPtr(row, "outil"),
		}
		if groupID, ok := mapInt(row, "groupe_id"); ok {
			group, err := oneRow(ctx, c, "SELECT slug FROM groupe WHERE id=?", groupID)
			if err != nil {
				return nil, err
			}
			if group != nil {
				line.Group = textPtr(group, "slug")
			}
			members, err := groupMemberNames(ctx, c, groupID)
			if err != nil {
				return nil, err
			}
			line.GroupMembers = members
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// MandateList is `mandate list` (cmd_mandat_lister), of the mandates the caller may see: a pure reading, where a mandate past
// its end date already reads expired, and active ones past their review delay are flagged.
func (d *DB) MandateList(ctx context.Context, opts MandateListOptions) (MandateListResult, error) {
	nowISO := d.governanceNow(opts.Now)
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return MandateListResult{}, fmt.Errorf("read the mandates at %q: %w", nowISO, err)
	}
	result := MandateListResult{Mandates: []MandateLine{}, ToReview: []int64{}}
	where := ""
	if !opts.All {
		where = "WHERE etat IN ('actif','propose') "
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT mandat.*, (SELECT label FROM client_key k WHERE k.id=mandat.client_key_id) "+
			"AS client_key_label FROM mandat "+where+"ORDER BY id")
		if err != nil {
			return err
		}
		for _, row := range d.seenMandates(rows) {
			basis := core.MandateBasis{
				State: rowString(row, "etat"), ExpiresAt: rowString(row, "expire_le"),
				ActiveFrom: rowString(row, "actif_du"), CreatedAt: rowString(row, "cree_le"),
			}
			effective, computed := core.EffectiveMandateState(basis, nowISO)
			if computed && !opts.All {
				continue
			}
			line := MandateLine{
				ID: mustInt(row, "id"), CreatedAt: rowString(row, "cree_le"), Title: rowString(row, "titre"),
				Text: textPtr(row, "texte"), Origin: rowString(row, "origine"), State: effective,
				ApprovalID: intPtr(row, "parole_id"), ActiveFrom: textPtr(row, "actif_du"),
				ExpiresAt: textPtr(row, "expire_le"), Supervision: rowString(row, "supervision"),
				Justification: textPtr(row, "justification"), Ticket: textPtr(row, "ticket"),
				Commitment: mustInt(row, "engagement") != 0, ComputedExpiry: computed,
				KeyID: intPtr(row, creatorKeyColumn), KeyLabel: textPtr(row, "client_key_label"),
				ExpiresLocal: localPtr(rowString(row, "expire_le"), opts.Location),
			}
			lines, err := mandateRuleLines(ctx, c, line.ID)
			if err != nil {
				return err
			}
			line.Lines = lines
			if effective == core.MandateStateActive {
				stateRows, err := rowMap(ctx, c,
					"SELECT le FROM mandat_etat WHERE mandat_id=? AND etat='actif'", line.ID)
				if err != nil {
					return err
				}
				times := []string{}
				for _, stateRow := range stateRows {
					times = append(times, rowString(stateRow, "le"))
				}
				last := core.LastReviewAt(times, basis)
				line.LastReview = &last
				if core.MandateReviewDue(last, now) {
					line.ToReview = true
					result.ToReview = append(result.ToReview, line.ID)
				}
			}
			result.Mandates = append(result.Mandates, line)
		}
		return nil
	})
	if err != nil {
		return MandateListResult{}, err
	}
	result.Total = len(result.Mandates)
	if len(result.ToReview) > 0 && opts.Warn != nil {
		parts := make([]string, 0, len(result.ToReview))
		for _, id := range result.ToReview {
			parts = append(parts, fmt.Sprintf("#%d", id))
		}
		opts.Warn(fmt.Sprintf("mandate(s) %s not reviewed for %d days: to review with the owner (visum mandate review)",
			strings.Join(parts, ", "), core.ReviewDays))
	}
	return result, nil
}

// CurrentMode is the mode a candidate context resolves to today.
type CurrentMode struct {
	Send      string `json:"send"`
	Mark      string `json:"mark"`
	MandateID *int64 `json:"mandate_id"`
}

// MandateSuggestionsOptions is the read of `mandate suggestions`.
type MandateSuggestionsOptions struct {
	Now         string
	DefaultMark string
}

// MandateSuggestionsResult is the answer of `mandate suggestions`.
type MandateSuggestionsResult struct {
	Candidates []CandidateLine `json:"candidates"`
	Total      int             `json:"total"`
	Note       string          `json:"note"`
}

// MandateSuggestions is `mandate suggestions` (cmd_mandat_suggestions): the decision-log
// figures with the mode each candidate context resolves to today. No rule is proposed.
func (d *DB) MandateSuggestions(ctx context.Context, opts MandateSuggestionsOptions) (MandateSuggestionsResult, error) {
	now := d.governanceNow(opts.Now)
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return MandateSuggestionsResult{}, err
	}
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return MandateSuggestionsResult{}, err
	}
	var candidates []CandidateLine
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		candidates, err = candidateLines(ctx, c)
		if err != nil {
			return err
		}
		// A group with no approval of a non-committing reply has nothing to suggest (#834).
		candidates = slices.DeleteFunc(candidates, func(line CandidateLine) bool { return line.NonCommitting == 0 })
		for i := range candidates {
			cand := &candidates[i]
			var channelRow map[string]any
			if cand.ChannelID != nil {
				channelRow, err = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", *cand.ChannelID)
				if err != nil {
					return err
				}
			}
			var channelID, topicID *int64
			var channelType *string
			if channelRow != nil {
				id := mustInt(channelRow, "id")
				channelID = &id
				ctype := rowString(channelRow, "type")
				channelType = &ctype
			} else {
				channelType = cand.ChannelType
			}
			topicID = cand.TopicID
			var interlocutors []core.SendInterlocutor
			if cand.PersonID != nil {
				groups, err := governanceGroupIDs(ctx, c, cand.PersonID)
				if err != nil {
					return err
				}
				interlocutors = []core.SendInterlocutor{{PersonID: cand.PersonID, Groups: groups}}
			} else {
				interlocutors, err = governanceInterlocutors(ctx, c, channelRow, nil)
				if err != nil {
					return err
				}
			}
			sendCtx := core.SendContext{ChannelID: channelID, ChannelType: channelType, TopicID: topicID,
				Interlocutors: interlocutors}
			mode := core.ResolveSendMode(rules, sendCtx, defMark)
			cand.CurrentMode = &CurrentMode{Send: mode.Send, Mark: mode.Mark, MandateID: mode.MandateID}
		}
		return nil
	})
	if err != nil {
		return MandateSuggestionsResult{}, err
	}
	return MandateSuggestionsResult{
		Candidates: candidates,
		Total:      len(candidates),
		Note:       "decision-log figures only: no fixed rule proposes a mandate; the suggestion is up to the agent's judgment, the owner always confirms",
	}, nil
}

// settingOr reads one setting, answering the given default when it is not there.
func (d *DB) settingOr(ctx context.Context, key, fallback string) (string, error) {
	value, ok, err := d.Setting(ctx, key)
	if err != nil {
		return "", err
	}
	if !ok {
		return fallback, nil
	}
	return value, nil
}

// AutoStateOptions is the read of `auto state`.
type AutoStateOptions struct {
	Now string
}

// AutoStateResult is `auto state`: the kill switch, the phase, and what stands active.
type AutoStateResult struct {
	Suspended         bool   `json:"suspended"`          // for the caller: by the global switch or the one of its key
	SuspendedGlobally bool   `json:"suspended_globally"` // by the global switch
	Phase             string `json:"phase"`
	ActiveMandates    int64  `json:"active_mandates"`
	ActiveAutoLines   int    `json:"active_auto_lines"`
}

// AutoState is `auto state` (cmd_auto_etat).
func (d *DB) AutoState(ctx context.Context, opts AutoStateOptions) (AutoStateResult, error) {
	now := d.governanceNow(opts.Now)
	suspension, err := d.AutoSuspension(ctx)
	if err != nil {
		return AutoStateResult{}, err
	}
	phase, err := d.settingOr(ctx, "phase", "adoption")
	if err != nil {
		return AutoStateResult{}, err
	}
	var mandates []map[string]any
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		mandates, err = rowMap(ctx, c,
			"SELECT id, client_key_id FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le>?)", now)
		return err
	})
	if err != nil {
		return AutoStateResult{}, fmt.Errorf("count the active mandates: %w", err)
	}
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return AutoStateResult{}, err
	}
	active, autoLines := d.autoCounts(mandates, rules)
	return AutoStateResult{Suspended: suspension.On(), SuspendedGlobally: suspension.Global, Phase: phase, ActiveMandates: active, ActiveAutoLines: autoLines}, nil
}

// autoCounts counts the mandates and the automatic mode lines the caller acts under. Under a reach, only what names the
// key itself counts: the rest is a count of the owner's rules for the whole installation.
func (d *DB) autoCounts(mandates []map[string]any, rules []core.SendRule) (active int64, autoLines int) {
	for _, row := range d.heldMandates(mandates) {
		if d.reach == nil || d.ownMandate(intPtr(row, creatorKeyColumn)) {
			active++
		}
	}
	for _, rule := range rules {
		if rule.Send == core.SendAuto && (d.reach == nil || d.ownMandate(rule.MandateKeyID)) {
			autoLines++
		}
	}
	return active, autoLines
}

// IncomingWakeup is the incoming-message wake-up state of `phase show`.
type IncomingWakeup struct {
	Setting bool   `json:"setting"`
	Phase   string `json:"phase"`
	Active  bool   `json:"active"`
	Note    string `json:"note"`
}

// PhaseShowResult is `phase show`: the phase, its reports, and the incoming wake-up.
type PhaseShowResult struct {
	Phase                 string            `json:"phase"`
	Reports               core.PhaseReports `json:"reports"`
	IncomingMessageWakeup IncomingWakeup    `json:"incoming_message_wakeup"`
}

// PhaseShow is `phase show` (cmd_phase_voir).
func (d *DB) PhaseShow(ctx context.Context) (PhaseShowResult, error) {
	phase, err := d.settingOr(ctx, "phase", "adoption")
	if err != nil {
		return PhaseShowResult{}, err
	}
	wakeupText, err := d.settingOr(ctx, "reveil_message_entrant", "1")
	if err != nil {
		return PhaseShowResult{}, err
	}
	enabled := wakeupText == "1"
	return PhaseShowResult{
		Phase:   phase,
		Reports: core.PhaseReportsFor(phase, core.SupervisionPerPhase),
		IncomingMessageWakeup: IncomingWakeup{
			Setting: enabled,
			Phase:   phase,
			Active:  phase == core.PhaseAdoption && enabled,
			Note:    "active only in the adoption phase AND with the setting at 1; `visum phase set cruise` disables it in effect",
		},
	}, nil
}
