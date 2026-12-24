// The `welcome` data read from the base (ported from `cmd_accueil` of
// `assistant/services_accueil.py`): the owner's name, phase and auto switch, the active
// mandates with their mode lines, the open and failed wake-ups, the to-handle counts, the
// undecided groups, the wake paces, the styles to validate, the uncertain sends, the rules
// of the resuming moment, the key people and the follow rules. Strictly read-only: the
// welcomed version is only read here (the caller computes the `new_since` block from it and
// records the installed version once the full welcome is built).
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

// WelcomeOptions is the reading of `welcome`.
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

// WelcomeMandate is one active mandate as `welcome` shows it.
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

// WelcomeWakeup is one open wake-up as `welcome` shows it.
type WelcomeWakeup struct {
	ID           int64
	Cause        string
	AtLocal      *string
	Acknowledged bool
}

// WelcomeFailedWakeup is one open wake-up whose signal never got through.
type WelcomeFailedWakeup struct {
	ID      int64
	Cause   string
	AtLocal *string
	Show    string
}

// WelcomeToHandle is the `a_traiter` resume of `welcome` (`resume_a_traiter`).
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

// WelcomeKeyPerson is one key person of the full welcome (`_personnes_cles`).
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

// WelcomeResult is every base-read block of `welcome`, in the reference order.
type WelcomeResult struct {
	Owner            string
	SeenVersion      string
	Onboarding       *core.OnboardingBlock
	OnboardingWarn   string
	Phase            *string
	AutoSuspended    bool
	Mandates         []WelcomeMandate
	OpenWakeups      []WelcomeWakeup
	FailedWakeups    []WelcomeFailedWakeup
	NoWakeChannel    bool // `[notification] mode` is none: the open wake-ups are read on demand
	ToHandle         WelcomeToHandle
	Duplicates       int
	GroupsLine       string
	Paces            []PaceLine
	StylesToValidate int
	Uncertain        []UncertainSend
	Rules            []RuleLine
	RulesToSort      int
	KeyPeople        []WelcomeKeyPerson
	KeyPeopleCount   int
	FollowRules      []FollowLine
	// NoFollowRule says the base holds no follow rule at all: `welcome` then offers some (visum#960).
	NoFollowRule    bool
	Learning        core.LearningProactiveBlock
	LearningLastISO string
	Gaps            []core.RecordedGap // the collection gaps of the last days not filled yet (#766)
}

// Welcome reads the base blocks of `welcome`. The role lines, the new-since block, the
// approval line, the search line and the extra local complement stay with the caller, which
// holds the configuration and the installation facts.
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
	return d.reachWelcome(result), nil
}

// welcomeCore reads the owner, settings, mandates, wake-ups, triage counts, groups, paces,
// styles and uncertain sends on one connection.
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
		result.NoWakeChannel = opts.NoWakeChannel
		if err := d.welcomeWakeups(ctx, c, opts.Location, tr, result); err != nil {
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
		result.GroupsLine = undecidedGroupsLine(groups, tr)
		duplicates, err := duplicateSuggestions(ctx, c)
		if err != nil {
			return err
		}
		result.Duplicates = duplicates
		return nil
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

// welcomeMandates is `_mandats`: active mandates with their plain-language mode lines.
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

// nameOutOfReach gives the conversation or the person of a mode line its id when the reach hides its name: without it
// the line would read as a wider one.
func nameOutOfReach(row map[string]any) {
	for column, name := range map[string]string{"canal_id": "canal", "personne_id": "personne"} {
		if id, ok := mapInt(row, column); ok && rowString(row, name) == "" {
			row[name] = fmt.Sprintf("#%d", id)
		}
	}
}

// welcomeRuleLine is `phrase_ligne`: one mode-matrix line in plain language.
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

// welcomeOpenWakeupsSQL reads the open wake-ups of `welcome`, all-sealed message wake-ups
// hidden.
var welcomeOpenWakeupsSQL = "SELECT * FROM reveil WHERE suite IS NULL AND " +
	unsealedWakeupCondition("reveil")

// welcomeStylesToValidateSQL counts the styles to validate, sealed ones hidden.
var welcomeStylesToValidateSQL = "SELECT COUNT(*) AS n FROM style_titulaire WHERE statut='propose' AND valide_au IS NULL AND " +
	unsealedStyleCondition("style_titulaire")

// welcomeUncertainSendsSQL is the welcome uncertain list, sealed sends hidden.
var welcomeUncertainSendsSQL = "SELECT id, type, le, canal_id, message_id FROM envoi WHERE simule=0 AND http IS NULL AND " +
	"ref_message IS NULL AND " + unsealedSendCondition("envoi") + " ORDER BY id"

// welcomeWakeups reads the open wake-ups and the failed ones (`reveils_rates`).
func (d *DB) welcomeWakeups(ctx context.Context, c *sql.Conn, loc *time.Location, tr *core.Translator, result *WelcomeResult) error {
	rows, err := rowMap(ctx, c, welcomeOpenWakeupsSQL+" AND "+d.wakeupView.waiting("reveil")+" ORDER BY id")
	if err != nil {
		return err
	}
	if err := d.showWakeupsOnConn(ctx, c, rows...); err != nil {
		return err
	}
	for _, row := range rows {
		wake := WelcomeWakeup{
			ID: mustInt(row, "id"), Cause: rowString(row, "motif"),
			AtLocal:      localPtr(rowString(row, "le"), loc),
			Acknowledged: textPtr(row, "pris_en_compte_le") != nil,
		}
		result.OpenWakeups = append(result.OpenWakeups, wake)
		detail := ""
		if text := textPtr(row, "detail"); text != nil {
			detail = *text
		}
		if signalFailed(row, result.NoWakeChannel) && textPtr(row, "pris_en_compte_le") == nil && detail != "ombre" {
			result.FailedWakeups = append(result.FailedWakeups, WelcomeFailedWakeup{
				ID: wake.ID, Cause: wake.Cause, AtLocal: wake.AtLocal,
				Show: fmt.Sprintf("`%s wakeup show %d`", tr.Prog, wake.ID),
			})
		}
	}
	return nil
}

// signalFailed says whether a wake-up's signal failed. With no wake channel nothing is ever signalled, so only an
// explicit refusal (notify_ok = 0) is a failure; otherwise a missing notify_ok counts as one, as it always did,
// except on a wake-up held for the next start of a detached wake command: it waits, nothing failed.
func signalFailed(row map[string]any, noWakeChannel bool) bool {
	if row["notify_ok"] == nil && (noWakeChannel || core.WakeHeld(rowString(row, "notify_detail"))) {
		return false
	}
	return mustInt(row, "notify_ok") == 0
}

// uncertainSends is the welcome uncertain list: real sends with no outcome known.
func uncertainSends(ctx context.Context, c *sql.Conn, loc *time.Location) ([]UncertainSend, error) {
	rows, err := rowMap(ctx, c, welcomeUncertainSendsSQL)
	if err != nil {
		return nil, err
	}
	out := make([]UncertainSend, 0, len(rows))
	for _, row := range rows {
		out = append(out, UncertainSend{
			ID: mustInt(row, "id"), Type: rowString(row, "type"),
			AtLocal:   localPtr(rowString(row, "le"), loc),
			ChannelID: intPtr(row, "canal_id"), MessageID: intPtr(row, "message_id"),
		})
	}
	return out, nil
}

// countWhere counts rows of a COUNT(*) query on the connection.
func countWhere(ctx context.Context, c *sql.Conn, query string) (int64, error) {
	var n int64
	if err := c.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return 0, fmt.Errorf("count rows: %w", err)
	}
	return n, nil
}

// welcomeToHandle is `resume_a_traiter` over the shared list.
func welcomeToHandle(pairs []TriagePair) WelcomeToHandle {
	out := WelcomeToHandle{}
	for _, pair := range pairs {
		switch pair.State.State {
		case core.StateToHandle, core.StateToValidate:
			out.Total++
			switch pair.Message.Urgency {
			case "immediate":
				out.Immediate++
			case "point":
				out.Point++
			case "aucune": //nolint:misspell // stored urgency value, shared with Python
				out.None++
			}
		case core.StateToConfirm:
			out.ToConfirm++
		case core.StateToRead:
			out.ToRead++
		case core.StateInformational:
			out.Informational++
		case core.StateHandledByOwner, core.StateHandledAuto:
			out.Handled++
		}
	}
	return out
}

// welcomeRulesAndPeople reads the resuming rules, their to-sort count, and the key people.
func (d *DB) welcomeRulesAndPeople(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) error {
	var loaded []loadedRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		loaded, err = loadRulesOnConn(ctx, c)
		return err
	})
	if err != nil {
		return fmt.Errorf("read the welcome rules: %w", err)
	}
	shown := core.WelcomeRules(storedRulesOf(loaded), opts.NowISO)
	byID := loadedRulesByID(loaded)
	entries := make([]loadedRule, 0, len(shown))
	for _, rule := range shown {
		if entry, ok := byID[rule.ID]; ok {
			entries = append(entries, entry)
		}
	}
	lines := ruleLinesOf(entries, loaded, opts.Location, tr)
	result.Rules = lines
	for _, line := range lines {
		if line.ToSort {
			result.RulesToSort++
		}
	}
	people, count, err := d.keyPeople(ctx, opts, tr)
	if err != nil {
		return err
	}
	result.KeyPeople = people
	result.KeyPeopleCount = count
	return nil
}

// keyPeople is `_personnes_cles`: the people with open cases, replies to give, or a recent
// interaction (full list, or only its count in the short welcome).
func (d *DB) keyPeople(ctx context.Context, opts WelcomeOptions, tr *core.Translator) ([]WelcomeKeyPerson, int, error) {
	now, err := core.ParseUTC(opts.NowISO)
	if err != nil {
		return nil, 0, err
	}
	since := core.ToUTCISO(now.AddDate(0, 0, -14))
	var rows []map[string]any
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rows, err = rowMap(ctx, c, `SELECT * FROM v_index WHERE nom IS NOT NULL AND (dossiers_ouverts>0 OR a_repondre>0
        OR derniere_interaction>=?) AND personne_id NOT IN (SELECT id FROM personne WHERE est_titulaire=1 OR scelle_le IS NOT NULL) ORDER BY dossiers_ouverts DESC, a_repondre DESC,
        derniere_interaction DESC LIMIT ?`, since, 15)
		return err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read the key people: %w", err)
	}
	out := make([]WelcomeKeyPerson, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, mustInt(row, "personne_id"))
	}
	history := map[int64]map[string]string{}
	if !opts.Short {
		history, err = d.PersonHistoryMarkers(ctx, ids, []string{"fonction", "organisation"}) //nolint:misspell // stored fact attributes, shared with Python
		if err != nil {
			return nil, 0, err
		}
	}
	hidden := map[int64]bool{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		hidden, err = d.hiddenTrustOnConn(ctx, c)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	for _, row := range rows {
		trust := rowString(row, "confiance")
		if trust == "" && !hidden[mustInt(row, "personne_id")] {
			trust = "a_qualifier" //nolint:misspell // stored trust level, shared with Python
		}
		person := WelcomeKeyPerson{
			Name: textPtr(row, "nom"), Slug: textPtr(row, "slug"),
			Function: textPtr(row, "fonction"), Organization: textPtr(row, "organisation"),
			Trust: trust, OpenCases: mustInt(row, "dossiers_ouverts"), ToReply: mustInt(row, "a_repondre"),
			LastInteraction: localPtr(rowString(row, "derniere_interaction"), opts.Location),
		}
		if !opts.Short {
			if markers, ok := history[mustInt(row, "personne_id")]; ok {
				person.History = markers
			}
		}
		out = append(out, person)
	}
	return out, len(rows), nil
}

// welcomeLearning is `ligne_apprentissage`: the proactive learning block.
func (d *DB) welcomeLearning(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) (core.LearningProactiveBlock, error) {
	signals, err := d.LearningSignals(ctx, LearningSignalOptions{
		NowISO: opts.NowISO, WindowDays: opts.LearningWindow, Limit: opts.LearningLimit,
		DefaultWindowDays: opts.LearningWindowDays, DefaultCap: opts.LearningCap,
		IntervalDays: opts.LearningIntervalDays, EmbeddingModel: opts.EmbeddingModel,
		Location: opts.Location, Translator: tr,
	})
	if err != nil {
		return core.LearningProactiveBlock{}, err
	}
	lastISO, err := d.learningLastMaintenance(ctx)
	if err != nil {
		return core.LearningProactiveBlock{}, err
	}
	result.LearningLastISO = lastISO
	interval := signals.IntervalDays
	selection := core.LearningSelection{
		Active:    make([]core.LearningSignal, signals.ActiveTotal),
		Masked:    make([]core.LearningSignal, signals.MaskedTotal),
		Selection: signals.Signals,
		ByFamily:  signals.ByFamily,
	}
	block := core.LearningProactiveBlockFor(selection, lastISO, signals.LastMaintenanceLocal, opts.NowISO, interval, tr)
	if opts.Short {
		block.Signals = nil
	}
	return block, nil
}

// learningLastMaintenance reads the last learning maintenance cursor, "" when never done.
func (d *DB) learningLastMaintenance(ctx context.Context) (string, error) {
	var value string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT valeur FROM curseur WHERE systeme='apprentissage' AND compte_id=0 AND cle='"+"dernier_entre"+"tien'")
		if err != nil {
			return err
		}
		if row != nil {
			value = rowString(row, "valeur")
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read the last learning maintenance: %w", err)
	}
	return value, nil
}
