// Read-only: the welcomed version is only read here, the caller records the installed one once the full
// welcome is built.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type WelcomeOptions struct {
	NowISO               string
	Location             *time.Location
	Translator           *core.Translator
	Short                bool
	DefaultMark          string
	LearningWindow       *int
	LearningLimit        *int
	LearningWindowDays   int
	LearningCap          int
	LearningIntervalDays int
	EmbeddingModel       string
	// NoWakeChannel is set when `[notification] mode` is none: no signal is sent, so a wake-up never signalled is
	// open, not failed.
	NoWakeChannel bool
}

type WelcomeMandate struct {
	ID           int64
	Title        *string
	Text         *string
	Origin       *string
	Supervision  *string
	Commitment   string
	ExpiresLocal *string
	Rules        []string
	KeyID        *int64 // the client key it names (#797), nil for none
}

type WelcomeWakeup struct {
	ID           int64
	Cause        string
	AtLocal      *string
	Acknowledged bool
}

type WelcomeOldWakeups struct {
	Count       int
	OldestLocal string
}

type WelcomeFailedWakeup struct {
	ID      int64
	Cause   string
	AtLocal *string
	Show    string
}

type WelcomeToHandle struct {
	Immediate     int
	Point         int
	None          int
	Total         int
	ToConfirm     int
	ToRead        int
	Informational int
	Handled       int
}

type WelcomeKeyPerson struct {
	Name            *string
	Slug            *string
	Function        *string
	Organization    *string
	Trust           string
	OpenCases       int64
	ToReply         int64
	LastInteraction *string
	History         map[string]string
}

type WelcomeResult struct {
	Owner              string
	SeenVersion        string
	Onboarding         *core.OnboardingBlock
	OnboardingWarn     string
	Phase              *string
	AutoSuspended      bool
	Mandates           []WelcomeMandate
	AutoMandateInForce bool
	OpenWakeups        []WelcomeWakeup
	OldWakeups         *WelcomeOldWakeups
	FailedWakeups      []WelcomeFailedWakeup
	NoWakeChannel      bool
	ToHandle           WelcomeToHandle
	Duplicates         int
	GroupsLine         string
	Paces              []PaceLine
	StylesToValidate   int
	Uncertain          []UncertainSend
	Rules              []RuleLine
	RulesToSort        int
	KeyPeople          []WelcomeKeyPerson
	KeyPeopleCount     int
	FollowRules        []FollowLine
	// NoFollowRule says the base holds no follow rule at all: `welcome` then offers some (visum#960).
	NoFollowRule    bool
	Learning        core.LearningProactiveBlock
	LearningLastISO string
	Gaps            []core.RecordedGap
	Review          core.ReviewFacts
	ReviewDismissed map[string]string
}

func (d *DB) Welcome(ctx context.Context, opts WelcomeOptions) (WelcomeResult, error) {
	result := WelcomeResult{
		Mandates: []WelcomeMandate{}, OpenWakeups: []WelcomeWakeup{},
		FailedWakeups: []WelcomeFailedWakeup{}, Paces: []PaceLine{},
		Uncertain: []UncertainSend{}, Rules: []RuleLine{},
		KeyPeople: []WelcomeKeyPerson{}, FollowRules: []FollowLine{},
	}
	tr := ruleTranslator(opts.Translator)
	if err := d.welcomeCore(ctx, opts, tr, &result); err != nil {
		return WelcomeResult{}, err
	}
	if err := d.welcomeRulesAndPeople(ctx, opts, tr, &result); err != nil {
		return WelcomeResult{}, err
	}
	learning, err := d.welcomeLearning(ctx, opts, tr, &result)
	if err != nil {
		return WelcomeResult{}, err
	}
	result.Learning = learning
	if now, perr := core.ParseUTC(opts.NowISO); perr == nil {
		if result.Gaps, err = d.RecentCollectionGaps(ctx, now); err != nil {
			return WelcomeResult{}, err
		}
	}
	if err = d.welcomeReview(ctx, opts, &result); err != nil {
		return WelcomeResult{}, err
	}
	return d.reachWelcome(result), nil
}

func (d *DB) welcomeCore(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) error {
	seenVersion, _, err := d.Setting(ctx, core.SeenVersionKey)
	if err != nil {
		return err
	}
	phase, phaseFound, err := d.Setting(ctx, "phase")
	if err != nil {
		return err
	}
	if phaseFound {
		result.Phase = &phase
	}
	if result.AutoSuspended, err = d.AutoSuspended(ctx); err != nil {
		return err
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		return d.welcomeCoreRead(ctx, c, opts, tr, seenVersion, result)
	})
	if err != nil {
		return fmt.Errorf("read welcome: %w", err)
	}
	block, warn := d.OnboardingBlockGuarded(ctx, opts.NowISO, opts.Location, tr)
	result.Onboarding = block
	result.OnboardingWarn = warn
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return err
	}
	result.ToHandle = welcomeToHandle(pairs)
	paces, err := d.PaceList(ctx, opts.NowISO, opts.Location)
	if err != nil {
		return err
	}
	result.Paces = paces.Paces
	follow, err := d.FollowList(ctx, false)
	if err != nil {
		return err
	}
	result.FollowRules = follow.Rules
	result.NoFollowRule = len(follow.Rules) == 0
	return nil
}

func (d *DB) welcomeCoreRead(ctx context.Context, c *sql.Conn, opts WelcomeOptions, tr *core.Translator,
	seenVersion string, result *WelcomeResult) error {
	ownerRow, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='titulaire_nom'")
	if err != nil {
		return err
	}
	owner := ""
	if ownerRow != nil {
		owner = strings.TrimSpace(rowString(ownerRow, "valeur"))
	}
	if owner == "" {
		owner = tr.T("accueil.titulaire_defaut")
	}
	result.Owner = owner
	result.SeenVersion = seenVersion
	mandates, err := d.welcomeMandates(ctx, c, opts.NowISO, opts.Location, tr)
	if err != nil {
		return err
	}
	result.Mandates = mandates
	rules, err := everyModeRuleOnConn(ctx, c, opts.NowISO)
	if err != nil {
		return err
	}
	result.AutoMandateInForce = core.AutoMandateInForce(rules, d.keyCaller)
	result.NoWakeChannel = opts.NoWakeChannel
	if err := d.welcomeWakeups(ctx, c, opts.NowISO, opts.Location, tr, result); err != nil {
		return err
	}
	styles, err := countWhere(ctx, c, welcomeStylesToValidateSQL)
	if err != nil {
		return err
	}
	result.StylesToValidate = int(styles)
	uncertain, err := uncertainSends(ctx, c, opts.Location)
	if err != nil {
		return err
	}
	result.Uncertain = uncertain
	groups, err := undecidedGroups(ctx, c, opts.NowISO)
	if err != nil {
		return err
	}
	result.GroupsLine = tr.AdviseText(undecidedGroupsLine(groups, tr))
	duplicates, err := duplicateSuggestions(ctx, c)
	if err != nil {
		return err
	}
	result.Duplicates = duplicates
	return nil
}

func (d *DB) welcomeMandates(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator) ([]WelcomeMandate, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le>?) ORDER BY id", nowISO)
	if err != nil {
		return nil, err
	}
	out := make([]WelcomeMandate, 0, len(rows))
	for _, row := range d.heldMandates(rows) {
		mandateID := mustInt(row, "id")
		ruleRows, err := rowMap(ctx, c, `SELECT r.envoi, r.marque, r.canal_type, r.canal_id, r.personne_id, c.titre AS canal, pe.nom AS personne,
            g.slug AS groupe, s.libelle AS sujet FROM regle_mode r LEFT JOIN canal c ON c.id=r.canal_id
            LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN groupe g ON g.id=r.groupe_id
            LEFT JOIN sujet s ON s.id=r.sujet_id WHERE r.mandat_id=? ORDER BY r.id`, mandateID)
		if err != nil {
			return nil, err
		}
		commitmentKey := "accueil.engagement_non"
		if mustInt(row, "engagement") != 0 {
			commitmentKey = "accueil.engagement_oui"
		}
		mandate := WelcomeMandate{
			ID: mandateID, Title: textPtr(row, "titre"), Text: textPtr(row, "texte"),
			Origin: textPtr(row, "origine"), Supervision: textPtr(row, "supervision"),
			Commitment: tr.T(commitmentKey), ExpiresLocal: localPtr(rowString(row, "expire_le"), loc),
			Rules: []string{}, KeyID: intPtr(row, creatorKeyColumn),
		}
		for _, ruleRow := range ruleRows {
			if d.reach != nil {
				nameOutOfReach(ruleRow)
			}
			mandate.Rules = append(mandate.Rules, welcomeRuleLine(ruleRow, tr))
		}
		out = append(out, mandate)
	}
	return out, nil
}

// The id stands for a name the reach hides: without it the mode line would read as a wider one.
func nameOutOfReach(row map[string]any) {
	for column, name := range map[string]string{"canal_id": "canal", "personne_id": "personne"} {
		if id, ok := mapInt(row, column); ok && rowString(row, name) == "" {
			row[name] = fmt.Sprintf("#%d", id)
		}
	}
}

func welcomeRuleLine(row map[string]any, tr *core.Translator) string {
	where := []string{}
	if canal, ok := mapText(row, "canal"); ok && canal != "" {
		where = append(where, tr.T("accueil.ligne.canal", core.StringParam("canal", canal)))
	} else if channelType, ok := mapText(row, "canal_type"); ok && channelType != "" {
		where = append(where, tr.T("accueil.ligne.canal_type", core.StringParam("canal_type", channelType)))
	}
	if person, ok := mapText(row, "personne"); ok && person != "" {
		where = append(where, tr.T("accueil.ligne.personne", core.StringParam("personne", person)))
	} else if group, ok := mapText(row, "groupe"); ok && group != "" {
		where = append(where, tr.T("accueil.ligne.groupe", core.StringParam("groupe", group)))
	}
	if topic, ok := mapText(row, "sujet"); ok && topic != "" {
		where = append(where, tr.T("accueil.ligne.sujet", core.StringParam("sujet", topic)))
	}
	frame := strings.Join(where, " ")
	if frame == "" {
		frame = tr.T("accueil.ligne.partout")
	}
	send := rowString(row, "envoi")
	mark := rowString(row, "marque")
	return fmt.Sprintf("%s : %s, %s", frame, welcomeSendPhrase(tr, send), welcomeMarkPhrase(tr, mark))
}

func welcomeSendPhrase(tr *core.Translator, stored string) string {
	key := "accueil.envoi." + stored
	if text := tr.T(key); text != key {
		return text
	}
	return stored
}

func welcomeMarkPhrase(tr *core.Translator, stored string) string {
	key := "accueil.marque." + stored
	if text := tr.T(key); text != key {
		return text
	}
	return stored
}

// Wake-ups whose messages are all sealed stay hidden.
var welcomeOpenWakeupsSQL = "SELECT * FROM reveil WHERE suite IS NULL AND " +
	unsealedWakeupCondition("reveil")

// Sealed styles stay hidden.
var welcomeStylesToValidateSQL = "SELECT COUNT(*) AS n FROM style_titulaire WHERE statut='propose' AND valide_au IS NULL AND " +
	unsealedStyleCondition("style_titulaire")

// Sealed sends stay hidden.
var welcomeUncertainSendsSQL = "SELECT id, type, le, canal_id, message_id FROM envoi WHERE simule=0 AND http IS NULL AND " +
	"ref_message IS NULL AND " + unsealedSendCondition("envoi") + " ORDER BY id"
