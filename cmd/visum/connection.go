// `connection --settings` reads its KEY=VALUE lines on stdin without echo: they hold secrets.
package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/lark"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

var readSettingsInput = func(prompt string, stderr io.Writer) (string, error) {
	return platform.ReadSettingsInput(os.Stdin, prompt, stderr)
}

// The owner may paste the callback address when the browser sits on another machine. Only a line carrying
// a code or an error is forwarded, and the address is never logged.
var readSignInPaste = func() <-chan string {
	pasted := make(chan string, 1)
	go func() {
		defer close(pasted)
		reader := bufio.NewReader(os.Stdin)
		for {
			line, err := reader.ReadString('\n')
			if trimmed := strings.TrimRight(line, "\r\n"); trimmed != "" &&
				(strings.Contains(trimmed, "code=") || strings.Contains(trimmed, "error=")) {
				pasted <- trimmed
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return pasted
}

func connectionDecl() verbDecl {
	return verbDecl{
		internal: "connexion", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--state", dest: "etat", kind: optFlag, help: "arg.connexion.etat"},                                     //nolint:misspell // internal dest name, shared with Python
			{flag: "--settings", dest: "reglages", kind: optFlag, help: "arg.connection.settings"},                         //nolint:misspell // internal dest name, shared with Python
			{flag: "--import-files", dest: "importer_fichiers", kind: optFlag, help: "arg.connection.import-files"},        //nolint:misspell // internal dest name, shared with Python
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                           //nolint:misspell // internal dest name, shared with Python
			{flag: "--category", dest: "categorie", kind: optChoice, choices: core.SpaceCategories, help: "arg.categorie"}, //nolint:misspell // internal dest name, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                         //nolint:misspell // internal dest name, shared with Python
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                              //nolint:misspell // internal dest name, shared with Python
			{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                               //nolint:misspell // internal dest name, shared with Python
		}},
		native: connectionVerb,
	}
}

func nonEmptyPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func legacyImportWarnings(facts []store.ImportFact, tr *core.Translator) []string {
	warnings := make([]string, 0, len(facts))
	for _, fact := range facts {
		if fact.Renamed != "" {
			warnings = append(warnings, tr.T("msg.coffre.file_imported",
				core.StringParam("fichier", fact.File),
				core.StringParam("cible", fact.Renamed)))
		} else {
			warnings = append(warnings, tr.T("msg.coffre.file_imported_not_renamed",
				core.StringParam("fichier", fact.File)))
		}
	}
	return warnings
}

// Legacy credential files are imported only into the user's default database.
func autoImportDefaultDB(ctx context.Context, native nativeRead) ([]string, error) {
	dbPath, err := native.db.DatabaseListPath(ctx)
	if err != nil || dbPath == "" {
		return nil, err
	}
	sys := core.GoSystem(runtime.GOOS)
	defaultDB := core.DatabasePath(sys, environMap(), platform.HomeDir())
	if !platform.SamePath(dbPath, defaultDB) {
		return nil, nil
	}
	specs := core.LegacyCredentialFiles(sys, environMap(), platform.HomeDir(), native.conf, expandUser)
	facts, err := store.NewVault(native.db, "").ImportLegacy(ctx, store.LegacyFilesFromSpecs(specs), nil)
	if err != nil {
		return nil, err
	}
	return legacyImportWarnings(facts, native.rt.tr), nil
}

func connectionVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	tr := native.rt.tr
	filter := core.AccountFilter{
		Space:     v.text("espace"),
		Category:  v.choice("categorie"), //nolint:misspell // internal dest name, shared with Python
		Account:   v.text("compte"),
		Tool:      v.text("outil"),
		Connector: v.text("connecteur"), //nolint:misspell // internal dest name, shared with Python
	}
	target, err := core.ResolveConnectionTarget(native.conf, filter, tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	isTrialVal, _, derr := native.db.Setting(ctx, demoMarkerKey)
	if derr != nil {
		return failUsage(native, internal, derr.Error(), wantJSON, stdout, stderr)
	}
	isTrial := isTrialVal == "1"

	if v.flag("reglages") || v.flag("importer_fichiers") { //nolint:misspell // internal dest names, shared with Python
		return connectionVaultWrite(ctx, native, v, internal, target, isTrial, wantJSON, stdout, stderr)
	}
	return connectionInspectOrDelegate(ctx, native, v, internal, target, isTrial, wantJSON, stdout, stderr)
}

func connectionVaultWrite(ctx context.Context, native nativeRead, v *leafValues, internal string,
	target core.ConnectionTarget, isTrial, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	if isTrial {
		return failUsage(native, internal, tr.T("msg.coffre.no_secrets_here"), wantJSON, stdout, stderr)
	}
	warnings, err := autoImportDefaultDB(ctx, native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	dbPath, err := native.db.DatabaseListPath(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if v.flag("importer_fichiers") {
		specs := core.LegacyCredentialFiles(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir(), native.conf, expandUser)
		facts, ierr := store.NewVault(native.db, "").ImportLegacy(ctx, store.LegacyFilesFromSpecs(specs), nil)
		if ierr != nil {
			return failUsage(native, internal, ierr.Error(), wantJSON, stdout, stderr)
		}
		items := make([]core.Value, len(facts))
		for i, fact := range facts {
			items[i] = objectOf(
				fld("provider", core.StringValue(fact.Provider)),
				fld("compte", core.StringValue(fact.Account)),
				fld("nature", core.StringValue(fact.Nature)),
				fld("fichier", core.StringValue(fact.File)),
				fld("renomme_en", nullableTextValue(nonEmptyPtr(fact.Renamed))), //nolint:misspell // internal key, translated at the boundary
			)
		}
		data := objectOf(
			fld("repris", core.ListValue(items)),                    //nolint:misspell // internal key, translated at the boundary
			fld("stockage", nullableTextValue(nonEmptyPtr(dbPath))), //nolint:misspell // internal key, translated at the boundary
		)
		return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
	}

	text, rerr := readSettingsInput(tr.T("msg.coffre.settings_prompt"), stderr)
	if rerr != nil {
		return failUsage(native, internal, rerr.Error(), wantJSON, stdout, stderr)
	}
	values, verr := core.ValidateAppSettings(target.Provider, text, tr)
	if verr != nil {
		return writeAppFailure(native, internal, verr, wantJSON, stdout, stderr)
	}
	vaultAccount := core.VaultAccountSlug(target.Account)
	kept, merr := store.NewVault(native.db, vaultAccount).MergeApp(ctx, target.Provider, values)
	if merr != nil {
		return failUsage(native, internal, merr.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("provider", core.StringValue(target.Provider)),
		fld("compte", nullableTextValue(nonEmptyPtr(vaultAccount))),
		fld("reglages", settingNamesValue(kept)),                //nolint:misspell // internal key, translated at the boundary
		fld("stockage", nullableTextValue(nonEmptyPtr(dbPath))), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

func connectionInspectOrDelegate(ctx context.Context, native nativeRead, v *leafValues, internal string,
	target core.ConnectionTarget, isTrial, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	provider := target.Provider
	if isTrial && target.HasFilter && provider != "demo" {
		return writeAppFailure(native, internal, &core.AppError{
			Code: "config_invalide",
			Reason: tr.T("msg.registre.locked",
				core.StringParam("connector", provider), core.StringParam("only", "demo")),
		}, wantJSON, stdout, stderr)
	}
	if !core.IsBuiltInConnector(provider) {
		return writeAppFailure(native, internal, &core.AppError{
			Code: "config_invalide",
			Reason: tr.T("msg.registre.unknown_connector",
				core.StringParam("connector", provider),
				core.StringParam("known", strings.Join(core.BuiltInConnectors, ", "))),
		}, wantJSON, stdout, stderr)
	}
	stateOnly := v.flag("etat") //nolint:misspell // internal dest name, shared with Python
	signsIn := !stateOnly && (provider == gmail.Name || provider == lark.Name || provider == m365.Name)
	if signsIn && (target.HasFilter || isTrial) {
		return connectionSignIn(ctx, native, internal, target, wantJSON, stdout, stderr)
	}
	// The takeover of the legacy credential files runs before the settings are read.
	var warnings []string
	imports := 0
	if !isTrial {
		imported, ierr := autoImportDefaultDB(ctx, native)
		if ierr != nil {
			return failUsage(native, internal, ierr.Error(), wantJSON, stdout, stderr)
		}
		warnings, imports = imported, len(imported)
	}
	warnings = append(warnings, levelWarnings(native)...)
	vaultAccount := core.VaultAccountSlug(target.Account)
	checkURL := func(raw string) error {
		_, err := connectors.CheckURL(raw, tr)
		return err
	}
	res, err := native.db.ConnectionState(ctx, provider, vaultAccount,
		native.conf.Opt("general", "default_country_code"), checkURL, native.now, tr, native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if signsIn {
		if core.ConnectionSignsIn(target.HasFilter, res.Valid) {
			for _, warning := range warnings[:imports] {
				native.gateWarnings.add(warning)
			}
			return connectionSignIn(ctx, native, internal, target, wantJSON, stdout, stderr)
		}
		stateOnly = true
		asked := "--connector " + provider
		if target.Account != nil {
			asked = "--account " + target.Account.Slug
		}
		warnings = append(warnings, tr.T("msg.coffre.sign_in_not_started", core.StringParam("cible", asked)))
	}
	if res.Kind == "bridge_live" || (!stateOnly && res.Valid && provider != "demo") {
		return connectionProbe(ctx, native, internal, target, res, stateOnly, warnings, wantJSON, stdout, stderr)
	}
	data := renderConnectionState(res)
	if !stateOnly && data.Kind == core.ValueObject {
		data.Object.Delete("reglages") //nolint:misspell // the reference adds the setting names with `--state` only
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

func connectionSignIn(ctx context.Context, native nativeRead, internal string,
	target core.ConnectionTarget, wantJSON bool, stdout, stderr io.Writer) int {
	switch target.Provider {
	case gmail.Name:
		return connectionGmailSignIn(ctx, native, internal, target, wantJSON, stdout, stderr)
	case lark.Name:
		return connectionLarkSignIn(ctx, native, internal, target, wantJSON, stdout, stderr)
	default:
		return connectionM365SignIn(ctx, native, internal, target, wantJSON, stdout, stderr)
	}
}

type pasteSignInConnector interface {
	SignInWithPaste(ctx context.Context, show func(line string), pasted <-chan string) (core.ConnectorRights, error)
}

// No secret is ever printed or logged.
func connectionGmailSignIn(ctx context.Context, native nativeRead, internal string,
	target core.ConnectionTarget, wantJSON bool, stdout, stderr io.Writer) int {
	conn, err := openNamedConnector(native, gmail.Name, target.Account)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	signer, ok := conn.(pasteSignInConnector)
	if !ok {
		return writeAppFailure(native, internal, capabilityMissingError(native.rt.tr, gmail.Name, "connexion"), //nolint:misspell // capability key
			wantJSON, stdout, stderr)
	}
	// The wider right a star needs is asked only once the owner turned marking on.
	if marker, ok := conn.(interface{ AskMarkRight() }); ok {
		marking, _, err := native.db.MarkingSetting(ctx)
		if err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		if marking {
			marker.AskMarkRight()
		}
	}
	show := func(line string) {
		_ = writeScreenText(stderr, line+"\n")
	}
	if _, err := signer.SignInWithPaste(ctx, show, readSignInPaste()); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return finishNativeSignIn(ctx, native, internal, gmail.Name, target, gmailConnectionRights, true, wantJSON, stdout, stderr)
}

func connectionLarkSignIn(ctx context.Context, native nativeRead, internal string,
	target core.ConnectionTarget, wantJSON bool, stdout, stderr io.Writer) int {
	conn, err := openNamedConnector(native, lark.Name, target.Account)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	signer, ok := conn.(pasteSignInConnector)
	if !ok {
		return writeAppFailure(native, internal, capabilityMissingError(native.rt.tr, lark.Name, "connexion"), //nolint:misspell // capability key
			wantJSON, stdout, stderr)
	}
	show := func(line string) {
		_ = writeScreenText(stderr, line+"\n")
	}
	if _, err := signer.SignInWithPaste(ctx, show, readSignInPaste()); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return finishNativeSignIn(ctx, native, internal, lark.Name, target, m365ConnectionRights, true, wantJSON, stdout, stderr)
}

var m365SignInEnvironment = func(native nativeRead) connectors.Environment {
	return connectors.Environment{Config: native.conf, Clock: collectClock{}, Translator: native.rt.tr}
}

// No secret or device code is ever printed or logged.
func connectionM365SignIn(ctx context.Context, native nativeRead, internal string,
	target core.ConnectionTarget, wantJSON bool, stdout, stderr io.Writer) int {
	registry, err := newConnectorRegistry(native.rt.tr, false)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	conn, err := openConnector(native.db, registry, m365.Name, target.Account, m365SignInEnvironment(native))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	signer, ok := conn.(core.ConnectorSignIn)
	if !ok {
		return writeAppFailure(native, internal, capabilityMissingError(native.rt.tr, m365.Name, "connexion"), //nolint:misspell // capability key
			wantJSON, stdout, stderr)
	}
	show := func(line string) {
		_ = writeScreenText(stderr, line+"\n")
	}
	if _, err := signer.SignIn(ctx, show); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return finishNativeSignIn(ctx, native, internal, m365.Name, target, m365ConnectionRights, false, wantJSON, stdout, stderr)
}

func finishNativeSignIn(ctx context.Context, native nativeRead, internal, provider string,
	target core.ConnectionTarget, rightsFn func(*store.ConnectionStateResult) core.OrderedObject,
	includeSend, wantJSON bool, stdout, stderr io.Writer) int {
	vaultAccount := core.VaultAccountSlug(target.Account)
	checkURL := func(raw string) error {
		_, err := connectors.CheckURL(raw, native.rt.tr)
		return err
	}
	res, err := native.db.ConnectionState(ctx, provider, vaultAccount,
		native.conf.Opt("general", "default_country_code"), checkURL, collectClock{}.Now(), native.rt.tr, native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	dbPath, err := native.db.DatabaseListPath(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := core.NewOrderedObject(
		fld("connecte", core.BoolValue(true)),
		fld("stockage", nullableTextValue(nonEmptyPtr(dbPath))), //nolint:misspell // internal key, translated at the boundary
		fld("droits", core.ObjectValue(rightsFn(res))),          //nolint:misspell // internal key, translated at the boundary
	)
	if includeSend {
		data.Set("envoi", core.StringValue(res.Send))
	}
	return succeed(native, internal, core.ObjectValue(data), levelWarnings(native), wantJSON, stdout, stderr)
}

func settingNamesValue(stored []string) core.Value {
	return stringListValue(slices.Sorted(slices.Values(core.PublicSettingNames(stored))))
}

// Never the token itself.
func m365ConnectionRights(res *store.ConnectionStateResult) core.OrderedObject {
	return core.NewOrderedObject(
		fld("valide", core.BoolValue(res.Valid)),
		fld("expire_le", nullableTextValue(res.ExpiresAt)),
		fld("scopes", stringListValue(res.Scopes)),
		fld("erreur", nullableTextValue(res.Err)),
	)
}

// Never the token itself.
func gmailConnectionRights(res *store.ConnectionStateResult) core.OrderedObject {
	obj := core.NewOrderedObject(
		fld("valide", core.BoolValue(res.Valid)),
		fld("expire_le", nullableTextValue(res.ExpiresAt)),
		fld("scopes", stringListValue(res.Scopes)),
		fld("agenda_actif", core.BoolValue(res.AgendaEnabled)), //nolint:misspell // internal key, translated at the boundary
		fld("erreur", nullableTextValue(res.Err)),
	)
	if res.Warning != "" {
		obj.Set("avertissement", core.StringValue(res.Warning)) //nolint:misspell // internal key, translated at the boundary
	}
	return obj
}

func renderConnectionState(res *store.ConnectionStateResult) core.Value {
	switch res.Kind {
	case "demo":
		return objectOf(
			fld("valide", core.BoolValue(true)),
			fld("connecteur", core.StringValue("demo")), //nolint:misspell // internal key, translated at the boundary
			fld("droits", core.ListValue(nil)),
			fld("manquants", core.ListValue(nil)),
			fld("demo", core.BoolValue(true)),
		)
	case "m365":
		obj := m365ConnectionRights(res)
		obj.Set("reglages", settingNamesValue(res.Settings)) //nolint:misspell // internal key, translated at the boundary
		return core.ObjectValue(obj)
	case "gmail":
		obj := gmailConnectionRights(res)
		obj.Set("envoi", core.StringValue(res.Send))
		obj.Set("reglages", settingNamesValue(res.Settings)) //nolint:misspell // internal key, translated at the boundary
		return core.ObjectValue(obj)
	case "lark":
		obj := m365ConnectionRights(res)
		obj.Set("envoi", core.StringValue(res.Send))
		obj.Set("reglages", settingNamesValue(res.Settings)) //nolint:misspell // internal key, translated at the boundary
		return core.ObjectValue(obj)
	case "imap", "jmap", "caldav", "mattermost", "bluesky", "slack":
		return objectOf(
			fld("connecte", core.BoolValue(res.Connected)),
			fld("droits", core.ObjectValue(settingsConnectionRights(res))),
			fld("stockage", nullableTextValue(nonEmptyPtr(res.StoredIn))), //nolint:misspell // internal key, translated at the boundary
			fld("reglages", settingNamesValue(res.Settings)),              //nolint:misspell // internal key, translated at the boundary
		)
	case "sms_gateway":
		return objectOf(
			fld("connecte", core.BoolValue(res.Connected)),
			fld("droits", core.ObjectValue(settingsConnectionRights(res))),
			fld("reglages", settingNamesValue(res.Settings)), //nolint:misspell // internal key, translated at the boundary
		)
	default:
		return objectOf(
			fld("connecte", core.BoolValue(false)),
			fld("droits", core.ObjectValue(settingsConnectionRights(res))),
			fld("erreur", nullableTextValue(res.Err)),
			fld("reglages", settingNamesValue(res.Settings)), //nolint:misspell // internal key, translated at the boundary
		)
	}
}

func settingsConnectionRights(res *store.ConnectionStateResult) core.OrderedObject {
	rights := core.NewOrderedObject(
		fld("valide", core.BoolValue(res.Valid)),
		fld("expire_le", core.NullValue()),
		fld("scopes", stringListValue(res.Scopes)),
		fld("erreur", nullableTextValue(res.Err)),
	)
	if !res.Valid {
		return rights
	}
	switch res.Provider {
	case "imap":
		rights.Set("compte", core.StringValue(res.Account))
		rights.Set("envoi", core.StringValue(res.Send))
	case "jmap":
		if res.Account != "" {
			rights.Set("compte", core.StringValue(res.Account))
		}
		rights.Set("envoi", core.StringValue(res.Send))
	case "caldav":
		if res.Account != "" {
			rights.Set("compte", core.StringValue(res.Account))
		}
		rights.Set("envoi", core.StringValue(res.Send))
	case "mattermost":
		rights.Set("envoi", core.StringValue(res.Send))
	case "bluesky":
		rights.Set("envoi", core.StringValue(res.Send))
	case "slack":
		rights.Set("envoi", core.StringValue(res.Send))
	case "sms_gateway":
		rights.Set("envoi", core.StringValue(res.Send))
		rights.Set("telephone", nullableTextValue(nonEmptyPtr(res.Phone)))
	default:
		rights.Set("compte", nullableTextValue(nonEmptyPtr(res.Phone)))
		rights.Set("envoi", core.StringValue(res.Send))
	}
	return rights
}
