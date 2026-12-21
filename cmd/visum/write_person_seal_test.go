// Pure declaration tests of `person seal` and `person unseal` (#668): both are the owner's decisions, so both
// declare a required `--approval`.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestPersonSealDeclarationsRequireApproval(t *testing.T) {
	for verb, decl := range map[string]commandDecl{"seal": personSealDecl(), "unseal": personUnsealDecl()} {
		required := false
		for _, option := range decl.options {
			required = required || (option.flag == "--approval" && option.required)
		}
		if !required {
			t.Errorf("person %s must declare a required --approval", verb)
		}
	}
}

func TestRemovePurgedAttachmentFiles(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "kept.pdf")
	if err := os.WriteFile(regular, []byte("pdf"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	unrecorded := filepath.Join(dir, "other.pdf")
	if err := os.WriteFile(unrecorded, []byte("other"), 0o600); err != nil {
		t.Fatalf("write unrecorded file: %v", err)
	}
	sub := filepath.Join(dir, "subdir")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	missing := filepath.Join(dir, "gone.pdf")

	paths := []string{regular, missing, sub, "relative.pdf", ""}
	wantFailed := int64(3)
	linkTarget := filepath.Join(dir, "link-target.txt")
	if err := os.WriteFile(linkTarget, []byte("target"), 0o600); err != nil {
		t.Fatalf("write link target: %v", err)
	}
	link := filepath.Join(dir, "sym.pdf")
	if err := os.Symlink(linkTarget, link); err == nil {
		paths = append(paths, link)
		wantFailed++
	}

	got := removePurgedAttachmentFiles(paths)
	want := core.AttachmentFileOutcome{Deleted: 1, Missing: 1, Failed: wantFailed}
	if got != want {
		t.Errorf("outcome = %+v, want %+v", got, want)
	}
	if _, err := os.Stat(regular); !os.IsNotExist(err) {
		t.Errorf("recorded regular file still exists: %v", err)
	}
	if _, err := os.Stat(unrecorded); err != nil {
		t.Errorf("unrecorded file must stay untouched: %v", err)
	}
	if _, err := os.Stat(sub); err != nil {
		t.Errorf("directory must stay untouched: %v", err)
	}
	if _, err := os.Stat(linkTarget); err != nil {
		t.Errorf("symlink target must stay untouched: %v", err)
	}
}
