package main

import (
	"context"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type settingStoreAdapter struct {
	db         *store.DB
	ctx        context.Context
	approvalID int64
}

var _ core.SettingStore = (*settingStoreAdapter)(nil)

func (a *settingStoreAdapter) SettingRows() (map[string]string, error) {
	return a.db.SettingRows(a.ctx, core.SettingPrefix)
}

func (a *settingStoreAdapter) PutSetting(key, value, by string) error {
	return a.db.SetSetting(a.ctx, key, value, by, a.approvalID)
}

func (a *settingStoreAdapter) DeleteSetting(key, by string) (bool, error) {
	return a.db.DeleteSettingWithApproval(a.ctx, key, by, a.approvalID)
}

type settingRun struct {
	ctx            context.Context
	rt             runtimeConfig
	db             *store.DB
	confFile       *core.INIFile
	adapter        *settingStoreAdapter
	parsed         leafParse
	now            time.Time
	internal       string
	wantJSON       bool
	stdout, stderr io.Writer
}

func (run *settingRun) fail(reason string) int {
	return writeFailure(run.internal, &core.AppError{Code: "usage", Reason: reason},
		run.now, run.rt.loc, run.rt.tr, run.wantJSON, run.stdout, run.stderr)
}

func runSetting(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	rest := argv[req.index+1:]

	scan, code, done := scanSettingVerb(argv, rest, before, stdout, stderr)
	if done {
		return code
	}
	verb := scan.verb
	internal := map[string]string{
		"list":  "reglage lister",        //nolint:misspell // internal command name, translated at the boundary
		"set":   "reglage poser",         //nolint:misspell // internal command name, translated at the boundary
		"reset": "reglage reinitialiser", //nolint:misspell // internal command name, translated at the boundary
	}[verb]
	public := "setting " + verb

	parsed, code, done := parseSettingLeaf(argv, rest, public, scan, stdout, stderr)
	if done {
		return code
	}

	wantJSON := parsed.globals.json
	rt, code, ok := loadRuntime(prog0, internal, argv, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	run := &settingRun{ctx: context.Background(), rt: rt, parsed: parsed, now: time.Now(),
		internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	dbPath, err := resolveDBPath(rt.conf, parsed.globals, rt.tr)
	if err != nil {
		sayConfWarnings(internal, rt.confWarnings, stderr)
		return writeFailure(internal, nativeFailure(err), run.now, rt.loc, rt.tr, wantJSON, stdout, stderr)
	}
	db, err := store.OpenDepot(run.ctx, dbPath)
	if err != nil {
		sayConfWarnings(internal, rt.confWarnings, stderr)
		return run.fail(err.Error())
	}
	defer func() { _ = db.Close() }()
	run.db = db
	if code, refused := run.admit(public); refused {
		return code
	}

	run.confFile = rt.conf
	if isTrial, _, derr := db.Setting(run.ctx, "demo"); derr != nil {
		return run.fail(derr.Error())
	} else if isTrial == "1" {
		run.confFile = core.DemoINI(rt.lang, rt.conf.Opt("general", core.KeyTimezone))
	}
	run.adapter = &settingStoreAdapter{db: db, ctx: run.ctx}

	lines, warnings, code := run.apply(verb)
	if code != 0 {
		return code
	}
	return writeSuccess(internal, settingsData(lines, rt.tr), warnings, run.now, rt.loc, rt.tr, rt.lang,
		wantJSON, stdout, stderr)
}

func parseSettingLeaf(argv, rest []string, public string, scan settingScan,
	stdout, stderr io.Writer) (leafParse, int, bool) {
	verb, verbAt, globals, unknownBefore := scan.verb, scan.verbAt, scan.globals, scan.unknownBefore
	spec := leafSpec{allowSpace: verb != "list", allowApproval: verb != "list"}
	parsed := parseLeaf(rest[verbAt+1:], globals, spec)
	if parsed.help {
		return parsed, writeHelp(argv, public, stdout, stderr), true
	}
	if parsed.missingOpt != "" {
		return parsed, writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr), true
	}
	if parsed.invalidAs != "" {
		return parsed, writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr), true
	}
	expected := map[string]int{"list": 0, "set": 2, "reset": 1}[verb]
	names := map[string][]string{
		"list":  {},
		"set":   {"name", "value"},
		"reset": {"name"},
	}[verb]
	extras := []string{}
	if len(parsed.positionals) > expected {
		extras = parsed.positionals[expected:]
	}
	unrecognized := append(append(append([]string{}, unknownBefore...), parsed.unknown...), extras...)
	if len(unrecognized) > 0 {
		return parsed, writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr), true
	}
	if len(parsed.positionals) < expected {
		return parsed, writeUsage(argv, stringPointer(public),
			"the following arguments are required: "+strings.Join(names[len(parsed.positionals):], ", "),
			stdout, stderr), true
	}
	return parsed, 0, false
}

func (run *settingRun) admit(public string) (int, bool) {
	servedBySocket, peerUID := servedIdentity(os.Getenv)
	presentedKey := resolvePresentedClientKey(run.parsed.globals.clientKey, os.Getenv)
	keyRec, gerr := enforceClientKeyGate(run.ctx, run.db, run.rt.conf, "setting", presentedKey, servedBySocket, run.rt.tr)
	if gerr == nil {
		gerr = authorizeClientKey(run.ctx, run.db, run.rt, keyRec, public) // no setting leaf is reach-aware
	}
	sayConfWarnings(run.internal, confWarningsAfterGate(run.rt.confWarnings, gerr), run.stderr)
	if gerr != nil {
		// client_key_required, client_key_invalid, outside_reach and role_refused keep their code and exit code
		failure := nativeFailure(gerr)
		if !servedBySocket && presentedKey == "" {
			failure = ownerTerminalKeyFix(run.rt, failure)
		}
		return writeFailure(run.internal, failure, run.now, run.rt.loc, run.rt.tr, run.wantJSON, run.stdout, run.stderr), true
	}
	run.db.SetCaller(auditCallerOf(keyRec, peerUID))
	return 0, false
}

func (run *settingRun) apply(verb string) ([]core.SettingLine, []string, int) {
	switch verb {
	case "set":
		return run.set()
	case "reset":
		return run.reset()
	}
	lines, err := core.ListSettings(run.adapter, run.confFile, "")
	if err != nil {
		return nil, nil, run.fail(err.Error())
	}
	return lines, nil, 0
}

func (run *settingRun) set() ([]core.SettingLine, []string, int) {
	var warnings []string
	name, value, space := run.parsed.positionals[0], run.parsed.positionals[1], run.parsed.space
	if reason, refused := settingRefusal(run.rt, run.confFile, name, space, &value, true); refused {
		return nil, nil, run.fail(reason)
	}
	if name == core.SettingAccessMode {
		if reason, refused := run.accessModeRefusal(name, value); refused {
			return nil, nil, run.fail(reason)
		}
	}
	if settingIsGuarded(name) {
		approvalID, gateWarnings, code, gated := checkSettingWriteApproval(run.ctx, run.rt, run.db, run.confFile, run.now,
			run.internal, name, value, true, run.parsed, run.wantJSON, run.stdout, run.stderr)
		if gated {
			return nil, nil, code
		}
		run.adapter.approvalID = approvalID
		warnings = append(warnings, gateWarnings...)
	}
	wasMarking := false
	if name == core.SettingMarking {
		var err error
		if wasMarking, _, err = run.db.MarkingSetting(run.ctx); err != nil {
			return nil, nil, failReleasingApproval(run.ctx, run.db, run.adapter.approvalID, run.fail, err)
		}
	}
	lines, err := core.SetSetting(run.adapter, run.confFile, name, value, space, run.parsed.globals.actor)
	if err != nil {
		return nil, nil, failReleasingApproval(run.ctx, run.db, run.adapter.approvalID, run.fail, err)
	}
	if name == core.SettingMarking && !wasMarking {
		reconnect, err := run.startMarking()
		if err != nil {
			return nil, nil, run.fail(err.Error())
		}
		if reconnect != "" {
			warnings = append(warnings, reconnect)
		}
	}
	return lines, warnings, 0
}

func (run *settingRun) accessModeRefusal(name, value string) (string, bool) {
	s, _ := core.SettingByName(name)
	normalized, nerr := core.AnalyzeSetting(s, value)
	enabling := nerr == nil && normalized == core.AccessModeProtected
	if enabling {
		// no key, no protected mode: the owner would lock every caller out, themselves included
		count, cerr := run.db.CountActiveClientKeys(run.ctx)
		if cerr != nil {
			return cerr.Error(), true
		}
		if count == 0 {
			return run.rt.tr.T("msg.reglages.access_mode_no_key"), true
		}
	}
	return "", false
}

func (run *settingRun) startMarking() (string, error) {
	// Only the mails collected from the turn-on are marked: a backlog is never flagged at once.
	err := run.db.SetSetting(run.ctx, core.MarkingSinceKey, core.ToUTCISO(run.now), run.parsed.globals.actor, run.adapter.approvalID)
	if err != nil {
		return "", err
	}
	return gmailMarkReconnect(run.ctx, run.rt, run.db, run.now), nil
}

func (run *settingRun) reset() ([]core.SettingLine, []string, int) {
	var warnings []string
	name, space := run.parsed.positionals[0], run.parsed.space
	if reason, refused := settingRefusal(run.rt, run.confFile, name, space, nil, false); refused {
		return nil, nil, run.fail(reason)
	}
	if settingIsGuarded(name) {
		approvalID, gateWarnings, code, gated := checkSettingWriteApproval(run.ctx, run.rt, run.db, run.confFile, run.now,
			run.internal, name, "", false, run.parsed, run.wantJSON, run.stdout, run.stderr)
		if gated {
			return nil, nil, code
		}
		run.adapter.approvalID = approvalID
		warnings = append(warnings, gateWarnings...)
	}
	if err := core.ResetSetting(run.adapter, run.confFile, name, space, run.parsed.globals.actor); err != nil {
		return nil, nil, failReleasingApproval(run.ctx, run.db, run.adapter.approvalID, run.fail, err)
	}
	lines, err := core.ListSettings(run.adapter, run.confFile, name)
	if err != nil {
		return nil, nil, run.fail(err.Error())
	}
	return lines, warnings, 0
}

// gmailMarkReconnect is what turning marking on says when a connected Gmail account lacks the right a star needs;
// "" when none does. An account that cannot be opened says nothing: marking it will.
func gmailMarkReconnect(ctx context.Context, rt runtimeConfig, db *store.DB, now time.Time) string {
	spaces, err := core.ReadSpaces(rt.conf)
	if err != nil {
		return ""
	}
	accounts := []*core.Compte{nil}
	for _, account := range spaces.Accounts {
		if account.Provider == gmail.Name && account.Active {
			accounts = append(accounts, &account)
		}
	}
	native := nativeRead{rt: rt, db: db, conf: rt.conf, now: now}
	for _, account := range accounts {
		connector, err := openNamedConnector(native, gmail.Name, account)
		if err != nil {
			continue
		}
		rights, err := connector.Rights(ctx)
		if err == nil && len(rights.Scopes) > 0 && !slices.Contains(rights.Scopes, "gmail.modify") {
			return rt.tr.T("msg.marking.gmail_reconnect")
		}
	}
	return ""
}

func settingIsGuarded(name string) bool {
	return core.IsAutoCapSetting(name) || name == core.SettingAutoBlockAttachments ||
		name == core.SettingAccessMode || name == core.SettingMarking
}

// Only a change that relaxes a guard needs the owner's approval. confFile is the file's own configuration:
// the old access mode reads from it when the database says nothing.
func settingChangeRequiresApproval(confFile *core.INIFile, name, oldRaw string, oldFound bool,
	value string, isSet bool) bool {
	if core.IsAutoCapSetting(name) {
		oldCap := core.ParseAutoCapValue(oldRaw, oldFound)
		newCap := 0
		if isSet {
			s, _ := core.SettingByName(name)
			normalized, _ := core.AnalyzeSetting(s, value)
			newCap, _ = strconv.Atoi(normalized)
		}
		return core.CapChangeRequiresApproval(oldCap, newCap)
	}
	if name == core.SettingAutoBlockAttachments {
		oldBlocked := core.ParseAutoBlockAttachmentsValue(oldRaw, oldFound)
		newBlocked := false
		if isSet {
			s, _ := core.SettingByName(name)
			normalized, _ := core.AnalyzeSetting(s, value)
			newBlocked = core.ParseAutoBlockAttachmentsValue(normalized, true)
		}
		return core.BlockAttachmentsChangeRequiresApproval(oldBlocked, newBlocked)
	}
	if name == core.SettingAccessMode {
		oldMode := core.EffectiveAccessMode(confFile, oldRaw, oldFound)
		newMode := core.EffectiveAccessMode(confFile, "", false) // a reset falls back to the file
		if isSet {
			s, _ := core.SettingByName(name)
			normalized, _ := core.AnalyzeSetting(s, value)
			newMode = core.ParseAccessMode(normalized, true)
		}
		return core.AccessModeChangeRequiresApproval(oldMode, newMode)
	}
	if name == core.SettingMarking && isSet { // turning it on; turning it off or resetting needs none
		s, _ := core.SettingByName(name)
		normalized, _ := core.AnalyzeSetting(s, value)
		return normalized == "true" && (!oldFound || oldRaw != "true")
	}
	return false
}

// checkSettingWriteApproval enforces the owner-approval rule when relaxing an automatic-send cap
// (`auto_cap_hourly`, `auto_cap_daily`), disabling `auto_block_attachments` or turning `marking` on.
func checkSettingWriteApproval(ctx context.Context, rt runtimeConfig, db *store.DB, confFile *core.INIFile,
	now time.Time, internal, name, value string, isSet bool, parsed leafParse, wantJSON bool,
	stdout, stderr io.Writer) (int64, []string, int, bool) {
	raw, found, err := db.Setting(ctx, core.SettingKey(name, ""))
	if err != nil {
		return 0, nil, writeFailure(internal, &core.AppError{Code: "usage", Reason: err.Error()},
			now, rt.loc, rt.tr, wantJSON, stdout, stderr), true
	}
	needsApproval := settingChangeRequiresApproval(confFile, name, raw, found, value, isSet)
	hasApproval := parsed.approvalSet && strings.TrimSpace(parsed.approval) != ""
	if !needsApproval && !hasApproval {
		return 0, nil, 0, false
	}
	var ref *string
	if parsed.approvalSet {
		ref = &parsed.approval
	}
	native := nativeRead{rt: rt, db: db, conf: confFile, now: now, gateWarnings: &warnSink{}}
	approval, outcome := requireApproval(native, nil, internal, ref, wantJSON, stdout, stderr)
	if outcome != nil {
		return 0, nil, outcome.code, true
	}
	return approval.ID, native.gateWarnings.lines, 0, false
}

// failReleasingApproval answers a failed setting write and drops the claim its approval got at the gate (#742): the
// owner's approval is not spent on a write that did not happen. A kept or declared approval has no claim to drop.
func failReleasingApproval(ctx context.Context, db *store.DB, approvalID int64, fail func(string) int, err error) int {
	if slices.Contains(db.CallClaims(), approvalID) {
		_ = db.ReleaseApproval(ctx, approvalID)
	}
	return fail(err.Error())
}

// value, when asked (set), is normalized in place through the pointer: the caller re-reads its own variable.
func settingRefusal(rt runtimeConfig, confFile *core.INIFile, name, space string, value *string, checkValue bool) (string, bool) {
	setting, known := core.SettingByName(name)
	if !known {
		names := make([]string, len(core.Settings))
		for i := range core.Settings {
			names[i] = core.Settings[i].Name
		}
		return rt.tr.T("msg.reglages.unknown",
			core.StringParam("nom", name), core.StringParam("noms", strings.Join(names, ", "))), true
	}
	if space != "" {
		if len(setting.SpaceKeys) == 0 {
			return rt.tr.T("msg.reglages.no_space", core.StringParam("nom", setting.Name)), true
		}
		declared := core.DeclaredSpaces(confFile)
		if !slices.Contains(declared, space) {
			shown := strings.Join(declared, ", ")
			if shown == "" {
				shown = "-"
			}
			return rt.tr.T("msg.reglages.unknown_space",
				core.StringParam("espace", space), core.StringParam("espaces", shown)), true
		}
	}
	if checkValue && value != nil {
		if _, err := core.AnalyzeSetting(setting, *value); err != nil {
			return rt.tr.T("msg.reglages.invalid",
				core.StringParam("nom", setting.Name), core.StringParam("valeur", *value),
				core.StringParam("attendu", err.Error())), true
		}
	}
	return "", false
}

func settingsData(lines []core.SettingLine, tr *core.Translator) core.Value {
	items := make([]core.Value, len(lines))
	for i, line := range lines {
		space := core.NullValue()
		if line.Space != "" {
			space = core.StringValue(line.Space)
		}
		items[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "name", Value: core.StringValue(line.Setting.Name)},
			core.Field{Key: "space", Value: space},
			core.Field{Key: "value", Value: core.StringValue(line.Value)},
			core.Field{Key: "default", Value: core.StringValue(line.Setting.Default)},
			core.Field{Key: "origin", Value: core.StringValue(line.Origin)},
			core.Field{Key: "meaning", Value: core.StringValue(tr.T(line.Setting.Phrase))},
		))
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "settings", Value: core.ListValue(items)},
	))
}

func settingSetDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "name", required: true, help: "arg.setting set.name"}, {name: "value", required: true, help: "arg.setting set.value"}},
		options:     settingWriteOptions("arg.reglage poser.espace"),
	}
}

func settingResetDecl() commandDecl {
	return commandDecl{positionals: []posDecl{{name: "name", required: true, help: "arg.setting reset.name"}}, options: settingWriteOptions("arg.reglage reinitialiser.espace")}
}

func settingWriteOptions(spaceHelp string) []optDecl {
	return []optDecl{
		{flag: "--space", dest: "space", kind: optText, help: spaceHelp},
		{flag: "--approval", dest: "approval", kind: optText, help: "arg.parole"},
	}
}
