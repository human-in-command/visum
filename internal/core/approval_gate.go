// Every doubt ends in a refusal, never in an approval.

package core

import (
	"strconv"
	"strings"
)

const (
	ApprovalVerifyNone   = "none"
	ApprovalVerifyNotes  = "notes"
	ApprovalVerifyBridge = "bridge"
)

// Accepted values of [approval] verify, in the order a refusal cites them.
var ApprovalVerifyModes = []string{ApprovalVerifyNone, ApprovalVerifyNotes, ApprovalVerifyBridge}

var NotificationModes = []string{"notes", "command", "bridge", NotificationModeNone}

// Stored shape of an approval row, byte for byte as Python writes it.
const (
	// Declared approvals bind to no thread.
	ApprovalThreadDeclared int64 = -1
	ApprovalSourceNotes          = "notes"
	ApprovalSourceBridge         = "bridge"
	ApprovalAuthorNotes          = "titulaire (notes)" //nolint:misspell // stored author label shared with Python
	// Digits from which `notes N` names an external message id, not a row id.
	ApprovalNotesExternalIDDigits = 10
)

// Spelled as the public error.code of the catalogue (see guard_codes.go).
const (
	CodeApprovalOutsideMode   = "approval_outside_mode"
	CodeWrongAuthor           = "wrong_author"
	CodeApprovalOutsideThread = "approval_outside_thread"
	CodeApprovalPredates      = "approval_predates"
	CodeApprovalAlreadyUsed   = "approval_already_used"
	CodeAnswerNotAwaited      = "answer_not_awaited"
	codeConfigInvalid         = "config_invalid"
	codeStateConflict         = "state_conflict"
	codeMandateNotFound       = "mandate_not_found"
)

func pythonStrip(text string) string { return strings.TrimFunc(text, searchSpace) }

// Empty means the default; blank is not, and is refused like any unknown value.
func configChoice(raw, fallback string) string {
	if raw == "" {
		raw = fallback
	}
	return strings.ToLower(pythonStrip(raw))
}

// Unknown values are a configuration error, never guessed.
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

func approvalRefusal(code, reason string, tr *Translator) error {
	return NewRefusals(Refusal{Code: code, Reason: reason, Rule: tr.T("regle.parole_titulaire")})
}

// Recorded as given, never trimmed; an absent or blank text is refused: an empty approval is no approval.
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

// An absent, blank or unreadable reference is refused.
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

type ApprovalStep int

const (
	ApprovalDeclare ApprovalStep = iota
	ApprovalCheckNotes
	ApprovalAskBridge
)

type ApprovalPlan struct {
	Step      ApprovalStep
	Text      string
	NotesID   string
	Thread    int64
	Message   int64
	Reference string
}

// Configuration errors are reported first, as in Python.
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

// A thread reference needs the bridge: refused when threads are not allowed or no bridge is configured.
// approval verify passes threadsAllowed=true, whatever [approval] verify says.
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
	// An absent mode is notes, as with a Microsoft 365 account (ResolveNotificationMode with microsoft365 true).
	mode, err := ResolveNotificationMode(notificationRaw, true, tr)
	if err != nil {
		return ApprovalPlan{}, err
	}
	if mode != "bridge" {
		return ApprovalPlan{}, approvalRefusal(CodeApprovalOutsideMode, tr.T("refus.parole.hors_mode",
			StringParam("ref", pythonStrip(given)), StringParam("mode", mode)), tr)
	}
	return ApprovalPlan{Step: ApprovalAskBridge, Thread: ref.Thread, Message: ref.Message, Reference: given}, nil
}

// The catalogue fix stays neutral; the refusal carries the remedy that fits the mode.
func WrongAuthorFix(bridge bool, tr *Translator) string {
	if bridge {
		return tr.T("refus.parole.auteur_faux_remede_pont")
	}
	return tr.T("refus.parole.auteur_faux_remede_notes")
}

// Refuses an approval the notes chat does not show as the owner's own word.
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

type ApprovalRow struct {
	Thread      int64
	Message     int64
	Source      string
	Citation    *string
	ExternalRef *string
	SaidAt      *string
}

func (r ApprovalRow) IsDeclared() bool { return r.Source == ApprovalSourceDeclared }

func (r ApprovalRow) IsNotes() bool { return r.Source == ApprovalSourceNotes }

func (r ApprovalRow) WithoutThread() bool { return r.IsNotes() || r.IsDeclared() }

// The notes and thread forms read back by ReadApprovalReference.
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
