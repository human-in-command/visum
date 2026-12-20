// Disk inspection and mail/inline confirmation preparation for `preflight confirm` (ported from `services_mail.py`
// `lire_texte_fichier`, `inspecter_piece`, `inspecter_tout`, `preparer_confirmation`, and `services_envoi.py`
// `images_pour_preflight`).

package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// readConfirmText reads the confirmation draft from `--text` or `--file` (`_texte`).
func readConfirmText(v *leafValues, tr *core.Translator) (string, error) {
	filePath := v.text("fichier")
	if err := core.CheckTextFileArgs(v.has("texte"), filePath, tr); err != nil {
		return "", err
	}
	if filePath != "" {
		return readLocalTextFile(filePath, tr)
	}
	return v.text("texte"), nil
}

// expandUserAbs resolves `~` and returns an absolute path without resolving symlinks (`os.path.abspath(os.path.expanduser(p))`).
func expandUserAbs(path, home string) (string, error) {
	if path == "~" {
		path = home
	} else if strings.HasPrefix(path, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(path, `~\`)) {
		path = filepath.Join(home, path[2:])
	}
	return filepath.Abs(path)
}

// readLocalTextFile inspects and reads `--file` (`lire_texte_fichier`).
func readLocalTextFile(path string, tr *core.Translator) (string, error) {
	home, _ := os.UserHomeDir()
	absPath, err := expandUserAbs(path, home)
	if err != nil {
		return core.DecodeTextFile(nil, err, tr)
	}
	if _, lerr := os.Lstat(absPath); errors.Is(lerr, os.ErrNotExist) {
		return core.DecodeTextFile(nil, errors.New(tr.T("msg.mail.file_not_found")), tr)
	}
	_, content, refusals := inspectLocalAttachment(absPath, nil, true, home, tr)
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

func inspectLocalAttachment(path string, forbiddenExts []string, skipExtCheck bool, home string,
	tr *core.Translator) (core.InspectedAttachment, []byte, []core.Refusal) {
	absPath, err := expandUserAbs(path, home)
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
	rules := core.LocalFileRules{Home: home, System: core.ParseSystem(runtime.GOOS),
		ForbiddenExtensions: forbiddenExts, SkipExtensionCheck: skipExtCheck}
	lf := core.LocalFile{Path: absPath, RealPath: realPath, Name: filepath.Base(absPath),
		Size: size, Exists: exists, IsRegular: isRegular, IsLink: isLink}
	if refusals := core.EvaluateAttachment(lf, rules, tr); len(refusals) > 0 {
		return core.InspectedAttachment{}, nil, refusals
	}
	content, readRefusal := readBoundedFile(absPath, tr)
	if readRefusal != nil {
		return core.InspectedAttachment{}, nil, []core.Refusal{*readRefusal}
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

func inspectAllAttachments(paths, forbiddenExts []string, home string,
	tr *core.Translator) ([]core.InspectedAttachment, []core.Refusal) {
	var items []core.InspectedAttachment
	var refusals []core.Refusal
	var sizes []int64
	seen := map[string]bool{}
	for _, p := range paths {
		item, _, r := inspectLocalAttachment(p, forbiddenExts, false, home, tr)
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

func inspectInlineImages(inlineValues, forbiddenExts []string, home string,
	tr *core.Translator) ([]core.InspectedAttachment, []core.Refusal) {
	options, refusals := core.ParseInlineOptions(inlineValues, tr)
	var images []core.InspectedAttachment
	for _, opt := range options {
		item, content, r := inspectLocalAttachment(opt.Path, forbiddenExts, false, home, tr)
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
	return core.ParseForbiddenExtensions(conf.Opt("mail", "extensions_interdites"))
}

// prepareChatInlineImages validates inline image markers and inspects image files for chat messages (`images_pour_preflight`).
func (r *messageRun) prepareChatInlineImages(text string, caps core.ConnectorCapabilities) ([]core.InspectedAttachment, *string, int, bool) {
	tr := r.native.rt.tr
	inlineValues := r.v.all("inline")
	if len(inlineValues) == 0 {
		_, declaredInline, ok := core.ParseDeclaredFiles(r.facts.Attachments)
		if !ok {
			return nil, nil, handToPython(r.native, r.v, r.stdout, r.stderr), true
		}
		inlineValues = declaredInline
	}
	if _, err := core.CheckInlineMarkers(text, inlineValues, tr); err != nil {
		return nil, nil, r.fail(err), true
	}
	if len(inlineValues) == 0 {
		return nil, nil, 0, false
	}
	home, _ := os.UserHomeDir()
	images, refusals := inspectInlineImages(inlineValues, mailForbiddenExtensions(r.native.conf), home, tr)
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

// prepareMailConfirmation checks blocklist, subject, markers, attachments and inline images (`services_mail.preparer_confirmation`).
func (r *messageRun) prepareMailConfirmation(text string) (*mailConfirmOutcome, int, bool) {
	if r.facts.MailOperation == "" {
		return nil, 0, false
	}
	tr := r.native.rt.tr
	decl, ok := core.ParseMailRecipientsJSON(r.facts.MailRecipients)
	if !ok {
		return nil, handToPython(r.native, r.v, r.stdout, r.stderr), true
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
		blocklist = r.native.conf.Opt("mail", "jamais_ecrire")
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
		return nil, handToPython(r.native, r.v, r.stdout, r.stderr), true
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
	home, _ := os.UserHomeDir()
	forbiddenExts := mailForbiddenExtensions(r.native.conf)
	attachments, refusals := inspectAllAttachments(attachPaths, forbiddenExts, home, tr)
	inlineImages, inlineRefusals := inspectInlineImages(inlineValues, forbiddenExts, home, tr)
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
