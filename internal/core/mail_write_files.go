// The files of an outgoing mail (ported from the attachments of `assistant/noyau/mail.py`): which local file may be
// attached, how big, how it is cut into parts, and whether the files that leave, or the ones in the draft read back, are
// the ones that were announced. Pure: the caller looks at the disk and says what it saw.

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"path"
	"slices"
	"strings"
)

// The sizes of the attachments, in bytes.
const (
	MailDirectFileMax    int64 = 3 * 1024 * 1024   // posted in one request; above, an upload session
	MailFileMax          int64 = 150 * 1024 * 1024 // one file
	MailFilesTotalMax    int64 = 150 * 1024 * 1024 // all the files together
	mailFilesTotalNotice int64 = 20 * 1024 * 1024  // above, a warning
	mailPartSize         int64 = 12 * 327680       // one part of an upload session, a multiple of 320 KiB
	mebibyte             int64 = 1024 * 1024
)

// DefaultForbiddenExtensions are the extensions never attached when the setting names none.
var DefaultForbiddenExtensions = []string{"exe", "bat", "cmd", "com", "scr", "msi", "ps1", "vbs", "jar", "dll", "lnk", "apk"}

// The folders of the home directory no file is ever attached from: secrets, tokens, the database and its backups.
var (
	forbiddenFolders        = []string{".config", ".ssh", ".gnupg", ".local/state/m365", ".local/state/assistant"}
	forbiddenFoldersWindows = []string{"AppData/Roaming", "AppData/Local/assistant", "AppData/Local/m365", ".config", ".ssh", ".gnupg"}
	// forbiddenFolderPrefixes also forbid the folders whose name starts the same.
	forbiddenFolderPrefixes = []string{".local/state/m365", "AppData/Local/m365"}
)

// secretNamePattern finds a file name that suggests a secret (`_NOM_SUSPECT`). The word boundary after `.env` is checked
// by looksLikeSecretName: the one of Go only knows ASCII letters.
var secretNamePattern = ignoreCase(`token|^\.env|id_rsa|id_ed25519|credential|\.key\n?$|\.pem\n?$|\.p12\n?$|\.pfx\n?$`)

var envNamePattern = ignoreCase(`\.env`)

// looksLikeSecretName reports whether a file name suggests a secret (`nom_suspect`).
func looksLikeSecretName(name string) bool {
	if secretNamePattern.MatchString(name) {
		return true
	}
	for _, at := range envNamePattern.FindAllStringIndex(name, -1) {
		if !wordRuneAfter(name, at[1]) {
			return true
		}
	}
	return false
}

// foldedPath is an absolute path as it is compared, false when it is not absolute. Windows and macOS fold the case.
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

// ForbiddenFolder is the folder, relative to home, that holds a path and forbids it, "" when none does
// (`sous_dossier_interdit`). A home that is not an absolute path forbids everything: nothing can be compared.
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

// fileExtension is the extension of a file name, case-folded, without its dot. The blanks and the dots that end a name
// do not hide it: Windows drops them.
func fileExtension(name string) string {
	name = strings.TrimRightFunc(name, func(r rune) bool { return r == '.' || searchSpace(r) })
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return ""
	}
	return foldCase(name[dot+1:])
}

// ParseForbiddenExtensions reads the setting of the forbidden extensions (`lire_extensions`), the default list when it
// names none.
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

// LocalFile is a file to attach as the disk shows it. Path is the one given, RealPath the one it resolves to.
type LocalFile struct {
	Path      string
	RealPath  string
	Name      string
	Size      int64
	Exists    bool
	IsRegular bool
	IsLink    bool
}

// LocalFileRules is what the files are checked against. An empty list of extensions is the default one, unless
// SkipExtensionCheck is set (`inspecter_piece` with `()` for `--file`).
type LocalFileRules struct {
	Home                string
	System              System
	ForbiddenExtensions []string
	SkipExtensionCheck  bool
}

// EvaluateAttachment answers every reason why a local file may not be attached (`controler_piece`).
func EvaluateAttachment(file LocalFile, rules LocalFileRules, tr *Translator) []Refusal {
	refusals := []Refusal{}
	refuse := func(key string, params ...Param) {
		refusals = append(refusals, Refusal{Code: CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"),
			Reason: file.Path + " : " + tr.T(key, params...)})
	}
	// A path that resolves to nothing known cannot be compared with the forbidden folders.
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
	for _, candidate := range []string{file.Path, file.RealPath} {
		if folder := ForbiddenFolder(candidate, rules.Home, rules.System); folder != "" {
			refuse("msg.mail.forbidden_folder", StringParam("dossier", folder))
			break
		}
	}
	// The name the recipient reads, and the ones the disk knows.
	names := []string{file.Name, baseName(file.Path), baseName(file.RealPath)}
	if slices.ContainsFunc(names, looksLikeSecretName) {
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

// baseName is the last part of a path, whichever separator it is written with.
func baseName(file string) string {
	return file[strings.LastIndexAny(file, `/\`)+1:]
}

// totalSize adds sizes up. A negative size, or a sum that does not fit, is the largest one: it is refused, never
// wrapped around.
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

// EvaluateAttachmentsTotal refuses files that are too big together (`controler_total_pieces`).
func EvaluateAttachmentsTotal(sizes []int64, tr *Translator) []Refusal {
	total := totalSize(sizes)
	if total <= MailFilesTotalMax {
		return []Refusal{}
	}
	return []Refusal{{Code: CodeAttachmentForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_attachments"), Reason: tr.T("msg.mail.total_too_big",
		IntParam("taille", total/mebibyte), IntParam("max", MailFilesTotalMax/mebibyte))}}
}

// AttachmentsTotalWarning is the warning on files that are big together, "" below the notice (`avertissement_total`).
func AttachmentsTotalWarning(sizes []int64, tr *Translator) string {
	total := totalSize(sizes)
	if total <= mailFilesTotalNotice {
		return ""
	}
	return tr.T("msg.mail.total_warning", IntParam("total", total/mebibyte), IntParam("seuil", mailFilesTotalNotice/mebibyte))
}

// NeedsUploadSession reports whether a file of this size is sent in parts (`par_session`).
func NeedsUploadSession(size int64) bool { return size > MailDirectFileMax }

// MailPartSize is the size of one part of an upload session.
const MailPartSize = mailPartSize

// ByteRange is one part of a file, both ends included.
type ByteRange struct{ First, Last int64 }

// UploadParts cuts a file into the parts of an upload session (`morceaux`). A file above the limit has none.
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

// SealBytes is the seal of the content of a file (`sha256_octets`).
func SealBytes(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// MailFile is a file of a mail: an attachment, or an image in the body when it has a content id. Seal is the SHA-256 of
// its content, "" for a file of a draft read back, which the source does not give.
type MailFile struct {
	Name      string
	Size      int64
	Seal      string
	ContentID string
}

// IsInline reports whether a file is an image in the body (`est_en_ligne`).
func (f MailFile) IsInline() bool { return f.ContentID != "" }

// compareMailFiles orders files by name, size, seal and content id, as Python orders their signature.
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

// CompareSealedFiles is how the files that leave differ from the confirmed ones (`comparer_pieces_fichiers`); empty when
// they are the same. The same name and size with another content is a difference, and so is a file without a seal.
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

// compatibleSizes reports whether the size of a file in a draft fits the announced one (`tailles_compatibles`): the
// source counts some encoding on top, 10 % and 2 KiB at most.
func compatibleSizes(announced, actual int64) bool {
	if announced < 0 || actual < 0 {
		return false
	}
	margin := float64(0.10 * float64(announced)) // rounded on its own, as Python does, never fused with the sum
	return math.Abs(float64(actual-announced)) <= 2048+margin
}

// CompareDraftAttachments is how the attachments of the draft read back differ from the announced ones
// (`comparer_pieces`). The same name twice counts twice.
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
