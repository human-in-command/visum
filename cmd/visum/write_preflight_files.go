package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

var routedConnectors = core.RoutedConnectors

type messageSource struct {
	Native     bool
	MailNative bool
	Channel    store.PreflightChannel
	Provider   string
	Account    *core.Compte
	ConfigErr  error
	ChooseErr  error
}

func resolveMessageSource(ctx context.Context, native nativeRead, facts store.PreflightFacts) (messageSource, error) {
	if facts.ChannelID == nil {
		return messageSource{}, nil
	}
	channel, err := native.db.PreflightChannelOf(ctx, *facts.ChannelID)
	if err != nil || channel == nil || channel.System == "" {
		return messageSource{}, err
	}
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return messageSource{Channel: *channel, Provider: channel.System, //nolint:nilerr // ConfigErr carries config_invalide without changing write_send behavior
			ConfigErr: &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}}, nil
	}
	var slug, provider string
	if channel.AccountID != nil {
		var found bool
		if slug, provider, found, err = native.db.AccountOfID(ctx, *channel.AccountID); err != nil || !found {
			return messageSource{Channel: *channel}, err
		}
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return messageSource{}, err
	}
	source := messageSource{Channel: *channel, Provider: channel.System}
	switch {
	case trial == "1" && channel.System == demo.Name:
		choice, chooseErr := core.ChooseSource(spaces.Accounts, channel.System, slug, provider, demo.Name, native.rt.tr)
		source.Native, source.MailNative, source.Account, source.ChooseErr = chooseErr == nil, chooseErr == nil, choice.Account, chooseErr
	case trial != "1" && channel.System == m365.Name:
		choice, chooseErr := core.ChooseSource(spaces.Accounts, channel.System, slug, provider, activeSystemOf(native.conf), native.rt.tr)
		source.Native, source.MailNative, source.Account, source.ChooseErr = chooseErr == nil, chooseErr == nil, choice.Account, chooseErr
	case trial != "1" && (channel.System == imap.Name || channel.System == gmail.Name):
		choice, chooseErr := core.ChooseSource(spaces.Accounts, channel.System, slug, provider, activeSystemOf(native.conf), native.rt.tr)
		source.MailNative, source.Account, source.ChooseErr = chooseErr == nil, choice.Account, chooseErr
	case trial != "1" && slices.Contains(routedConnectors, channel.System):
		choice, chooseErr := core.ChooseSource(spaces.Accounts, channel.System, slug, provider, activeSystemOf(native.conf), native.rt.tr)
		source.Account, source.ChooseErr = choice.Account, chooseErr
		source.Native = chooseErr == nil && source.Account != nil
	default:
		defaultSys := activeSystemOf(native.conf)
		if trial == "1" {
			defaultSys = demo.Name
		}
		choice, chooseErr := core.ChooseSource(spaces.Accounts, channel.System, slug, provider, defaultSys, native.rt.tr)
		source.Account, source.ChooseErr = choice.Account, chooseErr
	}
	return source, nil
}

type nativeClock struct{ now time.Time }

func (c nativeClock) Now() time.Time { return c.now }

func openMessageConnector(native nativeRead, source messageSource) (core.ConnectorRead, error) {
	return openNamedConnector(native, source.Provider, source.Account)
}

// A trial database locks the connector to demo.
func openNamedConnector(native nativeRead, provider string, account *core.Compte) (core.ConnectorRead, error) {
	trial := provider == demo.Name
	if !trial && native.db != nil {
		setting, _, err := native.db.Setting(context.Background(), demoMarkerKey)
		if err != nil {
			return nil, err
		}
		trial = setting == "1"
	}
	registry, err := newConnectorRegistry(native.rt.tr, trial)
	if err != nil {
		return nil, err
	}
	return openConnector(native.db, registry, provider, account, connectors.Environment{
		Config: native.conf, Clock: nativeClock{native.now}, Translator: native.rt.tr})
}

// Not the route of a reaction, which follows the conversation of the message (resolveReactionRoute).
func resolveReactionSource(ctx context.Context, native nativeRead) (string, bool, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return "", false, err
	}
	system := demo.Name
	if trial != "1" {
		system = activeSystemOf(native.conf)
	}
	registry, err := newConnectorRegistry(native.rt.tr, trial == "1")
	if err != nil {
		return system, false, nil //nolint:nilerr // unreadable connector configuration falls back to Python
	}
	return system, slices.Contains(registry.Names(), system), nil
}

func readConfirmText(v *leafValues, native nativeRead) (string, error) {
	tr := native.rt.tr
	filePath := v.text("fichier")
	if err := core.CheckTextFileArgs(v.has("texte"), filePath, tr); err != nil {
		return "", err
	}
	if filePath != "" {
		return readLocalTextFile(filePath, attachScopeOf(native), tr)
	}
	return v.text("texte"), nil
}

// Symlinks are not resolved (`os.path.abspath(os.path.expanduser(p))`).
func expandUserAbs(path, home string) (string, error) {
	if path == "~" {
		path = home
	} else if strings.HasPrefix(path, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(path, `~\`)) {
		path = filepath.Join(home, path[2:])
	}
	return filepath.Abs(path)
}

type attachScope struct {
	home    string
	folders []string
}

func attachScopeOf(native nativeRead) attachScope {
	home, _ := os.UserHomeDir()
	dbPath := ""
	if native.db != nil {
		dbPath = native.db.Path()
	}
	return attachScope{home: home, folders: extraForbiddenFolders(home, native.conf, dbPath, native.rt.tr)}
}

func extraForbiddenFolders(home string, conf *core.INIFile, dbPath string, tr *core.Translator) []string {
	folders := []string{}
	homes := []string{filepath.Clean(home)}
	if target, err := filepath.EvalSymlinks(home); err == nil {
		homes = append(homes, target)
	}
	add := func(folder string) {
		if folder != filepath.Dir(folder) && !slices.Contains(homes, folder) && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	addFolder := func(folder string) {
		if absolute, err := filepath.Abs(folder); err == nil {
			add(absolute)
			if target, err := filepath.EvalSymlinks(absolute); err == nil {
				add(target)
			}
		}
	}
	addFolderOf := func(file string) {
		if file == "" {
			return
		}
		addFolder(filepath.Dir(file))
		if target, err := filepath.EvalSymlinks(file); err == nil {
			addFolder(filepath.Dir(target))
		}
	}
	if dbPath == "" {
		if resolved, err := resolveDBPath(conf, globalOpts{}, tr); err == nil {
			dbPath = resolved
		}
	}
	addFolderOf(dbPath)
	addFolderOf(os.Getenv("ASSISTANT_DB"))
	addFolderOf(platform.ConfigPath())
	for _, variable := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		if folder := os.Getenv(variable); filepath.IsAbs(folder) {
			addFolder(folder)
		}
	}
	if log := os.Getenv("ASSISTANT_ECRITURES_LOG"); filepath.IsAbs(log) {
		addFolder(filepath.Dir(log))
	}
	for _, target := range linkedHomeFolders(home) {
		add(target)
	}
	return folders
}

func linkedHomeFolders(home string) []string {
	targets := []string{}
	if !filepath.IsAbs(home) {
		return targets
	}
	linked := []string{".config", ".ssh", ".gnupg", ".local/state/assistant", ".local/state/m365"}
	entries, _ := os.ReadDir(filepath.Join(home, ".local", "state"))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "m365") {
			linked = append(linked, ".local/state/"+entry.Name())
		}
	}
	for _, name := range linked {
		literal := filepath.Join(home, filepath.FromSlash(name))
		if target, err := filepath.EvalSymlinks(literal); err == nil && target != literal {
			targets = append(targets, target)
		}
	}
	return targets
}

func readLocalTextFile(path string, scope attachScope, tr *core.Translator) (string, error) {
	absPath, err := expandUserAbs(path, scope.home)
	if err != nil {
		return core.DecodeTextFile(nil, err, tr)
	}
	if _, lerr := os.Lstat(absPath); errors.Is(lerr, os.ErrNotExist) {
		return core.DecodeTextFile(nil, errors.New(tr.T("msg.mail.file_not_found")), tr)
	}
	_, content, refusals := inspectLocalAttachment(absPath, nil, true, scope, tr)
	if len(refusals) > 0 {
		return "", core.NewRefusals(refusals...)
	}
	return core.DecodeTextFile(content, nil, tr)
}

func guessAttachmentMIME(name string) string {
	raw := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	base, _, _ := strings.Cut(raw, ";")
	base = strings.TrimSpace(base)
	if base == "" {
		return "application/octet-stream"
	}
	return base
}

func inspectLocalAttachment(path string, forbiddenExts []string, skipExtCheck bool, scope attachScope,
	tr *core.Translator) (core.InspectedAttachment, []byte, []core.Refusal) {
	absPath, err := expandUserAbs(path, scope.home)
	if err != nil {
		absPath = path
	}
	lstat, lerr := os.Lstat(absPath)
	exists := lerr == nil
	isLink := exists && (lstat.Mode()&os.ModeSymlink) != 0
	realPath := absPath
	var isRegular bool
	var size int64
	if exists {
		if resolved, rerr := filepath.EvalSymlinks(absPath); rerr == nil {
			realPath = resolved
		}
		if st, serr := os.Stat(realPath); serr == nil {
			isRegular = st.Mode().IsRegular()
			if isRegular {
				size = st.Size()
			}
		}
	}
	rules := core.LocalFileRules{Home: scope.home, System: core.ParseSystem(runtime.GOOS),
		ForbiddenExtensions: forbiddenExts, SkipExtensionCheck: skipExtCheck, ExtraForbiddenFolders: scope.folders}
	lf := core.LocalFile{Path: absPath, RealPath: realPath, Name: filepath.Base(absPath),
		Size: size, Exists: exists, IsRegular: isRegular, IsLink: isLink}
	if refusals := core.EvaluateAttachment(lf, rules, tr); len(refusals) > 0 {
		return core.InspectedAttachment{}, nil, refusals
	}
	content, readRefusal := readBoundedFile(absPath, tr)
	if readRefusal != nil {
		return core.InspectedAttachment{}, nil, []core.Refusal{*readRefusal}
	}
	if core.IsVisumDatabaseBytes(content) {
		lf.IsVisumDatabase = true
		return core.InspectedAttachment{}, nil, core.EvaluateAttachment(lf, rules, tr)
	}
	item := core.InspectedAttachment{Path: absPath, Name: filepath.Base(absPath), Size: int64(len(content)),
		Seal: core.SealBytes(content), MIME: guessAttachmentMIME(absPath)}
	return item, content, nil
}

func readBoundedFile(absPath string, tr *core.Translator) ([]byte, *core.Refusal) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, &core.Refusal{Code: core.CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
			Reason: tr.T("msg.services_mail.attachment_unreadable",
				core.StringParam("chemin", absPath), core.StringParam("erreur", err.Error()))}
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(io.LimitReader(f, core.MailFileMax+1))
	if err != nil {
		return nil, &core.Refusal{Code: core.CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
			Reason: tr.T("msg.services_mail.attachment_unreadable",
				core.StringParam("chemin", absPath), core.StringParam("erreur", err.Error()))}
	}
	if int64(len(content)) > core.MailFileMax {
		return nil, &core.Refusal{Code: core.CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
			Reason: tr.T("msg.services_mail.attachment_too_big", core.StringParam("chemin", absPath))}
	}
	return content, nil
}

func inspectAllAttachments(paths, forbiddenExts []string, scope attachScope,
	tr *core.Translator) ([]core.InspectedAttachment, []core.Refusal) {
	var items []core.InspectedAttachment
	var refusals []core.Refusal
	var sizes []int64
	seen := map[string]bool{}
	for _, p := range paths {
		item, _, r := inspectLocalAttachment(p, forbiddenExts, false, scope, tr)
		if len(r) > 0 {
			refusals = append(refusals, r...)
			continue
		}
		if seen[item.Name] {
			refusals = append(refusals, core.Refusal{Code: core.CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
				Reason: tr.T("msg.services_mail.duplicate_attachment_name", core.StringParam("nom", item.Name))})
			continue
		}
		seen[item.Name] = true
		items = append(items, item)
		sizes = append(sizes, item.Size)
	}
	if len(refusals) == 0 {
		refusals = append(refusals, core.EvaluateAttachmentsTotal(sizes, tr)...)
	}
	return items, refusals
}

func inspectInlineImages(inlineValues, forbiddenExts []string, scope attachScope,
	tr *core.Translator) ([]core.InspectedAttachment, []core.Refusal) {
	options, refusals := core.ParseInlineOptions(inlineValues, tr)
	var images []core.InspectedAttachment
	for _, opt := range options {
		item, content, r := inspectLocalAttachment(opt.Path, forbiddenExts, false, scope, tr)
		if len(r) == 0 {
			r = core.ImageRefusals(opt.Name, content, tr)
		}
		if len(r) > 0 {
			refusals = append(refusals, r...)
			continue
		}
		item.Name = opt.Name
		item.MIME = core.ImageType(content)
		item.ContentID = core.ImageContentID(opt.Name, item.Seal)
		images = append(images, item)
	}
	return images, refusals
}

func mailForbiddenExtensions(conf *core.INIFile) []string {
	if conf == nil {
		return core.ParseForbiddenExtensions("")
	}
	return core.ParseForbiddenExtensions(conf.Opt("mail", core.KeyForbiddenExtensions))
}

func (r *messageRun) prepareChatInlineImages(text string, caps core.ConnectorCapabilities) ([]core.InspectedAttachment, *string, int, bool) {
	tr := r.native.rt.tr
	inlineValues := r.v.all("inline")
	if len(inlineValues) == 0 {
		_, declaredInline, ok := core.ParseDeclaredFiles(r.facts.Attachments)
		if !ok {
			return nil, nil, r.failStore(fmt.Errorf("the stored pre-flight %s has unreadable attachments: nothing was written",
				core.FormatPreflightReference(r.facts.ID))), true
		}
		inlineValues = declaredInline
	}
	if _, err := core.CheckInlineMarkers(text, inlineValues, tr); err != nil {
		return nil, nil, r.fail(err), true
	}
	if len(inlineValues) == 0 {
		return nil, nil, 0, false
	}
	images, refusals := inspectInlineImages(inlineValues, mailForbiddenExtensions(r.native.conf), attachScopeOf(r.native), tr)
	if len(images) > 0 && (caps.PlainTextOnly || !caps.ChatImages) {
		refusals = append(refusals, core.ChatInlineUnsupportedRefusal(cmp.Or(caps.Label, caps.Source), tr))
	}
	if len(refusals) > 0 {
		return nil, nil, r.fail(core.NewRefusals(refusals...)), true
	}
	hosted := core.NumberHostedImages(images)
	dbJSON, err := core.AttachmentDBJSON(hosted)
	if err != nil {
		return nil, nil, r.failStore(err), true
	}
	return hosted, &dbJSON, 0, false
}

type mailConfirmOutcome struct {
	subject         string
	seal            string
	attachmentsJSON string
	render          core.OrderedObject
}

func (r *messageRun) prepareMailConfirmation(text string) (*mailConfirmOutcome, int, bool) {
	if r.facts.MailOperation == "" {
		return nil, 0, false
	}
	tr := r.native.rt.tr
	decl, ok := core.ParseMailRecipientsJSON(r.facts.MailRecipients)
	if !ok {
		return nil, r.failStore(fmt.Errorf("the stored pre-flight %s has unreadable mail recipients: nothing was written",
			core.FormatPreflightReference(r.facts.ID))), true
	}
	var origSubject string
	if r.facts.MessageID != nil {
		var err error
		if origSubject, err = r.native.db.MessageSubjectOf(context.Background(), *r.facts.MessageID); err != nil {
			return nil, r.failStore(err), true
		}
	}
	var blocklist string
	if r.native.conf != nil {
		blocklist = r.native.conf.Opt("mail", core.KeyNeverWrite)
	}
	if refusals := core.CheckMailBlocklist(decl, blocklist, tr); len(refusals) > 0 {
		return nil, r.fail(core.NewRefusals(refusals...)), true
	}
	subject, err := core.ResolveMailConfirmSubject(r.facts.MailOperation, r.v.text("objet"), origSubject, tr)
	if err != nil {
		return nil, r.fail(err), true
	}
	attachPaths, inlineValues := r.v.all("joindre"), r.v.all("inline")
	declaredAttach, declaredInline, declOK := core.ParseDeclaredFiles(r.facts.Attachments)
	if !declOK {
		return nil, r.failStore(fmt.Errorf("the stored pre-flight %s has unreadable attachments: nothing was written",
			core.FormatPreflightReference(r.facts.ID))), true
	}
	if len(attachPaths) == 0 {
		attachPaths = declaredAttach
	}
	if len(inlineValues) == 0 {
		inlineValues = declaredInline
	}
	if _, err := core.CheckInlineMarkers(text, inlineValues, tr); err != nil {
		return nil, r.fail(err), true
	}
	scope := attachScopeOf(r.native)
	forbiddenExts := mailForbiddenExtensions(r.native.conf)
	attachments, refusals := inspectAllAttachments(attachPaths, forbiddenExts, scope, tr)
	inlineImages, inlineRefusals := inspectInlineImages(inlineValues, forbiddenExts, scope, tr)
	refusals = append(refusals, inlineRefusals...)
	refusals = append(refusals, core.CheckDuplicateAttachmentNames(attachments, inlineImages, tr)...)
	if len(refusals) > 0 {
		return nil, r.fail(core.NewRefusals(refusals...)), true
	}
	allFiles := append(attachments, inlineImages...)
	mailSeal := core.SealMail(core.MailContent{Subject: subject, Recipients: decl, Files: core.ToMailFiles(allFiles)})
	dbJSON, err := core.AttachmentDBJSON(allFiles)
	if err != nil {
		return nil, r.failStore(err), true
	}
	render := core.NewOrderedObject(
		fld("objet", core.StringValue(subject)),                        //nolint:misspell // internal key, translated at the boundary
		fld("partiront_a", core.MailRecipientsValue(decl)),             //nolint:misspell // internal key, translated at the boundary
		fld("pieces_jointes", core.AttachmentPublicValue(attachments)), //nolint:misspell // internal key, translated at the boundary
	)
	if len(inlineImages) > 0 {
		render.Set("images_en_ligne", core.AttachmentPublicValue(inlineImages)) //nolint:misspell // internal key, translated at the boundary
	}
	return &mailConfirmOutcome{subject: subject, seal: mailSeal, attachmentsJSON: dbJSON, render: render}, 0, false
}
