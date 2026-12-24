// Pure: no disk I/O and no DB here. The caller inspects the paths and reads the bytes.

package core

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const NewMailChannelRef = "mail-nouveau" //nolint:misspell // stored channel ref shared with Python

func CheckTextFileArgs(hasText bool, filePath string, tr *Translator) error {
	if hasText && filePath != "" {
		return &AppError{Reason: tr.T("msg.services_preflight.text_or_file")}
	}
	return nil
}

func DecodeTextFile(content []byte, readErr error, tr *Translator) (string, error) {
	if readErr != nil {
		return "", &AppError{Reason: tr.T("msg.services_preflight.file_unreadable", StringParam("erreur", readErr.Error()))}
	}
	if !utf8.Valid(content) {
		return "", &AppError{Reason: tr.T("msg.services_preflight.file_unreadable",
			StringParam("erreur", "invalid utf-8"))}
	}
	return strings.ReplaceAll(string(content), "\r\n", "\n"), nil
}

func CheckUnexpectedMailOptions(action, mailOperation, subject string, attachCount, inlineCount int, tr *Translator) error {
	if mailOperation == "" && (subject != "" || attachCount > 0 || (inlineCount > 0 && action != PreflightActionMessage)) {
		return &AppError{Reason: tr.T("erreur.preflight.mail_options")}
	}
	return nil
}

// Called before any file is read.
func CheckInlineMarkers(text string, inlineValues []string, tr *Translator) ([]InlineOption, error) {
	options, refusals := ParseInlineOptions(inlineValues, tr)
	names := make([]string, len(options))
	for i, o := range options {
		names[i] = o.Name
	}
	refusals = append(refusals, PlaceholderRefusals(text, names, tr)...)
	if len(refusals) > 0 {
		reasons := make([]string, len(refusals))
		for i, r := range refusals {
			reasons[i] = r.Reason
		}
		return nil, &AppError{Code: CodeInlineImageRefused, Reason: strings.Join(reasons, tr.ListSeparator())}
	}
	return options, nil
}

func ChatInlineUnsupportedRefusal(connectorLabel string, tr *Translator) Refusal {
	if connectorLabel == "" {
		connectorLabel = "?"
	}
	return Refusal{Code: CodeInlineImageRefused, RuleFirst: true, Rule: tr.T("msg.mail.rule_inline_images"),
		Reason: tr.T("msg.services_envoi.inline_not_supported", StringParam("connecteur", connectorLabel))}
}

type InspectedAttachment struct {
	Path        string
	Name        string
	Size        int64
	Seal        string
	MIME        string
	ContentID   string
	TemporaryID string
}

func AttachmentDBJSON(items []InspectedAttachment) (string, error) {
	return PythonJSON(attachmentListValue(items, false))
}

func AttachmentPublicValue(items []InspectedAttachment) Value {
	return attachmentListValue(items, true)
}

func attachmentListValue(items []InspectedAttachment, public bool) Value {
	values := make([]Value, len(items))
	for i, item := range items {
		var fields []Field
		if !public {
			fields = append(fields, Field{Key: "chemin", Value: StringValue(item.Path)}) //nolint:misspell // stored key shared with Python
		}
		fields = append(fields,
			Field{Key: "nom", Value: StringValue(item.Name)}, //nolint:misspell // stored key shared with Python
			Field{Key: "taille", Value: IntValue(item.Size)}, //nolint:misspell // stored key shared with Python
			Field{Key: "sha256", Value: StringValue(item.Seal)},
			Field{Key: "mime", Value: StringValue(item.MIME)},
		)
		if item.ContentID != "" && (!public || item.TemporaryID == "") {
			fields = append(fields, Field{Key: "cid", Value: StringValue(item.ContentID)})
		}
		if item.TemporaryID != "" {
			fields = append(fields, Field{Key: "id_temporaire", Value: StringValue(item.TemporaryID)}) //nolint:misspell // key shared with Python
		}
		values[i] = ObjectValue(NewOrderedObject(fields...))
	}
	return ListValue(values)
}

func NumberHostedImages(images []InspectedAttachment) []InspectedAttachment {
	out := slices.Clone(images)
	for i := range out {
		out[i].TemporaryID = strconv.Itoa(i + 1)
	}
	return out
}

func BodyImages(images []InspectedAttachment) []BodyImage {
	names := make([]string, len(images))
	for i, img := range images {
		names[i] = img.Name
	}
	return HostedImages(names)
}

func ParseDeclaredFiles(stored string) (attachments []string, inline []string, ok bool) {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" || trimmed == "null" {
		return nil, nil, true
	}
	val, err := decodeValue([]byte(trimmed))
	if err != nil || val.Kind != ValueList {
		return nil, nil, false
	}
	for _, item := range val.List {
		if item.Kind != ValueObject {
			return nil, nil, false
		}
		pathVal, hasPath := item.Object.Get("chemin") //nolint:misspell // stored key shared with Python
		if !hasPath || pathVal.Kind != ValueString {
			return nil, nil, false
		}
		cidVal, hasCID := item.Object.Get("cid")
		if hasCID && cidVal.Kind == ValueString && cidVal.Text != "" {
			nameVal, hasName := item.Object.Get("nom") //nolint:misspell // stored key shared with Python
			if !hasName || nameVal.Kind != ValueString {
				return nil, nil, false
			}
			inline = append(inline, nameVal.Text+"="+pathVal.Text)
			continue
		}
		attachments = append(attachments, pathVal.Text)
	}
	return attachments, inline, true
}

func ParseMailRecipientsJSON(stored string) (MailRecipients, bool) {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" || trimmed == "null" {
		return MailRecipients{To: []string{}, Cc: []string{}, Bcc: []string{}}, true
	}
	val, err := decodeValue([]byte(trimmed))
	if err != nil || val.Kind != ValueObject {
		return MailRecipients{}, false
	}
	extract := func(key string) ([]string, bool) {
		field, ok := val.Object.Get(key)
		if !ok || field.Kind == ValueNull {
			return []string{}, true
		}
		if field.Kind != ValueList {
			return nil, false
		}
		out := make([]string, 0, len(field.List))
		for _, item := range field.List {
			if item.Kind != ValueString {
				return nil, false
			}
			out = append(out, item.Text)
		}
		return out, true
	}
	to, okTo := extract("to")
	cc, okCc := extract("cc")
	bcc, okBcc := extract("bcc")
	if !okTo || !okCc || !okBcc {
		return MailRecipients{}, false
	}
	return MailRecipients{To: to, Cc: cc, Bcc: bcc}, true
}

func MailRecipientsValue(r MailRecipients) Value {
	toList := func(items []string) Value {
		vals := make([]Value, len(items))
		for i, s := range items {
			vals[i] = StringValue(s)
		}
		return ListValue(vals)
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "to", Value: toList(r.To)},
		Field{Key: "cc", Value: toList(r.Cc)},
		Field{Key: "bcc", Value: toList(r.Bcc)},
	))
}

func CheckMailBlocklist(recipients MailRecipients, blocklistSetting string, tr *Translator) []Refusal {
	if strings.TrimSpace(blocklistSetting) == "" {
		return nil
	}
	return BlocklistRefusals(recipients, []string{blocklistSetting}, tr)
}

func CheckDuplicateAttachmentNames(attachments, inline []InspectedAttachment, tr *Translator) []Refusal {
	seen := make(map[string]bool, len(attachments))
	refusals := []Refusal{}
	refuse := func(name string) {
		refusals = append(refusals, Refusal{Code: CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
			Reason: tr.T("msg.services_mail.duplicate_attachment_name", StringParam("nom", name))})
	}
	for _, a := range attachments {
		if seen[a.Name] {
			refuse(a.Name)
		} else {
			seen[a.Name] = true
		}
	}
	for _, img := range inline {
		if seen[img.Name] {
			refuse(img.Name)
		}
	}
	return refusals
}

func ToMailFiles(items []InspectedAttachment) []MailFile {
	files := make([]MailFile, len(items))
	for i, item := range items {
		files[i] = MailFile{Name: item.Name, Size: item.Size, Seal: item.Seal, ContentID: item.ContentID}
	}
	return files
}

func ResolveMailConfirmSubject(operation, givenSubject, originalSubject string, tr *Translator) (string, error) {
	subject := FinalMailSubject(operation, givenSubject, originalSubject)
	if subject == "" {
		return "", &AppError{Reason: tr.T("msg.services_mail.subject_required")}
	}
	return subject, nil
}

func ConfirmedMailNext(operation, reference string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_mail_send",
		StringParam("operation", tr.Name(CategoryCommands, operation)),
		StringParam("ref", reference))
}
