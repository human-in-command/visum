// The native `visum setting list|set|reset` command (from `assistant/services_reglages.py`): the
// decision lives in the core setting service, the rows live in the store, and this file only reads
// the command line, opens the database (migrations applied by the store), and renders the answer in
// the public envelope. A trial database switches the file configuration to the isolated demo one.
package main

import (
	"context"
	"errors"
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

// settingStoreAdapter is the core setting store port over the SQLite depot.
type settingStoreAdapter struct {
	db         *store.DB
	ctx        context.Context
	approvalID int64
}

var _ core.SettingStore = (*settingStoreAdapter)(nil)

// SettingRows answers every set value of the reglage table.
func (a *settingStoreAdapter) SettingRows() (map[string]string, error) {
	return a.db.SettingRows(a.ctx, core.SettingPrefix)
}

// PutSetting writes one set value, by its holder.
func (a *settingStoreAdapter) PutSetting(key, value, by string) error {
	return a.db.SetSetting(a.ctx, key, value, by, a.approvalID)
}

// DeleteSetting drops one set value, by its holder.
func (a *settingStoreAdapter) DeleteSetting(key, by string) (bool, error) {
	return a.db.DeleteSettingWithApproval(a.ctx, key, by, a.approvalID)
}

// runSetting answers `setting list|set|reset` natively.
func runSetting(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	rest := argv[req.index+1:]

	// Read up to the verb: global options stand here too, and -h hands the line to Python.
	globals := before
	unknownBefore := []string{}
	verb := ""
	verbAt := -1
	afterDash := false
	for i := 0; i < len(rest); i++ {
		token := rest[i]
		if !afterDash && token == "--" {
			afterDash = true
			continue
		}
		if !afterDash && (token == "-h" || token == "--help") {
			return writeHelp(argv, "setting", stdout, stderr)
		}
		if !afterDash && isSettingGlobal(token, rest, i) {
			value, consumed, missing := settingGlobalValue(token, rest, i)
			if missing != "" {
				return writeUsage(argv, stringPointer("setting"),
					"argument "+missing+": expected one argument", stdout, stderr)
			}
			if consumed {
				i++
			}
			applySettingGlobal(&globals, token, value)
			// An invalid --as before the verb is a group-parser failure, like Python.
			if token == "--as" || strings.HasPrefix(token, "--as=") {
				candidate := value
				if strings.HasPrefix(token, "--as=") {
					candidate = strings.TrimPrefix(token, "--as=")
				}
				if _, ok := actorByEnglish[candidate]; !ok {
					return writeUsage(argv, stringPointer("setting"), invalidActorReason(candidate), stdout, stderr)
				}
			}
			continue
		}
		if !afterDash && looksLikeOption(token) {
			unknownBefore = append(unknownBefore, token)
			continue
		}
		verb = token
		verbAt = i
		break
	}
	if verb == "" {
		if len(unknownBefore) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(unknownBefore), stdout, stderr)
		}
		return writeUsage(argv, stringPointer("setting"),
			"the following arguments are required: <verb>", stdout, stderr)
	}
	if !slices.Contains(verbsOf("setting"), verb) {
		return writeUsage(argv, stringPointer("setting"),
			"argument <verb>: invalid choice: "+core.PythonRepr(verb)+" (choose from list, reset, set)",
			stdout, stderr)
	}

	internal := map[string]string{
		"list":  "reglage lister",        //nolint:misspell // internal command name, translated at the boundary
		"set":   "reglage poser",         //nolint:misspell // internal command name, translated at the boundary
		"reset": "reglage reinitialiser", //nolint:misspell // internal command name, translated at the boundary
	}[verb]
	public := "setting " + verb

	spec := leafSpec{allowSpace: verb != "list", allowApproval: verb != "list"}
	parsed := parseLeaf(rest[verbAt+1:], globals, spec)
	if parsed.help {
		return writeHelp(argv, public, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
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
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	if len(parsed.positionals) < expected {
		return writeUsage(argv, stringPointer(public),
			"the following arguments are required: "+strings.Join(names[len(parsed.positionals):], ", "),
			stdout, stderr)
	}

	wantJSON := parsed.globals.json
	rt, code, ok := loadRuntime(prog0, internal, argv, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	now := time.Now()
	fail := func(reason string) int {
		return writeFailure(internal, &core.AppError{Code: "usage", Reason: reason},
			now, rt.loc, rt.tr, wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	db, err := store.OpenDepot(ctx, resolveDBPath(rt.conf, parsed.globals))
	if err != nil {
		sayConfWarnings(internal, rt.confWarnings, stderr)
		return fail(err.Error())
	}
	defer func() { _ = db.Close() }()
	servedBySocket, peerUID := servedIdentity(os.Getenv)
	keyRec, gerr := enforceClientKeyGate(ctx, db, rt.conf, "setting",
		resolvePresentedClientKey(parsed.globals.clientKey, os.Getenv), servedBySocket)
	if gerr == nil {
		gerr = enforceClientKeyReach(ctx, db, keyRec, public) // no setting leaf is reach-aware
	}
	sayConfWarnings(internal, confWarningsAfterGate(rt.confWarnings, gerr), stderr)
	if gerr != nil {
		var appErr *core.AppError
		failure := &core.AppError{Code: "usage", Reason: gerr.Error()}
		if errors.As(gerr, &appErr) {
			failure = appErr // client_key_required / client_key_invalid / outside_reach, with their exit code 7
		}
		return writeFailure(internal, failure, now, rt.loc, rt.tr, wantJSON, stdout, stderr)
	}
	db.SetCaller(auditCallerOf(keyRec, peerUID))

	confFile := rt.conf
	if isTrial, _, derr := db.Setting(ctx, "demo"); derr != nil {
		return fail(derr.Error())
	} else if isTrial == "1" {
		confFile = core.DemoINI(rt.lang, rt.conf.Opt("general", "fuseau"))
	}
	adapter := &settingStoreAdapter{db: db, ctx: ctx}

	var lines []core.SettingLine
	var warnings []string
	switch verb {
	case "list":
		lines, err = core.ListSettings(adapter, confFile, "")
		if err != nil {
			return fail(err.Error())
		}
	case "set":
		name, value, space := parsed.positionals[0], parsed.positionals[1], parsed.space
		if reason, refused := settingRefusal(rt, confFile, name, space, &value, true); refused {
			return fail(reason)
		}
		if name == core.SettingAccessMode {
			s, _ := core.SettingByName(name)
			normalized, nerr := core.AnalyzeSetting(s, value)
			enabling := nerr == nil && normalized == core.AccessModeProtected
			if enabling {
				// no key, no protected mode: the owner would lock every caller out, themselves included
				count, cerr := db.CountActiveClientKeys(ctx)
				if cerr != nil {
					return fail(cerr.Error())
				}
				if count == 0 {
					return fail(rt.tr.T("msg.reglages.access_mode_no_key"))
				}
			}
		}
		if settingIsGuarded(name) {
			approvalID, gateWarnings, code, gated := checkSettingWriteApproval(ctx, rt, db, confFile, now,
				internal, name, value, true, parsed, wantJSON, stdout, stderr)
			if gated {
				return code
			}
			adapter.approvalID = approvalID
			warnings = append(warnings, gateWarnings...)
		}
		wasMarking := false
		if name == core.SettingMarking {
			if wasMarking, _, err = db.MarkingSetting(ctx); err != nil {
				return failReleasingApproval(ctx, db, adapter.approvalID, fail, err)
			}
		}
		lines, err = core.SetSetting(adapter, confFile, name, value, space, parsed.globals.actor)
		if err != nil {
			return failReleasingApproval(ctx, db, adapter.approvalID, fail, err)
		}
		// Only the mails collected from the turn-on are marked: a backlog is never flagged at once.
		if name == core.SettingMarking && !wasMarking {
			err = db.SetSetting(ctx, core.MarkingSinceKey, core.ToUTCISO(now), parsed.globals.actor, adapter.approvalID)
			if err != nil {
				return fail(err.Error())
			}
			if reconnect := gmailMarkReconnect(ctx, rt, db, now); reconnect != "" {
				warnings = append(warnings, reconnect)
			}
		}
	case "reset":
		name, space := parsed.positionals[0], parsed.space
		if reason, refused := settingRefusal(rt, confFile, name, space, nil, false); refused {
			return fail(reason)
		}
		if settingIsGuarded(name) {
			approvalID, gateWarnings, code, gated := checkSettingWriteApproval(ctx, rt, db, confFile, now,
				internal, name, "", false, parsed, wantJSON, stdout, stderr)
			if gated {
				return code
			}
			adapter.approvalID = approvalID
			warnings = append(warnings, gateWarnings...)
		}
		if err = core.ResetSetting(adapter, confFile, name, space, parsed.globals.actor); err != nil {
			return failReleasingApproval(ctx, db, adapter.approvalID, fail, err)
		}
		lines, err = core.ListSettings(adapter, confFile, name)
		if err != nil {
			return fail(err.Error())
		}
	}
	return writeSuccess(internal, settingsData(lines, rt.tr), warnings, now, rt.loc, rt.tr, rt.lang,
		wantJSON, stdout, stderr)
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

// settingIsGuarded reports whether some change of the setting needs the owner's approval.
func settingIsGuarded(name string) bool {
	return core.IsAutoCapSetting(name) || name == core.SettingAutoBlockAttachments ||
		name == core.SettingAccessMode || name == core.SettingMarking
}

// settingChangeRequiresApproval reports whether changing or resetting a guarded setting
// relaxes the guard and therefore requires owner approval. confFile is the configuration as the
// file gives it: the effective old access mode reads from it when the database says nothing.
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
// owner's approval is not spent on a write that did not happen. A declared approval was never claimed: nothing to drop.
func failReleasingApproval(ctx context.Context, db *store.DB, approvalID int64, fail func(string) int, err error) int {
	if approvalID != 0 {
		_ = db.ReleaseApproval(ctx, approvalID)
	}
	return fail(err.Error())
}

// isSettingGlobal reports whether token is a global option read before the verb.
func isSettingGlobal(token string, _ []string, _ int) bool {
	switch token {
	case "--json", "--db", "--as", "--client-key":
		return true
	}
	return strings.HasPrefix(token, "--db=") || strings.HasPrefix(token, "--as=") ||
		strings.HasPrefix(token, "--client-key=")
}

// settingGlobalValue reads the value of a global option before the verb. missing names the option when
// its value is absent; consumed says the next token was taken as the value.
func settingGlobalValue(token string, tokens []string, i int) (string, bool, string) {
	if strings.HasPrefix(token, "--db=") {
		return strings.TrimPrefix(token, "--db="), false, ""
	}
	if strings.HasPrefix(token, "--as=") {
		return strings.TrimPrefix(token, "--as="), false, ""
	}
	if strings.HasPrefix(token, "--client-key=") {
		return strings.TrimPrefix(token, "--client-key="), false, ""
	}
	if token == "--json" {
		return "", false, ""
	}
	value, ok := optionValue(tokens, i)
	if !ok {
		return "", false, token
	}
	return value, true, ""
}

// applySettingGlobal records one global option read before the verb.
func applySettingGlobal(opts *globalOpts, token, value string) {
	switch {
	case token == "--json":
		opts.json = true
	case token == "--db" || strings.HasPrefix(token, "--db="):
		opts.db = value
	case token == "--as" || strings.HasPrefix(token, "--as="):
		if internal, ok := actorByEnglish[value]; ok {
			opts.actor = internal
		}
	case token == "--client-key" || strings.HasPrefix(token, "--client-key="):
		opts.clientKey = value
	}
}

// settingRefusal is the Python _visee validation, with its exact sentences: an unknown name, a space
// on a setting that has none, an undeclared space, and (for set) a value the type refuses. value, when
// asked, is normalized in place through the pointer the caller passes by re-reading its own variable.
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

// settingsData is the data of a setting answer: the lines, in the public vocabulary.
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

// settingSetDecl declares what `setting set` takes, read by runSetting.
func settingSetDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "name", required: true, help: "arg.setting set.name"}, {name: "value", required: true, help: "arg.setting set.value"}},
		options:     settingWriteOptions("arg.reglage poser.espace"),
	}
}

// settingResetDecl declares what `setting reset` takes, read by runSetting.
func settingResetDecl() commandDecl {
	return commandDecl{positionals: []posDecl{{name: "name", required: true, help: "arg.setting reset.name"}}, options: settingWriteOptions("arg.reglage reinitialiser.espace")}
}

// settingWriteOptions are the options of the two writes of setting.
func settingWriteOptions(spaceHelp string) []optDecl {
	return []optDecl{
		{flag: "--space", dest: "space", kind: optText, help: spaceHelp},
		{flag: "--approval", dest: "approval", kind: optText, help: "arg.parole"},
	}
}
