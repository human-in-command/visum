// `visum state` reads the vault's connector rights with no network call and never a secret value.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

const auditSinceFloor = "2026-10-16T11:35:00Z"

type nativeRead struct {
	rt   runtimeConfig
	db   *store.DB
	conf *core.INIFile
	now  time.Time
	// The gate's warnings (an approval cited outside the owner's thread) must reach the answer: they open its warnings.
	gateWarnings *warnSink
	// clientKey is nil when the gate asked for no client key.
	clientKey *store.ClientKeyRecord
}

// The client-key gate of protected mode runs right after the database opens, before any user data is read.
func openNativeRead(prog0, internal string, argv []string, globals globalOpts, wantJSON bool,
	stdout, stderr io.Writer) (nativeRead, int, bool) {
	rt, code, ok := loadRuntime(prog0, internal, argv, wantJSON, stdout, stderr)
	if !ok {
		return nativeRead{}, code, false
	}
	native, err := openNativeOn(rt, internal, argv, globals, store.OpenDepot)
	if err != nil {
		sayConfWarnings(internal, confWarningsAfterGate(rt.confWarnings, err), stderr)
		return nativeRead{}, writeFailure(internal, nativeFailure(err), time.Now(), rt.loc, rt.tr, wantJSON,
			stdout, stderr), false
	}
	advised := make([]string, len(native.rt.confWarnings))
	for i, warning := range native.rt.confWarnings {
		advised[i] = native.rt.tr.AdviseText(warning)
	}
	sayConfWarnings(internal, advised, stderr)
	return native, 0, true
}

// A watch calls this before each round, so values set meanwhile apply.
func effectiveConf(ctx context.Context, db *store.DB, rt runtimeConfig) (*core.INIFile, error) {
	confFile := rt.conf
	isTrial, _, err := db.Setting(ctx, "demo")
	if err != nil {
		return nil, err
	}
	if isTrial == "1" {
		confFile = core.DemoINI(rt.lang, rt.conf.Opt("general", core.KeyTimezone))
	}
	rows, err := db.SettingRows(ctx, core.SettingPrefix)
	if err != nil {
		return nil, err
	}
	if set := core.SettingsFromKeys(rows); len(set) > 0 {
		return core.ApplySettings(confFile, set), nil
	}
	return confFile, nil
}

func failUsage(native nativeRead, internal, reason string, wantJSON bool, stdout, stderr io.Writer) int {
	return writeFailure(internal, &core.AppError{Code: "usage", Reason: reason},
		native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
}

func localTextValue(raw *string, loc *time.Location) core.Value {
	if raw == nil {
		return core.NullValue()
	}
	at, err := core.ParseUTC(*raw)
	if err != nil {
		return core.NullValue()
	}
	return core.StringValue(core.LocalISO(at, loc))
}

func nullableTextValue(raw *string) core.Value {
	if raw == nil {
		return core.NullValue()
	}
	return core.StringValue(*raw)
}

func storedState(raw *string) *string {
	if raw == nil {
		return nil
	}
	word := core.StateWord(*raw)
	return &word
}

func int64ListValue(ids []int64) core.Value {
	items := make([]core.Value, len(ids))
	for i, id := range ids {
		items[i] = core.IntValue(id)
	}
	return core.ListValue(items)
}

// "" when the configuration names no connector: none is ever invented.
func activeSystemOf(conf *core.INIFile) string {
	if spaces, err := core.ReadSpaces(conf); err == nil && len(spaces.Accounts) > 0 {
		return spaces.Accounts[0].Provider
	}
	return strings.TrimSpace(conf.Opt(core.SectionConnector, "module"))
}

func activeAccountSlugs(conf *core.INIFile, system string) []string {
	spaces, err := core.ReadSpaces(conf)
	if err != nil {
		return nil
	}
	bySlug := map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	slugs := []string{}
	for _, account := range core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true) {
		if account.Provider == system {
			slugs = append(slugs, account.Slug)
		}
	}
	return slugs
}

func notesRefs(conf *core.INIFile) []string {
	refs := []string{}
	for _, ref := range strings.Split(conf.Opt(core.CollectSection, core.KeyNotesChats), ",") {
		if ref = strings.TrimSpace(ref); ref != "" {
			refs = append(refs, ref)
		}
	}
	return refs
}

func formatOctets(n int64, tr *core.Translator) string {
	if n < 1024 {
		return tr.T("msg.services_etat.bytes", core.StringParam("n", fmt.Sprintf("%d", n)))
	}
	if n < 1024*1024 {
		return tr.T("msg.services_etat.kilobytes", core.StringParam("n", fmt.Sprintf("%.1f", float64(n)/1024)))
	}
	return tr.T("msg.services_etat.megabytes", core.StringParam("n", fmt.Sprintf("%.1f", float64(n)/(1024*1024))))
}

// An unreadable write journal reads as no line rather than failing the command.
func writesLogLines(native nativeRead) []string {
	data, err := os.ReadFile(journalPathFor(native))
	if err != nil {
		return []string{}
	}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return []string{}
	}
	return strings.Split(text, "\n")
}

// Draft lines are not sends, and unreadable lines are skipped rather than failing the audit.
func compareJournal(lines []string, sends int64, since string) (journal int64, coherent bool) {
	sinceAt, err := core.ParseUTC(since)
	if err != nil {
		return 0, sends == 0
	}
	for _, line := range lines {
		if at, ok := journalSendInstant(line); ok && !at.Before(sinceAt) {
			journal++
		}
	}
	return journal, journal == sends
}

func journalSendInstant(line string) (time.Time, bool) {
	fields := strings.Split(line, "\t")
	if len(fields) > 1 && fields[1] == "mail-brouillon" { //nolint:misspell // stored journal type, shared with Python
		return time.Time{}, false
	}
	at, err := core.ParseUTC(strings.ReplaceAll(strings.TrimSpace(fields[0]), " ", "T"))
	return at, err == nil
}

func runState(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	parsed := parseLeaf(argv[req.index+1:], before, leafSpec{})
	if parsed.help {
		return writeHelp(argv, "state", stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer("state"),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer("state"), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if unrecognized := append(append([]string{}, parsed.unknown...), parsed.positionals...); len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, "etat", argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	fail := func(reason string) int {
		return failUsage(native, "etat", reason, wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	tr := native.rt.tr
	nowISO := core.ToUTCISO(native.now)
	if err := seeWakeups(context.Background(), native, parsed.globals); err != nil {
		return writeAppFailure(native, "etat", err, wantJSON, stdout, stderr)
	}
	snap, err := native.db.StateSnapshot(ctx, nowISO)
	if err != nil {
		return fail(err.Error())
	}
	if snap.CollectMode, err = demoCollectMode(ctx, native.db, snap.CollectMode); err != nil {
		return fail(err.Error())
	}
	systeme := activeSystemOf(native.conf)
	accountID, err := native.db.ActiveAccountID(ctx, activeAccountSlugs(native.conf, systeme))
	if err != nil {
		return fail(err.Error())
	}
	notes, err := native.db.NotesChatStates(ctx, systeme, accountID, notesRefs(native.conf))
	if err != nil {
		return fail(err.Error())
	}
	reactive, err := native.db.ReactiveChannels(ctx, nowISO)
	if err != nil {
		return fail(err.Error())
	}
	warnings := append([]string{}, native.rt.confWarnings...)
	rights, unreadable := native.db.ConnectorRights(ctx, systeme, native.now, tr, native.rt.loc)
	if unreadable && rights.Err != nil {
		warnings = append(warnings, *rights.Err)
	}
	safety, err := readAutoSendSafetyState(ctx, native.db, native.conf, native.now)
	if err != nil {
		return fail(err.Error())
	}
	data, moreWarnings, err := stateData(native, snap, notes, reactive, rights, safety)
	if err != nil {
		return fail(err.Error())
	}
	warnings = append(warnings, moreWarnings...)
	data = withLevelsBlock(data, native, &warnings)
	data = withHealthBlock(data, native, &warnings)
	data = withTrustPosture(data, native, safety, &warnings)
	translated := core.Translate(data, tr)
	return writeSuccess("etat", translated, withGateWarnings(native, warnings), native.now, native.rt.loc, tr, native.rt.lang,
		wantJSON, stdout, stderr)
}

type autoSendSafetyState struct {
	caps             core.AutoSendCaps
	capStatus        core.AutoSendCapStatus
	blockAttachments bool
	accessMode       string
	key              *store.CallerKeyLimits // nil without a calling key (#797)
}

func readAutoSendSafetyState(ctx context.Context, db *store.DB, conf *core.INIFile, now time.Time) (autoSendSafetyState, error) {
	caps, capStatus, err := db.AutoSendCapSnapshot(ctx, now)
	if err != nil {
		return autoSendSafetyState{}, err
	}
	raw, found, err := db.Setting(ctx, core.SettingKey(core.SettingAutoBlockAttachments, ""))
	if err != nil {
		return autoSendSafetyState{}, err
	}
	modeRaw, modeFound, err := db.Setting(ctx, core.SettingKey(core.SettingAccessMode, ""))
	if err != nil {
		return autoSendSafetyState{}, err
	}
	limits, err := db.CallerKeyLimits(ctx, now)
	if err != nil {
		return autoSendSafetyState{}, err
	}
	return autoSendSafetyState{
		key:              limits,
		caps:             caps,
		capStatus:        capStatus,
		blockAttachments: core.ParseAutoBlockAttachmentsValue(raw, found),
		accessMode:       core.EffectiveAccessMode(conf, modeRaw, modeFound),
	}, nil
}

func stateData(native nativeRead, snap store.StateSnapshot, notes []store.StateNotesChat,
	reactive []store.StateReactiveChannel, rights store.ConnectorRights,
	safety autoSendSafetyState) (core.Value, []string, error) {
	ctx := context.Background()
	loc := native.rt.loc
	audit, auditWarning, err := stateAudit(ctx, native)
	if err != nil {
		return core.Value{}, nil, err
	}
	base, warnings := stateBase(native, snap.DBPath)
	if auditWarning != "" {
		warnings = append(warnings, auditWarning)
	}
	marking, err := native.db.MarkingStatus(ctx)
	if err != nil {
		return core.Value{}, nil, err
	}
	fields := []core.Field{
		{Key: "version_installee", Value: core.StringValue(core.NormalizeVersion(version))},
		{Key: "version_vue", Value: stateSeenVersion(snap.SeenVersion)},
		{Key: "audit_ecritures", Value: audit},
		{Key: "derniere_passe", Value: statePassValue(snap.LastPass, loc)},
		{Key: "echecs_recents", Value: stateFailuresValue(snap.RecentFailures, loc)},
		{Key: "echecs_consecutifs", Value: core.IntValue(int64(snap.ConsecutiveFailures))},
		{Key: "mode_collecte", Value: nullableTextValue(snap.CollectMode)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "auto_suspendu", Value: core.BoolValue(snap.AutoSuspended)},
	}
	fields = append(fields, callerKeyFields(safety.key, loc)...)
	fields = appendStateSafetyFields(fields, safety, loc)
	fields = append(fields,
		core.Field{Key: "marking", Value: core.MarkingStatusValue(marking)},
		core.Field{Key: "phase", Value: nullableTextValue(snap.Phase)},
		core.Field{Key: "mandats_actifs", Value: stateMandatesValue(snap.ActiveMandates, loc)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "reveils_ouverts", Value: stateWakeupsValue(snap.OpenWakeups, loc)},
		core.Field{Key: "chats_notes", Value: stateNotesValue(notes, loc)},
		core.Field{Key: "canaux_reactifs", Value: stateReactiveValue(reactive, loc)},
		core.Field{Key: "reveils_titulaire_ouverts", Value: int64ListValue(snap.OwnerOpenWakeupIDs)},
		core.Field{Key: "droits", Value: stateRightsValue(rights, loc)},
		core.Field{Key: "base", Value: base},
	)
	return core.ObjectValue(core.NewOrderedObject(fields...)), warnings, nil
}

func appendStateSafetyFields(fields []core.Field, safety autoSendSafetyState, loc *time.Location) []core.Field {
	if safety.caps.Active() {
		fields = append(fields, core.Field{Key: "auto_send_caps", Value: core.AutoSendCapsValue(safety.caps, safety.capStatus, loc)})
	}
	if safety.blockAttachments {
		fields = append(fields, core.Field{Key: core.SettingAutoBlockAttachments, Value: core.BoolValue(true)})
	}
	if safety.accessMode == core.AccessModeProtected {
		fields = append(fields, core.Field{Key: core.SettingAccessMode, Value: core.StringValue(core.AccessModeProtected)})
	}
	return fields
}

func stateAudit(ctx context.Context, native nativeRead) (core.Value, string, error) {
	since := core.ToUTCISO(native.now.Add(-24 * time.Hour))
	if since < auditSinceFloor {
		since = auditSinceFloor
	}
	journal, sends, err := writeAudit(ctx, native, since)
	if err != nil {
		return core.Value{}, "", err
	}
	coherent := journal == sends
	warning := ""
	if !coherent {
		warning = native.rt.tr.T("msg.services_etat.write_audit",
			core.IntParam("lignes", journal), core.IntParam("envois", sends),
			core.StringParam("ecart", fmt.Sprintf("%+d", journal-sends)))
	}
	obj := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "depuis", Value: core.StringValue(since)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "lignes_journal", Value: core.IntValue(journal)},
		core.Field{Key: "envois_en_base", Value: core.IntValue(sends)},
		core.Field{Key: "ecart", Value: core.IntValue(journal - sends)},
		core.Field{Key: "coherent", Value: core.BoolValue(coherent)},
	))
	return obj, warning, nil
}

func stateSeenVersion(seen *string) core.Value {
	if seen != nil {
		if normalized := core.NormalizeVersion(*seen); normalized != "" {
			return core.StringValue(normalized)
		}
	}
	return core.NullValue()
}

func statePassValue(pass *store.StatePass, loc *time.Location) core.Value {
	if pass == nil {
		return core.NullValue()
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "id", Value: core.IntValue(pass.ID)},
		core.Field{Key: "debut", Value: localTextValue(pass.Start, loc)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "fin", Value: localTextValue(pass.End, loc)},
		core.Field{Key: "connecteur", Value: core.StringValue(pass.Connector)},
		core.Field{Key: "nouveaux", Value: core.IntValue(pass.New)},
		core.Field{Key: "mode", Value: nullableTextValue(pass.Mode)},
		core.Field{Key: "erreurs", Value: nullableTextValue(pass.Errors)},
	))
}

func stateFailuresValue(passes []store.StatePass, loc *time.Location) core.Value {
	items := make([]core.Value, len(passes))
	for i := range passes {
		items[i] = statePassValue(&passes[i], loc)
	}
	return core.ListValue(items)
}

func stateMandatesValue(mandates []store.StateMandate, loc *time.Location) core.Value {
	items := make([]core.Value, len(mandates))
	for i, mandate := range mandates {
		items[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mandate.ID)},
			core.Field{Key: "titre", Value: nullableTextValue(mandate.Title)},
			core.Field{Key: "origine", Value: nullableTextValue(mandate.Origin)},
			core.Field{Key: "supervision", Value: nullableTextValue(mandate.Supervision)},
			core.Field{Key: "actif_du", Value: localTextValue(mandate.ActiveFrom, loc)},
			core.Field{Key: "expire_le", Value: localTextValue(mandate.ExpiresAt, loc)},
		))
	}
	return core.ListValue(items)
}

func stateWakeupsValue(wakeups []store.StateWakeup, loc *time.Location) core.Value {
	items := make([]core.Value, len(wakeups))
	for i, wake := range wakeups {
		items[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(wake.ID)},
			core.Field{Key: "motif", Value: core.StringValue(wake.Reason)},
			core.Field{Key: "le", Value: localTextValue(wake.At, loc)},
			core.Field{Key: "pris_en_compte", Value: core.BoolValue(wake.Acknowledged)},
		))
	}
	return core.ListValue(items)
}

func stateNotesValue(notes []store.StateNotesChat, loc *time.Location) core.Value {
	items := make([]core.Value, len(notes))
	for i, chat := range notes {
		channel := core.NullValue()
		if chat.ChannelID != nil {
			channel = core.IntValue(*chat.ChannelID)
		}
		items[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "ref", Value: core.StringValue(chat.Ref)},
			core.Field{Key: "canal", Value: channel},
			core.Field{Key: "canal_type", Value: nullableTextValue(chat.ChannelType)},
			core.Field{Key: "section_amorcee", Value: core.BoolValue(chat.Seeded)},
			core.Field{Key: "messages", Value: core.IntValue(chat.Messages)},
			core.Field{Key: "dernier_message_paris", Value: localTextValue(chat.LastMessageAt, loc)},
			core.Field{Key: "dernier_de", Value: nullableTextValue(chat.LastFrom)},
			core.Field{Key: "dernier_de_titulaire_paris", Value: localTextValue(chat.LastOwnerAt, loc)},
		))
	}
	return core.ListValue(items)
}

func stateReactiveValue(reactive []store.StateReactiveChannel, loc *time.Location) core.Value {
	items := make([]core.Value, len(reactive))
	for i, channel := range reactive {
		items[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "canal", Value: core.IntValue(channel.ID)},
			core.Field{Key: "type", Value: core.StringValue(channel.Type)},
			core.Field{Key: "titre", Value: nullableTextValue(channel.Title)},
			core.Field{Key: "reactif_jusqu_a", Value: localTextValue(channel.ReactiveUntil, loc)},
		))
	}
	return core.ListValue(items)
}

func stateRightsValue(rights store.ConnectorRights, loc *time.Location) core.Value {
	valid := core.NullValue()
	if rights.Valid != nil {
		valid = core.BoolValue(*rights.Valid)
	}
	scopeItems := make([]core.Value, len(rights.Scopes))
	for i, scope := range rights.Scopes {
		scopeItems[i] = core.StringValue(scope)
	}
	expires := core.NullValue()
	if rights.ExpiresAt != nil {
		expires = localTextValue(rights.ExpiresAt, loc)
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "valide", Value: valid},
		core.Field{Key: "expire_paris", Value: expires},
		core.Field{Key: "scopes", Value: core.ListValue(scopeItems)},
		core.Field{Key: "erreur", Value: nullableTextValue(rights.Err)},
	))
}

func stateBase(native nativeRead, path string) (core.Value, []string) {
	tr := native.rt.tr
	warnings := []string{}
	pathValue := core.NullValue()
	if path != "" {
		pathValue = core.StringValue(path)
	}
	obj := core.NewOrderedObject(core.Field{Key: "chemin", Value: pathValue})
	if path != "" {
		if info, err := os.Stat(path); err == nil {
			obj.Set("taille", core.StringValue(formatOctets(info.Size(), tr)))
			if runtime.GOOS != "windows" {
				permissions := fmt.Sprintf("%03o", info.Mode().Perm()&0o777)
				obj.Set("permissions", core.StringValue(permissions))
				if info.Mode().Perm()&0o077 != 0 {
					warnings = append(warnings, tr.T("msg.services_etat.db_permissions",
						core.StringParam("permissions", permissions)))
				}
			}
		}
	}
	if runtime.GOOS == "windows" {
		problems := windowsFolderProblems(path, tr)
		text := "msg.services_etat.acl_owner_only"
		if len(problems) > 0 {
			text = "msg.services_etat.acl_to_review"
		}
		obj.Set("protection", core.StringValue(tr.T(text)))
		for _, problem := range problems {
			warnings = append(warnings, problem.warning)
		}
	}
	return core.ObjectValue(obj), warnings
}

type folderProblem struct {
	warning string
}

func windowsFolderProblems(dbPath string, tr *core.Translator) []folderProblem {
	dirs := core.Dirs(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir())
	folders := []string{dirs.Conf, dirs.Etat, dirs.ConfM365, dirs.EtatM365}
	if dbPath != "" {
		folders = append(folders, filepath.Dir(dbPath))
	}
	seen := map[string]bool{}
	problems := []folderProblem{}
	user := os.Getenv("USERNAME")
	for _, folder := range folders {
		if folder == "" || seen[folder] {
			continue
		}
		seen[folder] = true
		info, err := os.Stat(folder)
		if err != nil || !info.IsDir() {
			continue
		}
		output, runErr := exec.Command("icacls", folder).Output()
		if runErr != nil {
			detail := "OSError"
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				problems = append(problems, folderProblem{warning: tr.T("msg.services_etat.folder_protection",
					core.StringParam("dossier", folder),
					core.StringParam("probleme", tr.T("msg.plateforme.acl_not_checkable_code",
						core.IntParam("code", int64(exitErr.ExitCode())))))})
				continue
			}
			problems = append(problems, folderProblem{warning: tr.T("msg.services_etat.folder_protection",
				core.StringParam("dossier", folder),
				core.StringParam("probleme", tr.T("msg.plateforme.acl_not_checkable",
					core.StringParam("detail", detail))))})
			continue
		}
		for _, problem := range core.ParseICACLS(string(output), folder, user) {
			problems = append(problems, folderProblem{warning: tr.T("msg.services_etat.folder_protection",
				core.StringParam("dossier", folder), core.StringParam("probleme", problem))})
		}
	}
	return problems
}
