// The native `visum state` command (from `services_etat.etat`): application status read from the
// database — last pass and its failures, collect mode and phase, active mandates, open wake-ups,
// notes chats, reactive channels, the write audit against `ecritures.log`, the connector rights
// from the vault (no network call, no secret value), and the database file facts. The database is
// opened the way the reference opens it (migrations applied), a trial database switches to the
// isolated demo configuration, and the set values of the database are laid over the configuration
// (`services_reglages.appliquer`) before anything is read.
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

// auditSinceFloor is the lower bound of the write audit window.
const auditSinceFloor = "2026-10-16T11:35:00Z"

// nativeRead is one opened native read: runtime, depot, effective configuration and the call time.
type nativeRead struct {
	rt   runtimeConfig
	db   *store.DB
	conf *core.INIFile
	now  time.Time
	// gateWarnings gathers the warnings of the approval gate (an approval cited outside the owner's thread): they
	// open the warnings of the answer, as `ctx.avertir` does in Python.
	gateWarnings *warnSink
	// claims are the approvals the call claimed for its write, dropped when it fails (#742).
	claims *approvalClaims
	// clientKey is the client key the call authenticated with, nil when the gate asked for none.
	clientKey *store.ClientKeyRecord
}

// openNativeRead loads the configuration, opens the database (migrating it), switches a trial
// database to the demo configuration and lays the set values over it. On failure the answer is
// written and ok is false with the exit code to return. The client-key gate of protected mode runs
// right after the database opens, before any user data is read.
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
	sayConfWarnings(internal, native.rt.confWarnings, stderr)
	return native, 0, true
}

// effectiveConf is the configuration a call reads: the file's (the demo one for a trial database) with the set values
// of the database laid over it (`services_reglages.appliquer`). A watch asks again before each round.
func effectiveConf(ctx context.Context, db *store.DB, rt runtimeConfig) (*core.INIFile, error) {
	confFile := rt.conf
	isTrial, _, err := db.Setting(ctx, "demo")
	if err != nil {
		return nil, err
	}
	if isTrial == "1" {
		confFile = core.DemoINI(rt.lang, rt.conf.Opt("general", "fuseau"))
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

// failUsage writes one usage failure of a native read command.
func failUsage(native nativeRead, internal, reason string, wantJSON bool, stdout, stderr io.Writer) int {
	return writeFailure(internal, &core.AppError{Code: "usage", Reason: reason},
		native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
}

// localTextValue renders a stored UTC instant in local time, null when absent.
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

// nullableTextValue is a string value, or null when the pointer is nil.
func nullableTextValue(raw *string) core.Value {
	if raw == nil {
		return core.NullValue()
	}
	return core.StringValue(*raw)
}

// int64ListValue is a list of integer values.
func int64ListValue(ids []int64) core.Value {
	items := make([]core.Value, len(ids))
	for i, id := range ids {
		items[i] = core.IntValue(id)
	}
	return core.ListValue(items)
}

// activeSystemOf is the active connector name of a configuration: the provider of its first
// account (the loader synthesizes accounts from the connector settings when none is declared),
// else the connector module setting. It names no connector a configuration does not name: "" then.
func activeSystemOf(conf *core.INIFile) string {
	if spaces, err := core.ReadSpaces(conf); err == nil && len(spaces.Accounts) > 0 {
		return spaces.Accounts[0].Provider
	}
	return strings.TrimSpace(conf.Opt("connecteur", "module"))
}

// activeAccountSlugs are the slugs of the active accounts of one system, in configuration order.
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

// notesRefs are the configured notes chat references of the collection settings.
func notesRefs(conf *core.INIFile) []string {
	refs := []string{}
	for _, ref := range strings.Split(conf.Opt(core.CollectSection, "chats_notes"), ",") {
		if ref = strings.TrimSpace(ref); ref != "" {
			refs = append(refs, ref)
		}
	}
	return refs
}

// formatOctets renders a file size as the reference does: B, KB or MB at one decimal.
func formatOctets(n int64, tr *core.Translator) string {
	if n < 1024 {
		return tr.T("msg.services_etat.bytes", core.StringParam("n", fmt.Sprintf("%d", n)))
	}
	if n < 1024*1024 {
		return tr.T("msg.services_etat.kilobytes", core.StringParam("n", fmt.Sprintf("%.1f", float64(n)/1024)))
	}
	return tr.T("msg.services_etat.megabytes", core.StringParam("n", fmt.Sprintf("%.1f", float64(n)/(1024*1024))))
}

// writesLogLines reads the write journal lines, empty when the journal is unreadable.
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

// compareJournal is the pure write audit (`comparer_journal_envois`): journal lines dated at or
// after since, draft lines skipped, unreadable lines skipped, against the sends counted in base.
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

// journalSendInstant is when a journal line says something was sent, false for a draft line or an unreadable one.
func journalSendInstant(line string) (time.Time, bool) {
	fields := strings.Split(line, "\t")
	if len(fields) > 1 && fields[1] == "mail-brouillon" { //nolint:misspell // stored journal type, shared with Python
		return time.Time{}, false
	}
	at, err := core.ParseUTC(strings.ReplaceAll(strings.TrimSpace(fields[0]), " ", "T"))
	return at, err == nil
}

// runState answers `state` natively.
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
	return writeSuccess("etat", translated, warnings, native.now, native.rt.loc, tr, native.rt.lang,
		wantJSON, stdout, stderr)
}

// autoSendSafetyState holds the optional guardrails shown in `state` and `welcome`: the
// automatic-send caps, attachment blocking, and the effective access mode.
type autoSendSafetyState struct {
	caps             core.AutoSendCaps
	capStatus        core.AutoSendCapStatus
	blockAttachments bool
	accessMode       string
	key              *store.CallerKeyLimits // the limits of the calling key (#797), nil without one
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

// stateData builds the internal data object of `state`, and the warnings its reading raises after
// the rights one (database permissions, write audit), in the reference order.
func stateData(native nativeRead, snap store.StateSnapshot, notes []store.StateNotesChat,
	reactive []store.StateReactiveChannel, rights store.ConnectorRights,
	safety autoSendSafetyState) (core.Value, []string, error) {
	tr := native.rt.tr
	ctx := context.Background()
	warnings := []string{}

	// Write audit: journal lines against real sends over the last 24 hours (floored).
	since := core.ToUTCISO(native.now.Add(-24 * time.Hour))
	if since < auditSinceFloor {
		since = auditSinceFloor
	}
	journal, sends, err := writeAudit(ctx, native, since)
	if err != nil {
		return core.Value{}, nil, err
	}
	coherent := journal == sends
	auditWarning := ""
	if !coherent {
		auditWarning = tr.T("msg.services_etat.write_audit",
			core.IntParam("lignes", journal), core.IntParam("envois", sends),
			core.StringParam("ecart", fmt.Sprintf("%+d", journal-sends)))
	}
	audit := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "depuis", Value: core.StringValue(since)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "lignes_journal", Value: core.IntValue(journal)},
		core.Field{Key: "envois_en_base", Value: core.IntValue(sends)},
		core.Field{Key: "ecart", Value: core.IntValue(journal - sends)},
		core.Field{Key: "coherent", Value: core.BoolValue(coherent)},
	))

	passValue := func(pass *store.StatePass) core.Value {
		if pass == nil {
			return core.NullValue()
		}
		return core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(pass.ID)},
			core.Field{Key: "debut", Value: localTextValue(pass.Start, native.rt.loc)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "fin", Value: localTextValue(pass.End, native.rt.loc)},
			core.Field{Key: "connecteur", Value: core.StringValue(pass.Connector)},
			core.Field{Key: "nouveaux", Value: core.IntValue(pass.New)},
			core.Field{Key: "mode", Value: nullableTextValue(pass.Mode)},
			core.Field{Key: "erreurs", Value: nullableTextValue(pass.Errors)},
		))
	}
	failures := make([]core.Value, len(snap.RecentFailures))
	for i := range snap.RecentFailures {
		failures[i] = passValue(&snap.RecentFailures[i])
	}
	mandates := make([]core.Value, len(snap.ActiveMandates))
	for i, mandate := range snap.ActiveMandates {
		mandates[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mandate.ID)},
			core.Field{Key: "titre", Value: nullableTextValue(mandate.Title)},
			core.Field{Key: "origine", Value: nullableTextValue(mandate.Origin)},
			core.Field{Key: "supervision", Value: nullableTextValue(mandate.Supervision)},
			core.Field{Key: "actif_du", Value: localTextValue(mandate.ActiveFrom, native.rt.loc)},
			core.Field{Key: "expire_le", Value: localTextValue(mandate.ExpiresAt, native.rt.loc)},
		))
	}
	wakeups := make([]core.Value, len(snap.OpenWakeups))
	for i, wake := range snap.OpenWakeups {
		wakeups[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(wake.ID)},
			core.Field{Key: "motif", Value: core.StringValue(wake.Reason)},
			core.Field{Key: "le", Value: localTextValue(wake.At, native.rt.loc)},
			core.Field{Key: "pris_en_compte", Value: core.BoolValue(wake.Acknowledged)},
		))
	}
	notesValues := make([]core.Value, len(notes))
	for i, chat := range notes {
		channel := core.NullValue()
		if chat.ChannelID != nil {
			channel = core.IntValue(*chat.ChannelID)
		}
		notesValues[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "ref", Value: core.StringValue(chat.Ref)},
			core.Field{Key: "canal", Value: channel},
			core.Field{Key: "canal_type", Value: nullableTextValue(chat.ChannelType)},
			core.Field{Key: "section_amorcee", Value: core.BoolValue(chat.Seeded)},
			core.Field{Key: "messages", Value: core.IntValue(chat.Messages)},
			core.Field{Key: "dernier_message_paris", Value: localTextValue(chat.LastMessageAt, native.rt.loc)},
			core.Field{Key: "dernier_de", Value: nullableTextValue(chat.LastFrom)},
			core.Field{Key: "dernier_de_titulaire_paris", Value: localTextValue(chat.LastOwnerAt, native.rt.loc)},
		))
	}
	reactiveValues := make([]core.Value, len(reactive))
	for i, channel := range reactive {
		reactiveValues[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "canal", Value: core.IntValue(channel.ID)},
			core.Field{Key: "type", Value: core.StringValue(channel.Type)},
			core.Field{Key: "titre", Value: nullableTextValue(channel.Title)},
			core.Field{Key: "reactif_jusqu_a", Value: localTextValue(channel.ReactiveUntil, native.rt.loc)},
		))
	}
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
		expires = localTextValue(rights.ExpiresAt, native.rt.loc)
	}
	droits := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "valide", Value: valid},
		core.Field{Key: "expire_paris", Value: expires},
		core.Field{Key: "scopes", Value: core.ListValue(scopeItems)},
		core.Field{Key: "erreur", Value: nullableTextValue(rights.Err)},
	))

	base, baseWarnings := stateBase(native, snap.DBPath)
	warnings = append(warnings, baseWarnings...)
	if auditWarning != "" {
		warnings = append(warnings, auditWarning)
	}

	seenVersion := core.NullValue()
	if snap.SeenVersion != nil {
		if normalized := core.NormalizeVersion(*snap.SeenVersion); normalized != "" {
			seenVersion = core.StringValue(normalized)
		}
	}
	fields := []core.Field{
		{Key: "version_installee", Value: core.StringValue(core.NormalizeVersion(version))},
		{Key: "version_vue", Value: seenVersion},
		{Key: "audit_ecritures", Value: audit},
		{Key: "derniere_passe", Value: passValue(snap.LastPass)},
		{Key: "echecs_recents", Value: core.ListValue(failures)},
		{Key: "echecs_consecutifs", Value: core.IntValue(int64(snap.ConsecutiveFailures))},
		{Key: "mode_collecte", Value: nullableTextValue(snap.CollectMode)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "auto_suspendu", Value: core.BoolValue(snap.AutoSuspended)},
	}
	fields = append(fields, callerKeyFields(safety.key, native.rt.loc)...)
	if safety.caps.Active() {
		fields = append(fields, core.Field{Key: "auto_send_caps", Value: core.AutoSendCapsValue(safety.caps, safety.capStatus, native.rt.loc)})
	}
	if safety.blockAttachments {
		fields = append(fields, core.Field{Key: core.SettingAutoBlockAttachments, Value: core.BoolValue(true)})
	}
	if safety.accessMode == core.AccessModeProtected {
		fields = append(fields, core.Field{Key: core.SettingAccessMode, Value: core.StringValue(core.AccessModeProtected)})
	}
	marking, err := native.db.MarkingStatus(ctx)
	if err != nil {
		return core.Value{}, nil, err
	}
	fields = append(fields,
		core.Field{Key: "marking", Value: core.MarkingStatusValue(marking)},
		core.Field{Key: "phase", Value: nullableTextValue(snap.Phase)},
		core.Field{Key: "mandats_actifs", Value: core.ListValue(mandates)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "reveils_ouverts", Value: core.ListValue(wakeups)},
		core.Field{Key: "chats_notes", Value: core.ListValue(notesValues)},
		core.Field{Key: "canaux_reactifs", Value: core.ListValue(reactiveValues)},
		core.Field{Key: "reveils_titulaire_ouverts", Value: int64ListValue(snap.OwnerOpenWakeupIDs)},
		core.Field{Key: "droits", Value: droits},
		core.Field{Key: "base", Value: base},
	)
	data := core.ObjectValue(core.NewOrderedObject(fields...))
	return data, warnings, nil
}

// stateBase is the `base` block: path, size, permissions (POSIX) or ACL verdict (Windows), with
// the warnings the reference raises for a readable-by-others database or folder.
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

// folderProblem is one folder whose protection the reference would flag, with its warning text.
type folderProblem struct {
	warning string
}

// windowsFolderProblems checks the state folders' ACLs with icacls, as the reference does under
// Windows: the configuration and state folders of both systems, and the database folder.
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
