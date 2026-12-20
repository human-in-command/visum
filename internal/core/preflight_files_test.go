package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestCheckTextFileArgsAndDecodeTextFile(t *testing.T) {
	tr := mustTranslator(t, "en")
	if err := CheckTextFileArgs(true, "note.txt", tr); err == nil {
		t.Error("expected usage error when both --text and --file are set")
	}
	if err := CheckTextFileArgs(false, "note.txt", tr); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if _, err := DecodeTextFile(nil, errors.New("missing"), tr); err == nil {
		t.Error("expected error when file read fails")
	}
	if _, err := DecodeTextFile([]byte{0xff, 0xfe}, nil, tr); err == nil {
		t.Error("expected error on invalid UTF-8")
	}
	got, err := DecodeTextFile([]byte("line1\r\nline2"), nil, tr)
	if err != nil || got != "line1\nline2" {
		t.Errorf("DecodeTextFile = (%q, %v)", got, err)
	}
}

func TestEvaluateAttachmentForTextFileAllowsExtensions(t *testing.T) {
	tr := mustTranslator(t, "en")
	exe := LocalFile{Path: "/tmp/note.exe", RealPath: "/tmp/note.exe", Name: "note.exe", Size: 10, Exists: true, IsRegular: true}
	if refusals := EvaluateAttachment(exe, LocalFileRules{Home: "/home/alex", System: SystemLinux}, tr); len(refusals) != 1 || refusals[0].Code != CodeAttachmentForbidden {
		t.Errorf("mail attachment should reject .exe, got %+v", refusals)
	}
	if refusals := EvaluateAttachment(exe, LocalFileRules{Home: "/home/alex", System: SystemLinux, SkipExtensionCheck: true}, tr); len(refusals) != 0 {
		t.Errorf("--file should allow any extension when not a secret/symlink/forbidden folder, got %+v", refusals)
	}
	secret := LocalFile{Path: "/home/alex/.ssh/id_rsa", RealPath: "/home/alex/.ssh/id_rsa", Name: "id_rsa", Size: 10, Exists: true, IsRegular: true}
	if refusals := EvaluateAttachment(secret, LocalFileRules{Home: "/home/alex", System: SystemLinux, SkipExtensionCheck: true}, tr); len(refusals) < 2 {
		t.Errorf("--file must still refuse forbidden folder and secret name, got %+v", refusals)
	}
}

func TestCheckInlineMarkersAndChatUnsupported(t *testing.T) {
	tr := mustTranslator(t, "en")
	if _, err := CheckInlineMarkers("see [image: logo]", []string{"bad"}, tr); err == nil {
		t.Error("expected error for malformed --inline")
	}
	if _, err := CheckInlineMarkers("see [image: logo]", nil, tr); err == nil {
		t.Error("expected error for placeholder without --inline")
	}
	if _, err := CheckInlineMarkers("no image", []string{"logo=/tmp/a.png"}, tr); err == nil {
		t.Error("expected error for --inline without placeholder")
	}
	if _, err := CheckInlineMarkers("see [image: logo]", []string{"logo=/tmp/a.png", "logo=/tmp/b.png"}, tr); err == nil {
		t.Error("expected error for duplicate --inline name")
	}
	opts, err := CheckInlineMarkers("see [image: logo]", []string{"logo=/tmp/a.png"}, tr)
	if err != nil || len(opts) != 1 || opts[0].Name != "logo" {
		t.Errorf("CheckInlineMarkers = (%+v, %v)", opts, err)
	}
	ref := ChatInlineUnsupportedRefusal("demo", tr)
	if ref.Code != CodeInlineImageRefused || !strings.Contains(ref.Reason, "demo") {
		t.Errorf("unexpected unsupported refusal: %+v", ref)
	}
}

func TestMailBlocklistAndSubjectAndDuplicateNames(t *testing.T) {
	tr := mustTranslator(t, "en")
	recips := MailRecipients{To: []string{"bad@blocked.example", "ok@fine.example"}, Cc: []string{}, Bcc: []string{}}
	if refusals := CheckMailBlocklist(recips, "blocked.example", tr); len(refusals) != 1 || refusals[0].Code != CodeRecipientForbidden {
		t.Errorf("expected blocklist refusal, got %+v", refusals)
	}
	if refusals := CheckMailBlocklist(recips, "other.example", tr); len(refusals) != 0 {
		t.Errorf("unexpected blocklist refusal: %+v", refusals)
	}
	if _, err := ResolveMailConfirmSubject(MailCreate, "  ", "", tr); err == nil {
		t.Error("create without subject must fail")
	}
	if subj, err := ResolveMailConfirmSubject(MailReply, "", "Budget", tr); err != nil || subj != "Re: Budget" {
		t.Errorf("reply subject = (%q, %v)", subj, err)
	}
	att := []InspectedAttachment{{Name: "a.png", Path: "/tmp/a.png", Size: 5, Seal: SealBytes([]byte("12345")), MIME: "image/png"}}
	if refusals := CheckDuplicateAttachmentNames(att, att, tr); len(refusals) != 1 || refusals[0].Code != CodeAttachmentForbidden {
		t.Errorf("expected duplicate name refusal between attach and inline, got %+v", refusals)
	}
}

func TestParseDeclaredFilesAndRecipientsJSON(t *testing.T) {
	raw := `[{"chemin":"/tmp/a.pdf","nom":"a.pdf","taille":10,"sha256":"abc","mime":"application/pdf"},` +
		`{"chemin":"/tmp/logo.png","nom":"logo","taille":20,"sha256":"def","mime":"image/png","cid":"img-1@inline"}]`
	atts, inline, ok := ParseDeclaredFiles(raw)
	if !ok || !slices.Equal(atts, []string{"/tmp/a.pdf"}) || !slices.Equal(inline, []string{"logo=/tmp/logo.png"}) {
		t.Errorf("ParseDeclaredFiles = (%v, %v, %v)", atts, inline, ok)
	}
	r, ok := ParseMailRecipientsJSON(`{"to":["a@b.test"],"cc":[],"bcc":["c@d.test"]}`)
	if !ok || !slices.Equal(r.To, []string{"a@b.test"}) || !slices.Equal(r.Bcc, []string{"c@d.test"}) {
		t.Errorf("ParseMailRecipientsJSON = (%+v, %v)", r, ok)
	}
	tr := mustTranslator(t, "en")
	if next := ConfirmedMailNext(MailForward, "PF-2", tr); !strings.Contains(next, "forward") || !strings.Contains(next, "PF-2") {
		t.Errorf("ConfirmedMailNext = %q", next)
	}
}
