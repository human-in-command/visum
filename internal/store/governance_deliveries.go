// Reading the decision log and the proposals (ported from `assistant/services_envoi.py`):
// the register lines and summary, the candidate figures, and the proposal listing and card
// with the owner's answers and sends. Strictly read-only throughout.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrInvalidRegisterFilter refuses a register filter outside the known values.
	ErrInvalidRegisterFilter = errors.New("unknown register filter")
	// ErrInvalidJudgment refuses an automatic-send judgment outside yes/no.
	ErrInvalidJudgment = errors.New("unknown automatic-send judgment")
)

// RegisterLine is one line of the decision log (`register show`).
type RegisterLine struct {
	ProposalID     int64   `json:"proposal_id"`
	CreatedAt      string  `json:"created_at"`
	MessageID      *int64  `json:"message_id"`
	ChannelID      *int64  `json:"channel_id"`
	Recipients     *string `json:"recipients"`
	AutoJudgment   *string `json:"auto_judgment"`
	JudgmentReason *string `json:"judgment_reason"`
	Action         string  `json:"action"`
	ComputedSend   *string `json:"computed_send"`
	Answer         *string `json:"answer"`
	Verdict        *string `json:"verdict"`
	Remark         *string `json:"remark"`
	ApprovalAnswer *int64  `json:"approval_answer"`
	PersonID       *int64  `json:"person_id"`
	TopicID        *int64  `json:"topic_id"`
	Person         *string `json:"person"`
	Topic          *string `json:"topic"`
	Channel        *string `json:"channel"`
	ProposedText   *string `json:"proposed_text"`
}

// RegisterShowOptions is the read of `register show`.
type RegisterShowOptions struct {
	MessageID    *int64
	AutoJudgment string
	Verdict      string
	Action       string
	Limit        *int
	Warn         func(string)
}

// RegisterShowResult is the answer of `register show`, with its cutoff summary.
type RegisterShowResult struct {
	Lines     []RegisterLine `json:"lines"`
	Total     int            `json:"total"`
	Truncated bool           `json:"truncated"`
}

var validRegisterVerdicts = []string{"juste", "a_tort_audacieux", "a_constater"} //nolint:misspell // stored verdicts shared with Python
var validRegisterActions = []string{"rien", "propose", "envoye"}                 //nolint:misspell // stored actions shared with Python

// RegisterShow is `register show` (cmd_registre_voir).
func (d *DB) RegisterShow(ctx context.Context, opts RegisterShowOptions) (RegisterShowResult, error) {
	cond := []string{}
	args := []any{}
	if opts.MessageID != nil {
		cond = append(cond, "r.message_id=?")
		args = append(args, *opts.MessageID)
	}
	if opts.AutoJudgment != "" {
		if opts.AutoJudgment != "oui" && opts.AutoJudgment != "non" { //nolint:misspell // stored judgment shared with Python
			return RegisterShowResult{}, fmt.Errorf("%w: %q", ErrInvalidJudgment, opts.AutoJudgment)
		}
		cond = append(cond, "r.jugement_auto=?")
		args = append(args, opts.AutoJudgment)
	}
	if opts.Verdict != "" {
		if !containsString(validRegisterVerdicts, opts.Verdict) {
			return RegisterShowResult{}, fmt.Errorf("%w: verdict %q", ErrInvalidRegisterFilter, opts.Verdict)
		}
		cond = append(cond, "r.verdict=?")
		args = append(args, opts.Verdict)
	}
	if opts.Action != "" {
		if !containsString(validRegisterActions, opts.Action) {
			return RegisterShowResult{}, fmt.Errorf("%w: action %q", ErrInvalidRegisterFilter, opts.Action)
		}
		cond = append(cond, "r.action=?")
		args = append(args, opts.Action)
	}
	// Sealed proposals stay out of the decision log (#695); the condition reads always true when nobody
	// is sealed, and it uses only `r` columns so the cutoff count shares it.
	cond = append(cond, unsealedProposalCondition("r"))
	where := ""
	if len(cond) > 0 {
		where = "WHERE " + cond[0]
		for _, piece := range cond[1:] {
			where += " AND " + piece
		}
		where += " "
	}
	limit := listLimitValue(opts.Limit, 30)
	result := RegisterShowResult{Lines: []RegisterLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, `
			SELECT r.*, pe.nom AS personne, s.slug AS sujet, c.titre AS canal, pr.texte AS texte_propose
			FROM v_registre r LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN sujet s ON s.id=r.sujet_id
			LEFT JOIN canal c ON c.id=r.canal_id LEFT JOIN proposition pr ON pr.id=r.proposition_id
			`+where+`ORDER BY r.proposition_id DESC LIMIT ?`, append(args, limit)...)
		if err != nil {
			return err
		}
		sees, err := d.mandateSightOnConn(ctx, c)
		if err != nil {
			return err
		}
		for _, row := range rows {
			reason := textPtr(row, "jugement_raison")
			if reason != nil {
				cut := core.WithoutUnseenMandateNumbers(*reason, sees)
				reason = &cut
			}
			result.Lines = append(result.Lines, RegisterLine{
				ProposalID: mustInt(row, "proposition_id"), CreatedAt: rowString(row, "cree_le"),
				MessageID: intPtr(row, "message_id"), ChannelID: intPtr(row, "canal_id"),
				Recipients: textPtr(row, "destinataires"), AutoJudgment: textPtr(row, "jugement_auto"),
				JudgmentReason: reason, Action: rowString(row, "action"),
				ComputedSend: textPtr(row, "envoi_calcule"), Answer: textPtr(row, "reponse"),
				Verdict: textPtr(row, "verdict"), Remark: textPtr(row, "remarque"),
				ApprovalAnswer: intPtr(row, "parole_reponse"), PersonID: intPtr(row, "personne_id"),
				TopicID: intPtr(row, "sujet_id"), Person: textPtr(row, "personne"), Topic: textPtr(row, "sujet"),
				Channel: textPtr(row, "canal"), ProposedText: textPtr(row, "texte_propose"),
			})
		}
		return nil
	})
	if err != nil {
		return RegisterShowResult{}, err
	}
	info, err := d.ListCutoff(ctx, len(result.Lines),
		"v_registre r LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN sujet s ON s.id=r.sujet_id "+
			"LEFT JOIN canal c ON c.id=r.canal_id "+where, args, opts.Warn)
	if err != nil {
		return RegisterShowResult{}, err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

// RegisterSummaryLine is one person-by-topic line of the register summary.
type RegisterSummaryLine struct {
	PersonID     *int64   `json:"person_id"`
	TopicID      *int64   `json:"topic_id"`
	Person       *string  `json:"person"`
	Topic        *string  `json:"topic"`
	Total        int64    `json:"total"`
	NoAction     int64    `json:"no_action"`
	Proposed     int64    `json:"proposed"`
	Sent         int64    `json:"sent"`
	Decided      int64    `json:"decided"`
	Right        int64    `json:"right"`
	WrongTooBold int64    `json:"wrong_too_bold"`
	ToObserve    int64    `json:"to_observe"`
	Accuracy     *float64 `json:"accuracy"`
}

// RegisterSummaryOptions is the read of `register summary`.
type RegisterSummaryOptions struct {
	Week bool // the last seven days only
	Now  string
}

// RegisterSummaryResult is the answer of `register summary`.
type RegisterSummaryResult struct {
	Since          *string               `json:"since"`
	Lines          []RegisterSummaryLine `json:"lines"`
	TotalLines     int                   `json:"total_lines"`
	AutomaticSends int64                 `json:"automatic_sends"`
	Note           string                `json:"note"`
}

// RegisterSummary is `register summary` (cmd_registre_bilan).
func (d *DB) RegisterSummary(ctx context.Context, opts RegisterSummaryOptions) (RegisterSummaryResult, error) {
	result := RegisterSummaryResult{Lines: []RegisterSummaryLine{}}
	conds := []string{unsealedProposalCondition("r")} // sealed proposals stay out of the summary figures (#695)
	args := []any{}
	if opts.Week {
		nowText := d.governanceNow(opts.Now)
		now, err := core.ParseUTC(nowText)
		if err != nil {
			return RegisterSummaryResult{}, fmt.Errorf("read the summary since %q: %w", nowText, err)
		}
		since := core.ToUTCISO(now.AddDate(0, 0, -7))
		result.Since = &since
		conds = append(conds, "r.cree_le>=?")
		args = append(args, since)
	}
	where := "WHERE " + strings.Join(conds, " AND ") + " "
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, `
			SELECT r.personne_id, r.sujet_id, pe.nom AS personne, s.slug AS sujet, COUNT(*) AS total,
			  COALESCE(SUM(r.action='rien'),0) AS sans_action, COALESCE(SUM(r.action='propose'),0) AS proposees,
			  COALESCE(SUM(r.action='envoye'),0) AS envoyees, COALESCE(SUM(r.reponse IS NOT NULL),0) AS decidees,
			  COALESCE(SUM(r.verdict='juste'),0) AS justes,
			  COALESCE(SUM(r.verdict='a_tort_audacieux'),0) AS a_tort_audacieux,
			  COALESCE(SUM(r.reponse IS NOT NULL AND r.verdict='a_constater'),0) AS a_constater
			FROM v_registre r LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN sujet s ON s.id=r.sujet_id
			`+where+`GROUP BY r.personne_id, r.sujet_id ORDER BY total DESC`, args...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			right := mustInt(row, "justes")
			bold := mustInt(row, "a_tort_audacieux")
			result.Lines = append(result.Lines, RegisterSummaryLine{
				PersonID: intPtr(row, "personne_id"), TopicID: intPtr(row, "sujet_id"),
				Person: textPtr(row, "personne"), Topic: textPtr(row, "sujet"), Total: mustInt(row, "total"),
				NoAction: mustInt(row, "sans_action"), Proposed: mustInt(row, "proposees"), Sent: mustInt(row, "envoyees"),
				Decided: mustInt(row, "decidees"), Right: right,
				WrongTooBold: bold, ToObserve: mustInt(row, "a_constater"),
				Accuracy: core.RegisterAccuracy(right, bold),
			})
		}
		var automatic int64
		query := "SELECT COUNT(*) FROM envoi WHERE mode='auto' AND simule=0"
		countArgs := []any{}
		if result.Since != nil {
			query += " AND le>=?"
			countArgs = append(countArgs, *result.Since)
		}
		if err := c.QueryRowContext(ctx, query, countArgs...).Scan(&automatic); err != nil {
			return fmt.Errorf("count the automatic sends: %w", err)
		}
		result.AutomaticSends = automatic
		return nil
	})
	if err != nil {
		return RegisterSummaryResult{}, err
	}
	result.TotalLines = len(result.Lines)
	result.Note = "accuracy = right / (right + wrong), over the proposals decided by the owner"
	return result, nil
}

// CandidateLine is one channel-by-person-by-topic figure set (`candidates`).
type CandidateLine struct {
	ChannelID     *int64       `json:"channel_id"`
	PersonID      *int64       `json:"person_id"`
	TopicID       *int64       `json:"topic_id"`
	Proposals     int64        `json:"proposals"`
	ValidatedAsIs int64        `json:"validated_as_is_count"`
	NonCommitting int64        `json:"non_committing_approvals"`
	Committing    int64        `json:"committing_approvals"`
	Corrected     int64        `json:"corrected"`
	Refused       int64        `json:"refused"`
	Right         int64        `json:"right"`
	Wrong         int64        `json:"wrong"`
	Last          *string      `json:"last"`
	Channel       *string      `json:"channel"`
	ChannelType   *string      `json:"channel_type"`
	Person        *string      `json:"person"`
	Topic         *string      `json:"topic"`
	CurrentMode   *CurrentMode `json:"current_mode,omitempty"`
}

// unsealedCandidateGroupCondition is true for a `v_candidats` row a read may show (#695). The grouped view
// keeps no message link, so a group hides when its channel or its person is sealed: a proposal is sealed
// through its channel or its author, and the grouped person is the author of the underlying message.
func unsealedCandidateGroupCondition(alias string) string {
	return "(COALESCE(" + alias + ".canal_id,0) NOT IN (" + sealedChannelIDsSQL() + ") " +
		"AND COALESCE(" + alias + ".personne_id,0) NOT IN (" + sealedPersonIDsSQL + "))"
}

// candidateLines reads the candidate figures with their names, on a read connection; groups tied to a sealed
// channel or person stay out (#695).
func candidateLines(ctx context.Context, c *sql.Conn) ([]CandidateLine, error) {
	rows, err := rowMap(ctx, c, candidateLinesSQL())
	if err != nil {
		return nil, err
	}
	lines := make([]CandidateLine, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, CandidateLine{
			ChannelID: intPtr(row, "canal_id"), PersonID: intPtr(row, "personne_id"), TopicID: intPtr(row, "sujet_id"),
			Proposals: mustInt(row, "propositions"), ValidatedAsIs: mustInt(row, "validees_telles_quelles"),
			NonCommitting: mustInt(row, "validees_sans_engagement"), Committing: mustInt(row, "validees_engageantes"),
			Corrected: mustInt(row, "corrigees"), Refused: mustInt(row, "refusees"), Right: mustInt(row, "justes"),
			Wrong: mustInt(row, "a_tort"), Last: textPtr(row, "derniere"), Channel: textPtr(row, "canal"),
			ChannelType: textPtr(row, "canal_type"), Person: textPtr(row, "personne"), Topic: textPtr(row, "sujet"),
		})
	}
	return lines, nil
}

// candidateLinesSQL reads the candidate figures with their readable names.
func candidateLinesSQL() string {
	return `
		SELECT v.*, c.titre AS canal, c.type AS canal_type, p.nom AS personne, s.slug AS sujet
		FROM v_candidats v LEFT JOIN canal c ON c.id=v.canal_id LEFT JOIN personne p ON p.id=v.personne_id
		LEFT JOIN sujet s ON s.id=v.sujet_id WHERE ` + unsealedCandidateGroupCondition("v") +
		` ORDER BY v.propositions DESC, v.derniere DESC`
}

// CandidatesResult is the answer of `candidates`.
type CandidatesResult struct {
	Candidates []CandidateLine `json:"candidates"`
	Total      int             `json:"total"`
	Note       string          `json:"note"`
}

// Candidates is `candidates` (cmd_candidats): figures only, no rule proposed.
func (d *DB) Candidates(ctx context.Context) (CandidatesResult, error) {
	var lines []CandidateLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		lines, err = candidateLines(ctx, c)
		return err
	})
	if err != nil {
		return CandidatesResult{}, err
	}
	return CandidatesResult{Candidates: lines, Total: len(lines),
		Note: "decision-log figures only: no fixed rule proposes a mandate"}, nil
}
