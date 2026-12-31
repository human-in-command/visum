package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestDemoProposalNotesFollowLanguage(t *testing.T) {
	dir, _ := demoEnv(t)
	folder := filepath.Join(dir, "note-trial")
	if stdout, stderr, code := call(t, "--json", "demo", "--dir", folder); code != 0 {
		t.Fatalf("demo: %d %s%s", code, stdout, stderr)
	}
	t.Setenv("ASSISTANT_DB", filepath.Join(folder, "demo.db"))
	execDemo(t, "UPDATE message SET emetteur='titulaire', recu_le='2090-01-02T12:00:00Z' WHERE id=42")
	for _, c := range []struct{ lang, text, group string }{
		{"en", "draft 1 is older than the last answer (owner,", "someone answered for the owner in this group after draft 1 (owner,"},
		{"fr", "le brouillon 1 est plus ancien que la dernière réponse (titulaire,", "quelqu'un a répondu pour le titulaire dans ce groupe après le brouillon 1 (titulaire,"},
	} {
		t.Run(c.lang, func(t *testing.T) {
			t.Setenv("VISUM_LANG", c.lang)
			for _, r := range []struct{ channel, text string }{{"chat_1a1", c.text}, {"chat_groupe", c.group}} {
				execDemo(t, "UPDATE canal SET type='"+r.channel+"' WHERE id=(SELECT canal_id FROM message WHERE id=42)")
				var out, errs bytes.Buffer
				code := run([]string{"--json", "proposal", "list", "--state", "open"}, &out, &errs)
				if code != 0 || !strings.Contains(out.String(), r.text) || !strings.Contains(out.String(), `"to_note"`) {
					t.Errorf("%s: exit %d, %s%s", r.channel, code, errs.String(), out.String())
				}
			}
		})
	}
}
