// The owner's approval behind a write (ported from the pure part of `assistant/paroles.py`): which verification
// `[approval] verify` asks for, how a given `--approval` text is read, and which refusal answers each way it can
// fail. Pure: nothing here reads the configuration file, the database or the bridge; the caller hands the raw
// settings and the reference, then performs the step the plan names (record a declared approval, check a message
// of the notes chat, or ask the control bridge). Every doubt ends in a refusal, never in an approval.

package core

import (
	"strconv"
	"strings"
)

// The three values of `[approval] verify`: a declared approval (the default), one verified in the notes chat, or
// one verified through the control bridge too.
const (
	ApprovalVerifyNone   = "none"
	ApprovalVerifyNotes  = "notes"
	ApprovalVerifyBridge = "bridge"
)

// ApprovalVerifyModes are the accepted values of `[approval] verify`, in the order the refusal cites them.
var ApprovalVerifyModes = []string{ApprovalVerifyNone, ApprovalVerifyNotes, ApprovalVerifyBridge}

// NotificationModes are the accepted values of `[notification] mode` (`notification.MODES`).
var NotificationModes = []string{"notes", "command", "bridge"}

// The stored shape of an approval row, shared with Python byte for byte.
const (
	// ApprovalThreadDeclared is the `canal_fil` of a declared approval: bound to no thread.
	ApprovalThreadDeclared int64 = -1
	// ApprovalSourceNotes is the `source` of an approval read in the owner's notes chat.
	ApprovalSourceNotes = "notes"
	// ApprovalSourceBridge is the `source` of an approval read through the control bridge.
	ApprovalSourceBridge = "bridge"
	// ApprovalAuthorNotes is the stored author of an approval of the notes chat.
	ApprovalAuthorNotes = "titulaire (notes)" //nolint:misspell // stored author label shared with Python
	// ApprovalNotesExternalIDDigits is the length from which `notes N` names an external message id, not a row id.
	ApprovalNotesExternalIDDigits = 10
)

// The refusal codes of the approval gate, spelled as the public `error.code` of the catalogue like the codes of
// guard_codes.go (CodeApprovalMissing and CodeApprovalUnverified live there).
const (
	CodeApprovalOutsideMode   = "approval_outside_mode"
	CodeWrongAuthor           = "wrong_author"
	CodeApprovalOutsideThread = "approval_outside_thread"
	CodeApprovalPredates      = "approval_predates"
	CodeApprovalAlreadyUsed   = "approval_already_used"
	codeConfigInvalid         = "config_invalid"
	codeStateConflict         = "state_conflict"
	codeMandateNotFound       = "mandate_not_found"
)

// pythonStrip is str.strip(): the Unicode spaces and the information separators Python also strips.
func pythonStrip(text string) string { return strings.TrimFunc(text, searchSpace) }

// configChoice reads a closed-list setting the way `(conf.get(...) or default).strip().lower()` does: an empty
// value is the default; a blank one is not, and is refused like any unknown value.
func configChoice(raw, fallback string) string {
	if raw == "" {
		raw = fallback
	}
	return strings.ToLower(pythonStrip(raw))
}

// ApprovalVerifyMode is `[approval] verify` (`paroles.verification`): none by default; an unknown value is a
// configuration error, never guessed.
func ApprovalVerifyMode(raw string, tr *Translator) (string, error) {
	mode := configChoice(raw, ApprovalVerifyNone)
	for _, known := range ApprovalVerifyModes {
		if mode == known {
			return mode, nil
		}
	}
	return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.approval.verify_inconnu",
		StringParam("valeur", mode), StringParam("valeurs", strings.Join(ApprovalVerifyModes, " | ")))}
}

// NotificationMode is `[notification] mode` (`notification.mode`): notes by default; the removed `commande`
// spelling and an unknown value are configuration errors.
func NotificationMode(raw string, tr *Translator) (string, error) {
	mode := configChoice(raw, "notes")
	if mode == "commande" { //nolint:misspell // the removed French spelling of the setting
		return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.mode_retire",
			StringParam("mode", mode), StringParam("nouveau", "command"))}
	}
	for _, known := range NotificationModes {
		if mode == known {
			return mode, nil
		}
	}
	return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.mode_inconnu",
		StringParam("mode", mode), StringParam("modes", strings.Join(NotificationModes, " | ")))}
}

// approvalRefusal is one refusal of the gate under the owner's-approval rule.
func approvalRefusal(code, reason string, tr *Translator) error {
	return NewRefusals(Refusal{Code: code, Reason: reason, Rule: tr.T("regle.parole_titulaire")})
}

// DeclaredApprovalText is the text a declared approval is recorded with (`ligne_declaree`): as given, never
// trimmed. An absent or blank text is refused: an empty `--approval` is no approval.
func DeclaredApprovalText(reference *string, tr *Translator) (string, error) {
	text := ""
	if reference != nil {
		text = *reference
	}
	if pythonStrip(text) == "" {
		return "", approvalRefusal(CodeApprovalMissing, tr.T("refus.parole.absente_declaree"), tr)
	}
	return text, nil
}

// ReadApprovalReference reads a reference to verify (`lire_reference`): a message of the notes chat or of a thread
// of the control channel. An absent, blank or unreadable reference is refused.
func ReadApprovalReference(reference *string, tr *Translator) (ApprovalReference, error) {
	if reference == nil || pythonStrip(*reference) == "" {
		return ApprovalReference{}, approvalRefusal(CodeApprovalMissing, tr.T("refus.parole.absente"), tr)
	}
	ref, ok := ParseApprovalReference(*reference)
	if !ok {
		return ApprovalReference{}, approvalRefusal(CodeApprovalMissing,
			tr.T("refus.parole.illisible", StringParam("ref", *reference)), tr)
	}
	return ref, nil
}

// ApprovalStep is what the caller must do with a given approval.
type ApprovalStep int

const (
	// ApprovalDeclare records the text as given, unverified (`[approval] verify = none`).
	ApprovalDeclare ApprovalStep = iota
	// ApprovalCheckNotes verifies a message of the owner's notes chat in the database.
	ApprovalCheckNotes
	// ApprovalAskBridge verifies a thread message through the control bridge.
	ApprovalAskBridge
)

// ApprovalPlan is the step a given approval leads to, with what that step needs.
type ApprovalPlan struct {
	Step      ApprovalStep
	Text      string // ApprovalDeclare: the text to record
	NotesID   string // ApprovalCheckNotes: the digits after `notes`
	Thread    int64  // ApprovalAskBridge: the thread of the control channel
	Message   int64  // ApprovalAskBridge: the message in that thread
	Reference string // the reference as given, for the messages of the later steps
}

// PlanApproval is the gate of every owner-authorized write (`paroles.exiger`): the verify mode decides between a
// declared approval and a verified one. Configuration errors are reported first, as in Python.
func PlanApproval(verifyRaw, notificationRaw string, reference *string, tr *Translator) (ApprovalPlan, error) {
	mode, err := ApprovalVerifyMode(verifyRaw, tr)
	if err != nil {
		return ApprovalPlan{}, err
	}
	if mode == ApprovalVerifyNone {
		text, err := DeclaredApprovalText(reference, tr)
		if err != nil {
			return ApprovalPlan{}, err
		}
		return ApprovalPlan{Step: ApprovalDeclare, Text: text, Reference: text}, nil
	}
	return PlanVerifiedApproval(reference, mode == ApprovalVerifyBridge, notificationRaw, tr)
}

// PlanVerifiedApproval is the verified branch of the gate (`_ligne_verifiee`): a notes reference is checked in the
// database; a thread reference needs the bridge, refused when threads are not allowed (`verify = notes`) or when
// no bridge is configured (`[notification] mode` other than bridge). `approval verify` calls it with threads
// allowed, whatever `[approval] verify` says.
func PlanVerifiedApproval(reference *string, threadsAllowed bool, notificationRaw string,
	tr *Translator) (ApprovalPlan, error) {
	ref, err := ReadApprovalReference(reference, tr)
	if err != nil {
		return ApprovalPlan{}, err
	}
	given := *reference
	if ref.Notes {
		return ApprovalPlan{Step: ApprovalCheckNotes, NotesID: ref.NotesID, Reference: given}, nil
	}
	if !threadsAllowed {
		return ApprovalPlan{}, approvalRefusal(CodeApprovalOutsideMode,
			tr.T("refus.parole.hors_mode_notes", StringParam("ref", pythonStrip(given))), tr)
	}
	mode, err := NotificationMode(notificationRaw, tr)
	if err != nil {
		return ApprovalPlan{}, err
	}
	if mode != "bridge" {
		return ApprovalPlan{}, approvalRefusal(CodeApprovalOutsideMode, tr.T("refus.parole.hors_mode",
			StringParam("ref", pythonStrip(given)), StringParam("mode", mode)), tr)
	}
	return ApprovalPlan{Step: ApprovalAskBridge, Thread: ref.Thread, Message: ref.Message, Reference: given}, nil
}

// WrongAuthorFix is the remedy of a `wrong_author` refusal in the verification mode in force: a bridge check is
// answered with a thread reference, a notes check with a notes reference. The catalogue fix stays neutral; the
// refusal of the call carries the one that fits its mode.
func WrongAuthorFix(bridge bool, tr *Translator) string {
	if bridge {
		return tr.T("refus.parole.auteur_faux_remede_pont")
	}
	return tr.T("refus.parole.auteur_faux_remede_notes")
}

// NotesApprovalRefusal is the refusal of an approval of the notes chat that does not count (`controler_notes`):
// not found, or not the owner's own word.
func NotesApprovalRefusal(check ApprovalCheck, notesID string, tr *Translator) error {
	code := CodeWrongAuthor
	var fix *string
	if check.Status == ApprovalStatusNotFound {
		code = CodeApprovalUnverified
	}
	if code == CodeWrongAuthor {
		remedy := WrongAuthorFix(false, tr)
		fix = &remedy
	}
	return NewRefusals(Refusal{Code: code, Fix: fix,
		Reason: tr.T("refus.parole.notes_refusee", StringParam("ref", notesID), StringParam("raison", check.Reason)),
		Rule:   tr.T("regle.parole_notes")})
}

// ApprovalStatusRefusal is the code and reason of a check status that is not verified (`refus_pour`); false when
// the status is verified.
func ApprovalStatusRefusal(status, author, expected string, tr *Translator) (string, string, bool) {
	switch status {
	case ApprovalStatusVerified:
		return "", "", false
	case ApprovalStatusWrongAuthor:
		if author == "" {
			author = "?"
		}
		if expected == "" {
			expected = "?"
		}
		return CodeWrongAuthor, tr.T("refus.parole.auteur_faux_detail",
			StringParam("auteur", author), StringParam("attendu", expected)), true
	case ApprovalStatusNotFound:
		return CodeApprovalUnverified, tr.T("refus.parole.introuvable"), true
	default:
		return CodeApprovalUnverified, tr.T("refus.parole.non_verifiee"), true
	}
}

// ApprovalRow is a stored approval as the pure readings take it.
type ApprovalRow struct {
	Thread      int64
	Message     int64
	Source      string
	Citation    *string
	ExternalRef *string
	SaidAt      *string
}

// IsDeclared reports an approval declared by the agent, recorded without verification (`est_declaree`).
func (r ApprovalRow) IsDeclared() bool { return r.Source == ApprovalSourceDeclared }

// IsNotes reports an approval of the owner's notes chat (`est_notes`).
func (r ApprovalRow) IsNotes() bool { return r.Source == ApprovalSourceNotes }

// WithoutThread reports an approval bound to no bridge thread: of a local channel, or declared (`sans_fil`).
func (r ApprovalRow) WithoutThread() bool { return r.IsNotes() || r.IsDeclared() }

// ApprovalLabel is the readable reference of an approval (`libelle`): `declared: <text>`, `notes <id>`, or
// `thread N msg M` (`fil N msg M` in French), the last two read back by ReadApprovalReference.
func ApprovalLabel(r ApprovalRow, tr *Translator) string {
	if r.IsDeclared() {
		text := ""
		if r.Citation != nil {
			text = *r.Citation
		}
		return tr.T("paroles.libelle_declaree", StringParam("texte", text))
	}
	if r.WithoutThread() {
		if r.ExternalRef != nil && *r.ExternalRef != "" {
			return r.Source + " " + *r.ExternalRef
		}
		return r.Source + " " + strconv.FormatInt(r.Message, 10)
	}
	return tr.T("msg.paroles.thread_ref",
		StringParam("fil", strconv.FormatInt(r.Thread, 10)), StringParam("msg", strconv.FormatInt(r.Message, 10))) //nolint:misspell // catalogue parameters shared with Python
}
