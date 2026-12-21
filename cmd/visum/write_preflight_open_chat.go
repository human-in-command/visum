// New-chat and new-group preparation for `preflight open --action message --recipient …` without `--channel` or
// `--message` (ported from `preparer_ouverture`, `preparer_groupe`, `resoudre_compte_personne`,
// `resoudre_compte_groupe`, `chat_de_personne` and `_comptes_chat` of `assistant/services_chat.py`).
// Makes zero network calls and plans completely before creating any pseudo channel, so a call that must hand over
// to Python leaves SQLite untouched.
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// chatConnectorMeta describes the static chat capabilities of a provider without instantiating or touching the network.
type chatConnectorMeta struct {
	chats          bool
	prefix         string
	canCreateGroup bool
	label          string
}

func chatMetaFor(provider string) (chatConnectorMeta, bool) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case demo.Name:
		return chatConnectorMeta{chats: true, canCreateGroup: true, label: "demo"}, true
	case "m365":
		return chatConnectorMeta{chats: true, canCreateGroup: true, label: "Graph"}, true
	case "gmail":
		return chatConnectorMeta{chats: false, label: "Gmail"}, true
	case imap.Name:
		return chatConnectorMeta{chats: false, label: "IMAP/SMTP"}, true
	case gmessages.Name:
		return chatConnectorMeta{chats: true, prefix: "gm", label: "Google Messages"}, true
	case smsgateway.Name:
		return chatConnectorMeta{chats: true, prefix: "sms", label: "SMS gateway"}, true
	case whatsapp.Name:
		return chatConnectorMeta{chats: true, prefix: "wa", label: "WhatsApp (GOWA)"}, true
	default:
		return chatConnectorMeta{}, false
	}
}

type chatAccountEntry struct {
	slug      string
	provider  string
	accountID *int64
	spaceID   *int64
	meta      chatConnectorMeta
}

type newChatPlan struct {
	isGroup     bool
	account     chatAccountEntry
	person      *store.PreflightPersonRow
	groupPeople []store.PreflightPersonRow
	existingID  int64
	discarded   []int64
	pairTarget  core.ChatTarget
	groupTarget core.GroupTargets
	knownGroups []core.KnownGroupRef
	title       string
}

// defaultChatSystem mirrors `registre.systeme()` from the active configuration.
func defaultChatSystem(conf *core.INIFile) string {
	if conf == nil {
		return "m365"
	}
	if active := strings.ToLower(strings.TrimSpace(firstCSV(conf.Opt("connecteurs", "actifs")))); active != "" { //nolint:misspell // INI section/key shared with Python
		return active
	}
	if module := strings.ToLower(strings.TrimSpace(conf.Opt("connecteur", "module"))); module != "" { //nolint:misspell // INI section/key shared with Python
		return module
	}
	return "m365"
}

func loadChatAccounts(ctx context.Context, native nativeRead) ([]chatAccountEntry, []core.Compte, string, bool, error) {
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return nil, nil, "", false, nil //nolint:nilerr // unreadable config delegates cleanly to Python
	}
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true)
	var entries []chatAccountEntry
	for _, acc := range active {
		meta, known := chatMetaFor(acc.Provider)
		if !known {
			return nil, nil, "", false, nil
		}
		if !meta.chats {
			continue
		}
		aid, eid, _, err := native.db.AccountBySlug(ctx, acc.Slug)
		if err != nil {
			return nil, nil, "", false, err
		}
		entries = append(entries, chatAccountEntry{
			slug: acc.Slug, provider: acc.Provider, accountID: aid, spaceID: eid, meta: meta,
		})
	}
	defSys := defaultChatSystem(native.conf)
	if len(entries) == 0 {
		meta, known := chatMetaFor(defSys)
		if !known {
			return nil, nil, "", false, nil
		}
		aid, eid, err := native.db.ActiveAccountForSystem(ctx, spaces.Accounts, bySlug, defSys)
		if err != nil {
			return nil, nil, "", false, err
		}
		entries = append(entries, chatAccountEntry{
			slug: defSys, provider: defSys, accountID: aid, spaceID: eid, meta: meta,
		})
	}
	return entries, spaces.Accounts, defSys, true, nil
}

func normalizeAccountRequest(accounts []core.Compte, requested string) string {
	dem := strings.TrimSpace(requested)
	if dem == "" {
		return ""
	}
	low := strings.ToLower(dem)
	for _, acc := range accounts {
		if strings.ToLower(acc.Slug) == low || strings.ToLower(acc.Identity) == low {
			return acc.Slug
		}
	}
	return dem
}

func targetForConnector(idents []core.PersonIdentity, meta chatConnectorMeta, countryCode string, tr *core.Translator) core.ChatTarget {
	if meta.prefix != "" {
		return core.ResolveMessagingTarget(idents, meta.prefix, countryCode, tr)
	}
	return core.ResolveChatTarget(idents, tr)
}

// loadChatAccountsStrict resolves active chat accounts as `_comptes_chat` does, skipping active accounts whose
// provider is unknown or locked and failing with `config_invalide` when configuration is unreadable or the default
// system is unknown.
func loadChatAccountsStrict(ctx context.Context, native nativeRead) ([]chatAccountEntry, []core.Compte, string, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return nil, nil, "", err
	}
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return nil, nil, "", &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true)
	var entries []chatAccountEntry
	for _, acc := range active {
		if trial == "1" && acc.Provider != demo.Name {
			continue
		}
		meta, known := chatMetaFor(acc.Provider)
		if !known || !meta.chats {
			continue
		}
		aid, eid, _, err := native.db.AccountBySlug(ctx, acc.Slug)
		if err != nil {
			return nil, nil, "", err
		}
		entries = append(entries, chatAccountEntry{
			slug: acc.Slug, provider: acc.Provider, accountID: aid, spaceID: eid, meta: meta,
		})
	}
	defSys := defaultChatSystem(native.conf)
	if trial == "1" {
		defSys = demo.Name
	}
	if len(entries) == 0 {
		meta, known := chatMetaFor(defSys)
		if !known {
			return nil, nil, "", &core.AppError{
				Code: core.CodeConfigInvalid,
				Reason: native.rt.tr.T("msg.registre.unknown_connector",
					core.StringParam("connector", defSys),
					core.StringParam("known", strings.Join(core.BuiltInConnectors, ", "))),
			}
		}
		aid, eid, err := native.db.ActiveAccountForSystem(ctx, spaces.Accounts, bySlug, defSys)
		if err != nil {
			return nil, nil, "", err
		}
		entries = append(entries, chatAccountEntry{
			slug: defSys, provider: defSys, accountID: aid, spaceID: eid, meta: meta,
		})
	}
	return entries, spaces.Accounts, defSys, nil
}

func planNewChat(ctx context.Context, native nativeRead, v *leafValues) (newChatPlan, error) {
	tr := native.rt.tr
	entries, allAccounts, defSys, err := loadChatAccountsStrict(ctx, native)
	if err != nil {
		return newChatPlan{}, err
	}
	var dest []string
	for _, raw := range v.all("destinataire") { //nolint:misspell // internal dest name
		if strings.TrimSpace(raw) != "" {
			dest = append(dest, raw)
		}
	}
	people, err := resolveChatRecipients(ctx, native.db, dest, tr)
	if err != nil {
		return newChatPlan{}, err
	}
	title := v.text("titre_discussion") //nolint:misspell // internal dest name
	requestedAcc := normalizeAccountRequest(allAccounts, v.text("compte"))
	if len(people) >= 2 {
		return planNewGroupChat(ctx, native, entries, defSys, requestedAcc, people, title)
	}
	if title != "" {
		return newChatPlan{}, &core.AppError{Reason: tr.T("msg.services_chat.title_only_for_group")}
	}
	if len(dest) != 1 {
		return newChatPlan{}, &core.AppError{Reason: tr.T("msg.services_chat.first_message_recipients")}
	}
	person, err := native.db.ResolvePersonExact(ctx, dest[0], tr)
	if err != nil {
		return newChatPlan{}, err
	}
	return planNewPairChat(ctx, native, entries, defSys, requestedAcc, *person)
}

func resolveChatRecipients(ctx context.Context, db *store.DB, refs []string, tr *core.Translator) ([]store.PreflightPersonRow, error) {
	var out []store.PreflightPersonRow
	seen := map[int64]bool{}
	for _, ref := range refs {
		pe, err := db.ResolvePersonExact(ctx, ref, tr)
		if err != nil {
			return nil, err
		}
		if !seen[pe.ID] && !pe.IsOwner {
			seen[pe.ID] = true
			out = append(out, *pe)
		}
	}
	return out, nil
}

func defaultEntryFor(entries []chatAccountEntry, defSys string) chatAccountEntry {
	for _, e := range entries {
		if e.provider == defSys {
			return e
		}
	}
	return entries[0]
}

type pairChatChoice struct {
	account     chatAccountEntry
	existingID  int64
	discarded   []int64
	idents      []core.PersonIdentity
	countryCode string
}

func resolvePairChatChoice(ctx context.Context, native nativeRead, entries []chatAccountEntry, defSys, requestedAcc string,
	person store.PreflightPersonRow) (pairChatChoice, error) {
	tr := native.rt.tr
	countryCode := ""
	if native.conf != nil {
		countryCode = native.conf.Opt("general", "default_country_code")
	}
	owners, err := native.db.OwnerPersonIDs(ctx)
	if err != nil {
		return pairChatChoice{}, err
	}
	idents, err := native.db.PersonIdentitiesOf(ctx, person.ID)
	if err != nil {
		return pairChatChoice{}, err
	}
	reaches := func(e chatAccountEntry) (bool, error) {
		chats, err := native.db.KnownPairChats(ctx, person.ID, e.provider, e.accountID)
		if err != nil {
			return false, err
		}
		if chosen, _ := core.ChooseExistingChat(chats, person.ID, owners); chosen != 0 {
			return true, nil
		}
		return targetForConnector(idents, e.meta, countryCode, tr).Refusal == "", nil
	}
	def := defaultEntryFor(entries, defSys)
	defReach := ""
	if ok, err := reaches(def); err != nil {
		return pairChatChoice{}, err
	} else if ok {
		defReach = def.slug
	}
	var otherReach []string
	bySlug := map[string]chatAccountEntry{}
	for _, e := range entries {
		bySlug[e.slug] = e
		if e.slug == def.slug {
			continue
		}
		if ok, err := reaches(e); err != nil {
			return pairChatChoice{}, err
		} else if ok {
			otherReach = append(otherReach, e.slug)
		}
	}
	chosenSlug, accRefusal := core.ChooseChatAccount(requestedAcc, defReach, otherReach, tr)
	if accRefusal != "" {
		return pairChatChoice{}, core.NewRefusals(core.Refusal{
			Code: core.CodeCannotCreateChat, Reason: fmt.Sprintf("%s : %s", person.Name, accRefusal),
			Rule: tr.T("msg.services_chat.rule_pair_chat"),
		})
	}
	account := def
	if chosenSlug != "" {
		account = bySlug[chosenSlug]
	}
	chats, err := native.db.KnownPairChats(ctx, person.ID, account.provider, account.accountID)
	if err != nil {
		return pairChatChoice{}, err
	}
	chosenID, discarded := core.ChooseExistingChat(chats, person.ID, owners)
	return pairChatChoice{
		account: account, existingID: chosenID, discarded: discarded, idents: idents, countryCode: countryCode,
	}, nil
}

func planNewPairChat(ctx context.Context, native nativeRead, entries []chatAccountEntry, defSys, requestedAcc string,
	person store.PreflightPersonRow) (newChatPlan, error) {
	tr := native.rt.tr
	choice, err := resolvePairChatChoice(ctx, native, entries, defSys, requestedAcc, person)
	if err != nil {
		return newChatPlan{}, err
	}
	plan := newChatPlan{
		account: choice.account, person: &person, existingID: choice.existingID, discarded: choice.discarded,
	}
	if choice.existingID == 0 {
		plan.pairTarget = targetForConnector(choice.idents, choice.account.meta, choice.countryCode, tr)
		if plan.pairTarget.Refusal != "" {
			return newChatPlan{}, core.NewRefusals(core.Refusal{
				Code: core.CodeCannotCreateChat, Reason: fmt.Sprintf("%s : %s", person.Name, plan.pairTarget.Refusal),
				Rule: tr.T("msg.services_chat.rule_pair_chat"),
			})
		}
	}
	return plan, nil
}

func resolveGroupChatAccount(entries []chatAccountEntry, defSys, requestedAcc string, tr *core.Translator) (chatAccountEntry, error) {
	var account chatAccountEntry
	if requestedAcc != "" {
		found := false
		for _, e := range entries {
			if e.slug == requestedAcc {
				account, found = e, true
				break
			}
		}
		if !found {
			return chatAccountEntry{}, core.NewRefusals(core.Refusal{
				Code:   core.CodeCannotCreateChat,
				Reason: tr.T("msg.chat.account_cannot_reach", core.StringParam("compte", requestedAcc)), //nolint:misspell // catalogue param shared with Python
				Rule:   tr.T("msg.services_chat.rule_group"),
			})
		}
	} else {
		account = defaultEntryFor(entries, defSys)
	}
	if !account.meta.canCreateGroup {
		label := account.meta.label
		if label == "" {
			label = account.provider
		}
		return chatAccountEntry{}, core.NewRefusals(core.Refusal{
			Code:   core.CodeCannotCreateChat,
			Reason: tr.T("msg.chat.no_group_here", core.StringParam("connecteur", label)), //nolint:misspell // catalogue param shared with Python
			Rule:   tr.T("msg.services_chat.rule_group"),
		})
	}
	return account, nil
}

func resolveGroupChatTargets(ctx context.Context, db *store.DB, people []store.PreflightPersonRow,
	tr *core.Translator) (core.GroupTargets, []int64, error) {
	targets, err := groupTargetsOf(ctx, db, people, tr)
	if err != nil {
		return core.GroupTargets{}, nil, err
	}
	if len(targets.Refusals) > 0 {
		return core.GroupTargets{}, nil, core.NewRefusals(core.NewChatRefusals(targets.Refusals, tr.T("msg.services_chat.rule_group"), tr)...)
	}
	pids := make([]int64, len(people))
	for i, pe := range people {
		pids[i] = pe.ID
	}
	return targets, pids, nil
}

// groupTargetsOf is who a new group would be opened with (`cibles_groupe`), its refusals kept, not raised.
func groupTargetsOf(ctx context.Context, db *store.DB, people []store.PreflightPersonRow,
	tr *core.Translator) (core.GroupTargets, error) {
	inputs := make([]core.PersonIdentities, len(people))
	for i, pe := range people {
		idents, err := db.PersonIdentitiesOf(ctx, pe.ID)
		if err != nil {
			return core.GroupTargets{}, err
		}
		inputs[i] = core.PersonIdentities{PersonID: pe.ID, Name: pe.Name, Identities: idents}
	}
	return core.ResolveGroupTargets(inputs, tr), nil
}

func planNewGroupChat(ctx context.Context, native nativeRead, entries []chatAccountEntry, defSys, requestedAcc string,
	people []store.PreflightPersonRow, title string) (newChatPlan, error) {
	tr := native.rt.tr
	account, err := resolveGroupChatAccount(entries, defSys, requestedAcc, tr)
	if err != nil {
		return newChatPlan{}, err
	}
	targets, pids, err := resolveGroupChatTargets(ctx, native.db, people, tr)
	if err != nil {
		return newChatPlan{}, err
	}
	knownGroups, err := native.db.KnownGroupChats(ctx, pids, account.provider)
	if err != nil {
		return newChatPlan{}, err
	}
	return newChatPlan{
		isGroup: true, account: account, groupPeople: people,
		groupTarget: targets, knownGroups: knownGroups, title: strings.TrimSpace(title),
	}, nil
}

// materializeNewChat creates the pseudo channel (if needed) and returns the channel, rendered `nouveau_chat` block,
// and warnings. Called only after Go has committed to answering natively (never before a potential Python hand-over).
func materializeNewChat(ctx context.Context, native nativeRead, plan newChatPlan) (*store.PreflightChannelFull, core.Value, []string, error) {
	tr := native.rt.tr
	var warnings []string
	if plan.isGroup {
		warnings = append(warnings, plan.groupTarget.Warnings...)
		if len(plan.knownGroups) > 0 {
			ids := make([]string, len(plan.knownGroups))
			for i, g := range plan.knownGroups {
				ids[i] = "#" + strconv.FormatInt(g.ChannelID, 10)
			}
			warnings = append(warnings, tr.T("msg.services_chat.group_same_members_known",
				core.StringParam("ids", strings.Join(ids, ", "))))
		}
		ch, err := native.db.EnsurePseudoGroupChannel(ctx, plan.groupPeople, plan.account.provider,
			plan.account.accountID, plan.account.spaceID, tr)
		if err != nil {
			return nil, core.Value{}, nil, err
		}
		createdRef, err := native.db.CreatedGroupChatRef(ctx, ch.ID, ch.System)
		if err != nil {
			return nil, core.Value{}, nil, err
		}
		cid := ch.ID
		render := core.NewChatGroupRender(&cid, plan.title, plan.groupTarget, plan.knownGroups, createdRef, tr)
		return ch, render, warnings, nil
	}
	if plan.existingID != 0 {
		ch, err := native.db.PreflightChannelFullOf(ctx, plan.existingID)
		if err != nil {
			return nil, core.Value{}, nil, err
		}
		warnings = append(warnings, tr.T("msg.services_chat.pair_chat_known_with",
			core.StringParam("nom", plan.person.Name), core.IntParam("canal", ch.ID))) //nolint:misspell // catalogue params shared with Python
		cid := ch.ID
		render := core.NewChatPairRender(plan.person.Name, true, &cid, plan.discarded, nil, tr)
		return ch, render, warnings, nil
	}
	ch, err := native.db.EnsurePseudoPairChannel(ctx, *plan.person, plan.account.provider,
		plan.account.accountID, plan.account.spaceID, tr)
	if err != nil {
		return nil, core.Value{}, nil, err
	}
	if plan.pairTarget.Warning != "" {
		warnings = append(warnings, plan.pairTarget.Warning)
	}
	cid := ch.ID
	render := core.NewChatPairRender(plan.person.Name, false, &cid, nil, &plan.pairTarget, tr)
	return ch, render, warnings, nil
}
