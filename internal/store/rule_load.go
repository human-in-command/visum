// Loading rules (ported from `charger`, `affichage`, `source_parole` and `_nom` of
// `assistant/services_rule.py`): every rule, removed ones included, oldest first, with its targets
// and their readable names, and the display line of a rule. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrRuleNotFound refuses a rule id that is not there (`introuvable` on rule).
	ErrRuleNotFound = errors.New("rule not found")
	// ErrStyleNotFound refuses a style id that is not there.
	ErrStyleNotFound = errors.New("style not found")
	// ErrTopicNotFound refuses a topic reference that resolves to nobody.
	ErrTopicNotFound = errors.New("topic not found")
	// ErrStyleChannelNotFound refuses a channel reference that resolves to no channel.
	ErrStyleChannelNotFound = errors.New("channel not found")
	// ErrStyleChannelAmbiguous refuses a channel title that several channels carry.
	ErrStyleChannelAmbiguous = errors.New("ambiguous channel")
	// ErrStyleChannelTypeMismatch refuses a channel whose type is not the one given.
	ErrStyleChannelTypeMismatch = errors.New("channel type does not match")
	// ErrInvalidStyleStatus refuses a style status outside the closed list.
	ErrInvalidStyleStatus = errors.New("unknown style status")
	// ErrUnknownLearningFamily refuses a learning family outside the closed list.
	ErrUnknownLearningFamily = errors.New("unknown learning family")
)

const ruleParoleColumns = "pa.source AS parole_source, pa.canal_fil AS parole_fil, pa.canal_msg AS parole_msg, " +
	"pa.ref_externe AS parole_ref, pa.statut_verif AS parole_statut, pa.citation AS parole_citation"

const ruleTargetsQuery = `SELECT t.*, p.nom AS n_personne, g.nom AS n_groupe, s.libelle AS n_sujet, c.titre AS n_discussion,
	k.slug AS n_compte, e.nom AS n_espace, d.titre AS n_dossier FROM rule_target t
	LEFT JOIN personne p ON p.id=t.personne_id LEFT JOIN groupe g ON g.id=t.groupe_id
	LEFT JOIN sujet s ON s.id=t.sujet_id LEFT JOIN canal c ON c.id=t.canal_id LEFT JOIN compte k ON k.id=t.compte_id
	LEFT JOIN espace e ON e.id=t.espace_id LEFT JOIN dossier d ON d.id=t.dossier_id ORDER BY t.id`

// loadedRule is one rule row as the loader reads it: the pure rule plus the approval fields the
// display needs, which the pure core does not carry.
type loadedRule struct {
	rule             core.StoredRule
	approvalID       int64
	approvalSource   string
	approvalThread   *int64
	approvalMessage  *int64
	approvalRef      *string
	approvalStatus   string
	approvalCitation *string
	citation         *string
	ticket           *string
	category         *string
	statedAt         string
	axisOrder        []string // the axes in the order their first target row appears, as Python's dict keeps them
}

// loadRulesOnConn is `charger`: every rule oldest first, targets and names filled.
func loadRulesOnConn(ctx context.Context, c *sql.Conn) ([]loadedRule, error) {
	rows, err := rowMap(ctx, c,
		"SELECT r.*, "+ruleParoleColumns+" FROM rule r LEFT JOIN parole pa ON pa.id=r.parole_id ORDER BY r.id")
	if err != nil {
		return nil, err
	}
	loaded := make([]loadedRule, 0, len(rows))
	byID := map[int64]int{}
	for _, row := range rows {
		entry, err := loadedRuleFromRow(row)
		if err != nil {
			return nil, err
		}
		byID[entry.rule.ID] = len(loaded)
		loaded = append(loaded, entry)
	}
	targetRows, err := rowMap(ctx, c, ruleTargetsQuery)
	if err != nil {
		return nil, err
	}
	for _, target := range targetRows {
		ruleID, ok := mapInt(target, "rule_id")
		if !ok {
			continue
		}
		idx, ok := byID[ruleID]
		if !ok {
			continue
		}
		appendRuleTarget(&loaded[idx], target)
	}
	// a successor the call does not see (a key with a reach) is not named; without a reach every successor is loaded
	for i := range loaded {
		if next := loaded[i].rule.ReplacedByID; next != nil {
			if _, ok := byID[*next]; !ok {
				loaded[i].rule.ReplacedByID = nil
			}
		}
	}
	return loaded, nil
}

// loadedRuleFromRow reads one rule row (the `r.*` of the loader query).
func loadedRuleFromRow(row map[string]any) (loadedRule, error) {
	id := mustInt(row, "id")
	momentsText := rowString(row, "moments")
	moments := []string{}
	if strings.TrimSpace(momentsText) != "" {
		if err := json.Unmarshal([]byte(momentsText), &moments); err != nil {
			return loadedRule{}, fmt.Errorf("read the moments of rule #%d: %w", id, err)
		}
	}
	rule := core.StoredRule{
		ID: id, Text: rowString(row, "texte"), Moments: moments,
		Names: map[string][]string{}, Source: rowString(row, "source"),
		ToSort:      mustInt(row, "a_trier") != 0,
		WithdrawnAt: rowString(row, "retiree_le"), EndsAt: rowString(row, "fin_le"),
		Rank: intPtr(row, "rang"), ReplacedByID: intPtr(row, "remplacee_par_id"),
		OriginTable: rowString(row, "origine_table"), OriginID: intPtr(row, "origine_id"),
		Category: rowString(row, "categorie"), CreatedAt: rowString(row, "cree_le"),
	}
	return loadedRule{
		rule:             rule,
		approvalID:       mustInt(row, "parole_id"),
		approvalSource:   rowString(row, "parole_source"),
		approvalThread:   intPtr(row, "parole_fil"),
		approvalMessage:  intPtr(row, "parole_msg"),
		approvalRef:      textPtr(row, "parole_ref"),
		approvalStatus:   rowString(row, "parole_statut"),
		approvalCitation: textPtr(row, "parole_citation"),
		citation:         textPtr(row, "citation"), ticket: textPtr(row, "ticket"), category: textPtr(row, "categorie"),
		statedAt: rowString(row, "dite_le"),
	}, nil
}

// appendRuleTarget adds the one filled axis of a target row to a loaded rule (`charger` target walk):
// the id to the targets, the readable name to the names.
func appendRuleTarget(entry *loadedRule, target map[string]any) {
	rule := &entry.rule
	addName := func(axis, name string) {
		if _, seen := rule.Names[axis]; !seen {
			entry.axisOrder = append(entry.axisOrder, axis)
		}
		rule.Names[axis] = append(rule.Names[axis], name)
	}
	if value, ok := mapInt(target, "canal_id"); ok {
		rule.Targets.Discussion = append(rule.Targets.Discussion, value)
		addName("discussion", ruleTargetName("discussion", fmt.Sprintf("%d", value), textPtr(target, "n_discussion")))
	}
	if value, ok := mapInt(target, "personne_id"); ok {
		rule.Targets.Person = append(rule.Targets.Person, value)
		addName("personne", ruleTargetName("personne", fmt.Sprintf("%d", value), textPtr(target, "n_personne")))
	}
	if value, ok := mapInt(target, "groupe_id"); ok {
		rule.Targets.Group = append(rule.Targets.Group, value)
		addName("groupe", ruleTargetName("groupe", fmt.Sprintf("%d", value), textPtr(target, "n_groupe")))
	}
	if value, ok := mapInt(target, "sujet_id"); ok {
		rule.Targets.Topic = append(rule.Targets.Topic, value)
		addName("sujet", ruleTargetName("sujet", fmt.Sprintf("%d", value), textPtr(target, "n_sujet")))
	}
	if value, ok := mapText(target, "canal_type"); ok {
		rule.Targets.ConversationType = append(rule.Targets.ConversationType, value)
		addName("type_discussion", value)
	}
	if value, ok := mapInt(target, "compte_id"); ok {
		rule.Targets.Account = append(rule.Targets.Account, value)
		addName("compte", ruleTargetName("compte", fmt.Sprintf("%d", value), textPtr(target, "n_compte")))
	}
	if value, ok := mapInt(target, "espace_id"); ok {
		rule.Targets.Space = append(rule.Targets.Space, value)
		addName("espace", ruleTargetName("espace", fmt.Sprintf("%d", value), textPtr(target, "n_espace")))
	}
	if value, ok := mapInt(target, "dossier_id"); ok {
		rule.Targets.Case = append(rule.Targets.Case, value)
		addName("dossier", ruleTargetName("dossier", fmt.Sprintf("%d", value), textPtr(target, "n_dossier")))
	}
	if value, ok := mapInt(target, "message_id"); ok {
		rule.Targets.Message = append(rule.Targets.Message, value)
		addName("message", ruleTargetName("message", fmt.Sprintf("%d", value), nil))
	}
}

// ruleTargetName is `_nom`: the collapsed name with the id, or the id alone.
func ruleTargetName(axis, value string, name *string) string {
	if axis == "type_discussion" {
		return value
	}
	if name != nil {
		collapsed := strings.Join(strings.Fields(*name), " ")
		if collapsed != "" {
			return fmt.Sprintf("%s (#%s)", collapsed, value)
		}
	}
	return "#" + value
}

// ruleApprovalLabel is `source_parole`: the reference of the owner's word behind a rule, with the
// not-verified note when it is not verified — a declared approval says so in its own wording.
func ruleApprovalLabel(entry loadedRule, tr *core.Translator) *string {
	if entry.approvalID == 0 {
		return nil
	}
	tr = ruleTranslator(tr)
	var label string
	switch entry.approvalSource {
	case "declaree":
		citation := ""
		if entry.approvalCitation != nil {
			citation = *entry.approvalCitation
		}
		label = tr.T("paroles.libelle_declaree", core.StringParam("texte", citation)) //nolint:misspell // message parameter name, shared with Python
	case "notes":
		ref := ""
		if entry.approvalRef != nil && *entry.approvalRef != "" {
			ref = *entry.approvalRef
		} else if entry.approvalMessage != nil {
			ref = fmt.Sprintf("%d", *entry.approvalMessage)
		}
		label = strings.TrimSpace(entry.approvalSource + " " + ref)
	default:
		word := "thread"
		if tr.Language() == core.LangFrench {
			word = "fil"
		}
		thread := int64(0)
		if entry.approvalThread != nil {
			thread = *entry.approvalThread
		}
		message := int64(0)
		if entry.approvalMessage != nil {
			message = *entry.approvalMessage
		}
		label = fmt.Sprintf("%s %d msg %d", word, thread, message)
	}
	if entry.approvalStatus != "verifiee" && entry.approvalSource != "declaree" {
		label += " (" + tr.T("accueil.parole_non_verifiee") + ")"
	}
	return &label
}

func ruleTranslator(tr *core.Translator) *core.Translator {
	if tr != nil {
		return tr
	}
	fallback, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		return &core.Translator{Lang: core.LangEnglish}
	}
	return fallback
}

// RuleLine is one rule as shown (`affichage`): the empty fields are left out, as the Python dict does.
type RuleLine struct {
	ID           int64               `json:"id"`
	Text         string              `json:"text"`
	Source       string              `json:"source"`
	ToSort       bool                `json:"to_sort,omitempty"`
	Moments      []string            `json:"moments,omitempty"`
	Targets      map[string][]string `json:"targets,omitempty"`
	TargetOrder  []string            `json:"-"` // the axes of Targets in the order of the stored target rows, as Python's dict keeps them
	Approval     *string             `json:"approval,omitempty"`
	Citation     *string             `json:"citation,omitempty"`
	Rank         *int64              `json:"rank,omitempty"`
	Ticket       *string             `json:"ticket,omitempty"`
	Category     *string             `json:"category,omitempty"`
	ReplacedByID *int64              `json:"replaced_by_id,omitempty"`
	StatedAt     *string             `json:"stated_at,omitempty"`
	EndsAt       *string             `json:"ends_at,omitempty"`
	WithdrawnAt  *string             `json:"withdrawn_at,omitempty"`
	History      *string             `json:"history,omitempty"`
}

// ruleLineOf is `affichage`, with its one-line version history marker when given.
func ruleLineOf(entry loadedRule, loc *time.Location, tr *core.Translator, historyMarker *string) RuleLine {
	rule := entry.rule
	line := RuleLine{ID: rule.ID, Text: rule.Text, Source: rule.Source}
	if rule.ToSort {
		line.ToSort = true
	}
	if len(rule.Moments) > 0 {
		line.Moments = rule.Moments
	}
	if len(rule.Names) > 0 {
		// The shown target axes use their English names (the `keys` of names.json); the loader
		// keeps the stored axis names on the pure rule.
		line.Targets = make(map[string][]string, len(rule.Names))
		for axis, names := range rule.Names {
			line.Targets[ruleTargetAxisEnglish(axis)] = names
		}
		for _, axis := range entry.axisOrder {
			line.TargetOrder = append(line.TargetOrder, ruleTargetAxisEnglish(axis))
		}
	}
	if label := ruleApprovalLabel(entry, tr); label != nil {
		line.Approval = label
	}
	line.Citation = entry.citation
	line.Rank = rule.Rank
	line.Ticket = entry.ticket
	line.Category = entry.category
	line.ReplacedByID = rule.ReplacedByID
	line.StatedAt = localPtr(entry.statedAt, loc)
	line.EndsAt = localPtr(rule.EndsAt, loc)
	line.WithdrawnAt = localPtr(rule.WithdrawnAt, loc)
	line.History = historyMarker
	return line
}

// ruleLinesOf is `afficher`: the shown rules, each with its marker from the third version on.
func ruleLinesOf(entries []loadedRule, all []loadedRule, loc *time.Location, tr *core.Translator) []RuleLine {
	replacedBy := map[int64]int64{}
	texts := map[int64]string{}
	for _, entry := range all {
		texts[entry.rule.ID] = entry.rule.Text
		if entry.rule.ReplacedByID != nil {
			replacedBy[entry.rule.ID] = *entry.rule.ReplacedByID
		}
	}
	preds := core.Predecessors(replacedBy)
	lines := make([]RuleLine, 0, len(entries))
	for _, entry := range entries {
		var marker *string
		if _, ok := preds[entry.rule.ID]; ok {
			if text, found := core.VersionMarker(core.RuleChain(entry.rule.ID, texts, preds), core.MaxVersionValue); found {
				marker = &text
			}
		}
		lines = append(lines, ruleLineOf(entry, loc, tr, marker))
	}
	return lines
}

func storedRulesOf(entries []loadedRule) []core.StoredRule {
	rules := make([]core.StoredRule, 0, len(entries))
	for _, entry := range entries {
		rules = append(rules, entry.rule)
	}
	return rules
}

func loadedRulesByID(entries []loadedRule) map[int64]loadedRule {
	byID := make(map[int64]loadedRule, len(entries))
	for _, entry := range entries {
		byID[entry.rule.ID] = entry
	}
	return byID
}

// ruleTargetAxisEnglish is the English name of a stored target axis (the `keys` of names.json).
func ruleTargetAxisEnglish(axis string) string {
	switch axis {
	case "discussion":
		return "conversation"
	case "personne":
		return "person"
	case "groupe":
		return "group"
	case "sujet":
		return "topic"
	case "type_discussion":
		return "conversation_type"
	case "compte":
		return "account"
	case "espace":
		return "space"
	case "dossier":
		return "case"
	case "message":
		return "message"
	default:
		return axis
	}
}
