// Pure: the caller reads the disk and passes what it saw; this file never touches it.

package core

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"path"
	"slices"
	"strings"
)

// Sizes in bytes.
const (
	MailDirectFileMax    int64 = 3 * 1024 * 1024 // posted in one request; above, an upload session
	MailFileMax          int64 = 150 * 1024 * 1024
	MailFilesTotalMax    int64 = 150 * 1024 * 1024
	mailFilesTotalNotice int64 = 20 * 1024 * 1024
	mailPartSize         int64 = 12 * 327680 // one part of an upload session, a multiple of 320 KiB
	mebibyte             int64 = 1024 * 1024
)

var DefaultForbiddenExtensions = []string{"exe", "bat", "cmd", "com", "scr", "msi", "ps1", "vbs", "jar", "dll", "lnk", "apk"}

// The folders of the home directory no file is ever attached from: secrets, tokens, the database and its backups.
var (
	forbiddenFolders        = []string{".config", ".ssh", ".gnupg", ".local/state/m365", ".local/state/assistant"}
	forbiddenFoldersWindows = []string{"AppData/Roaming", "AppData/Local/assistant", "AppData/Local/m365", ".config", ".ssh", ".gnupg"}
	forbiddenFolderPrefixes = []string{".local/state/m365", "AppData/Local/m365"}
)

// Go's \b is ASCII-only, so looksLikeSecretName checks the word boundary after `.env`.
var secretNamePattern = ignoreCase(`token|^\.env|id_rsa|id_ed25519|credential|\.key\n?$|\.pem\n?$|\.p12\n?$|\.pfx\n?$`)

var envNamePattern = ignoreCase(`\.env`)

var databaseFileNames = []string{"assistant.db", "assistant.db-wal", "assistant.db-shm", "assistant.db-journal"}

var databaseTableNames = []string{"regle_urgence", "signal_apprentissage", "mandat_etat", "reveil_message", "reponse_titulaire"} //nolint:misspell // stored table name

func IsVisumDatabaseBytes(data []byte) bool {
	return bytes.HasPrefix(data, []byte("SQLite format 3\x00")) &&
		slices.ContainsFunc(databaseTableNames, func(table string) bool { return bytes.Contains(data, []byte(table)) })
}

func looksLikeSecretName(name string) bool {
	folded := foldCase(name)
	if secretNamePattern.MatchString(name) || IsBackupName(folded) || slices.Contains(databaseFileNames, folded) {
		return true
	}
	for _, at := range envNamePattern.FindAllStringIndex(name, -1) {
		if !wordRuneAfter(name, at[1]) {
			return true
		}
	}
	return false
}

// Windows and macOS fold the case, so the forbidden folders match in any case.
func foldedPath(text string, system System) (string, bool) {
	if system == SystemWindows {
		text = strings.ReplaceAll(text, `\`, "/")
		for _, device := range []string{"//?/", "//./"} {
			text = strings.TrimPrefix(text, device)
		}
	}
	if system != SystemLinux {
		text = foldCase(text)
	}
	absolute := strings.HasPrefix(text, "/")
	if system == SystemWindows {
		absolute = strings.HasPrefix(text, "//") || (len(text) > 2 && text[1] == ':' && text[2] == '/')
	}
	return path.Clean(text), absolute
}

// A home that is not an absolute path forbids everything: nothing can be compared.
func ForbiddenFolder(file, home string, system System) string {
	base, absolute := foldedPath(home, system)
	if !absolute {
		return forbiddenFolders[0]
	}
	target, _ := foldedPath(file, system)
	folders := forbiddenFolders
	if system == SystemWindows {
		folders = forbiddenFoldersWindows
	}
	for _, folder := range folders {
		name := folder
		if system != SystemLinux {
			name = foldCase(folder)
		}
		forbidden := path.Join(base, name)
		if target == forbidden || strings.HasPrefix(target, forbidden+"/") ||
			(slices.Contains(forbiddenFolderPrefixes, folder) && strings.HasPrefix(target, forbidden)) {
			return folder
		}
	}
	return ""
}

func extraForbiddenFolder(file LocalFile, rules LocalFileRules) string {
	for _, folder := range rules.ExtraForbiddenFolders {
		base, absolute := foldedPath(folder, rules.System)
		if !absolute || base == "/" || (rules.System == SystemWindows && strings.HasSuffix(base, ":")) {
			continue
		}
		for _, candidate := range []string{file.Path, file.RealPath} {
			if target, _ := foldedPath(candidate, rules.System); target == base || strings.HasPrefix(target, base+"/") {
				return homeRelative(folder, rules)
			}
		}
	}
	return ""
}

func homeRelative(folder string, rules LocalFileRules) string {
	target, _ := foldedPath(folder, rules.System)
	if home, absolute := foldedPath(rules.Home, rules.System); absolute {
		if relative, under := strings.CutPrefix(target, home+"/"); under {
			return relative
		}
	}
	return target
}

// Trailing blanks and dots are dropped by Windows, so they must not hide the extension.
func fileExtension(name string) string {
	name = strings.TrimRightFunc(name, func(r rune) bool { return r == '.' || searchSpace(r) })
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return ""
	}
	return foldCase(name[dot+1:])
}

func ParseForbiddenExtensions(text string) []string {
	out := []string{}
	for _, part := range strings.FieldsFunc(lowerText(text), func(r rune) bool { return r == ',' || r == ';' || searchSpace(r) }) {
		if extension := strings.TrimLeft(part, ".*"); strings.Trim(part, ".*") != "" {
			out = append(out, extension)
		}
	}
	if len(out) == 0 {
		return slices.Clone(DefaultForbiddenExtensions)
	}
	return out
}

type LocalFile struct {
	Path      string
	RealPath  string
	Name      string
	Size      int64
	Exists    bool
	IsRegular bool
	IsLink    bool

	IsVisumDatabase bool
}

// An empty extension list means the default one, unless SkipExtensionCheck is set.
type LocalFileRules struct {
	Home                  string
	System                System
	ForbiddenExtensions   []string
	SkipExtensionCheck    bool
	ExtraForbiddenFolders []string
}

func EvaluateAttachment(file LocalFile, rules LocalFileRules, tr *Translator) []Refusal {
	refusals := []Refusal{}
	refuse := func(key string, params ...Param) {
		refusals = append(refusals, Refusal{Code: CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
			Reason: file.Path + " : " + tr.T(key, params...)})
	}
	// An unresolved path cannot be compared with the forbidden folders: refuse it.
	if _, resolved := foldedPath(file.RealPath, rules.System); !file.Exists || !resolved {
		refuse("msg.mail.file_not_found")
		return refusals
	}
	if file.IsLink {
		refuse("msg.mail.symlink_refused")
	}
	if !file.IsRegular {
		refuse("msg.mail.not_regular_file")
	}
	folder := cmp.Or(ForbiddenFolder(file.Path, rules.Home, rules.System),
		ForbiddenFolder(file.RealPath, rules.Home, rules.System), extraForbiddenFolder(file, rules))
	if folder != "" {
		refuse("msg.mail.forbidden_folder", StringParam("dossier", folder))
	}
	names := []string{file.Name, baseName(file.Path), baseName(file.RealPath)}
	if file.IsVisumDatabase || slices.ContainsFunc(names, looksLikeSecretName) {
		refuse("msg.mail.secret_like_name")
	}
	if !rules.SkipExtensionCheck {
		forbidden := rules.ForbiddenExtensions
		if len(forbidden) == 0 {
			forbidden = DefaultForbiddenExtensions
		}
		for _, name := range names {
			extension := fileExtension(name)
			if slices.ContainsFunc(forbidden, func(f string) bool { return foldCase(f) == extension }) {
				refuse("msg.mail.forbidden_extension", StringParam("extension", extension))
				break
			}
		}
	}
	if file.Size > MailFileMax {
		refuse("msg.mail.file_too_big", IntParam("taille", file.Size/mebibyte), IntParam("max", MailFileMax/mebibyte))
	}
	if file.Size <= 0 {
		refuse("msg.mail.empty_file")
	}
	return refusals
}

func baseName(file string) string {
	return file[strings.LastIndexAny(file, `/\`)+1:]
}

// A negative size or an overflowing sum becomes the largest value, so it is refused, never wrapped.
func totalSize(sizes []int64) int64 {
	total := int64(0)
	for _, size := range sizes {
		if size < 0 || total > math.MaxInt64-size {
			return math.MaxInt64
		}
		total += size
	}
	return total
}

func EvaluateAttachmentsTotal(sizes []int64, tr *Translator) []Refusal {
	total := totalSize(sizes)
	if total <= MailFilesTotalMax {
		return []Refusal{}
	}
	return []Refusal{{Code: CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"), Reason: tr.T("msg.mail.total_too_big",
		IntParam("taille", total/mebibyte), IntParam("max", MailFilesTotalMax/mebibyte))}}
}

// Empty string below the notice.
func AttachmentsTotalWarning(sizes []int64, tr *Translator) string {
	total := totalSize(sizes)
	if total <= mailFilesTotalNotice {
		return ""
	}
	return tr.T("msg.mail.total_warning", IntParam("total", total/mebibyte), IntParam("seuil", mailFilesTotalNotice/mebibyte))
}

func NeedsUploadSession(size int64) bool { return size > MailDirectFileMax }

const MailPartSize = mailPartSize

// Part of a file; First and Last are both inclusive byte offsets.
type ByteRange struct{ First, Last int64 }

// A file above the limit has no parts.
func UploadParts(size int64) []ByteRange {
	parts := []ByteRange{}
	if size > MailFileMax {
		return parts
	}
	for first := int64(0); first < size; first += mailPartSize {
		parts = append(parts, ByteRange{First: first, Last: min(first+mailPartSize, size) - 1})
	}
	return parts
}

func SealBytes(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// Seal is "" for a file read back from a draft: the source does not give it.
type MailFile struct {
	Name      string
	Size      int64
	Seal      string
	ContentID string
}

func (f MailFile) IsInline() bool { return f.ContentID != "" }

func compareMailFiles(a, b MailFile) int {
	if order := strings.Compare(a.Name, b.Name); order != 0 {
		return order
	}
	if a.Size != b.Size {
		if a.Size < b.Size {
			return -1
		}
		return 1
	}
	if order := strings.Compare(a.Seal, b.Seal); order != 0 {
		return order
	}
	return strings.Compare(a.ContentID, b.ContentID)
}

// A file without a seal always differs: a same name and size is not enough.
func CompareSealedFiles(confirmed, actual []MailFile, tr *Translator) []string {
	signatures := func(files []MailFile) []MailFile {
		out := make([]MailFile, len(files))
		for i, f := range files {
			out[i] = MailFile{Name: f.Name, Size: f.Size, Seal: f.Seal}
		}
		slices.SortFunc(out, compareMailFiles)
		return out
	}
	names := func(files []MailFile, other []MailFile) []string {
		out := []string{}
		for _, f := range files {
			if !slices.ContainsFunc(other, func(o MailFile) bool { return o.Name == f.Name }) {
				out = append(out, f.Name)
			}
		}
		return slices.Compact(out)
	}
	want, got := signatures(confirmed), signatures(actual)
	gaps := []string{}
	add := func(key, name string) { gaps = append(gaps, tr.T(key, StringParam("nom", name))) }
	if slices.Equal(want, got) {
		for _, f := range want {
			if !isSeal(f.Seal) || f.Size < 0 {
				add("msg.mail.attachment_modified", f.Name)
			}
		}
		return gaps
	}
	for _, name := range names(got, want) {
		add("msg.mail.attachment_added", name)
	}
	for _, name := range names(want, got) {
		add("msg.mail.attachment_removed", name)
	}
	for _, a := range want {
		for _, b := range got {
			if a.Name == b.Name && a != b {
				add("msg.mail.attachment_modified", a.Name)
			}
		}
	}
	if len(gaps) == 0 {
		gaps = append(gaps, tr.T("msg.mail.attachments_list_differs"))
	}
	return gaps
}

// The draft may add encoding overhead: at most 10 % and 2 KiB over the announced size.
func compatibleSizes(announced, actual int64) bool {
	if announced < 0 || actual < 0 {
		return false
	}
	margin := float64(0.10 * float64(announced)) // rounded on its own, as Python does, never fused with the sum
	return math.Abs(float64(actual-announced)) <= 2048+margin
}

// Duplicates count: the same name twice must match twice.
func CompareDraftAttachments(announced, draft []MailFile, tr *Translator) []string {
	remaining := slices.Clone(draft)
	gaps := []string{}
	for _, file := range announced {
		name := StringParam("nom", file.Name)
		at := slices.IndexFunc(remaining, func(r MailFile) bool { return r.Name == file.Name })
		if at < 0 {
			gaps = append(gaps, tr.T("msg.mail.attachment_missing_in_draft", name))
			continue
		}
		found := remaining[at]
		remaining = slices.Delete(remaining, at, at+1)
		if !compatibleSizes(file.Size, found.Size) {
			gaps = append(gaps, tr.T("msg.mail.size_differs", name, IntParam("annoncee", file.Size), IntParam("brouillon", found.Size)))
		}
	}
	for _, file := range remaining {
		gaps = append(gaps, tr.T("msg.mail.extra_attachment_in_draft", StringParam("nom", file.Name)))
	}
	return gaps
}
