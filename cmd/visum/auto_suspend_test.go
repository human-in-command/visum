package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutoSuspendCompletesWithAnUnverifiedApproval(t *testing.T) {
	dir, dbPath := settingEnv(t)
	conf := filepath.Join(dir, "visum.ini")
	if err := os.WriteFile(conf, []byte("[approval]\nverify = notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANT_CONF", conf)
	doc := mustCall(t, 0, "--json", "auto", "suspend", "--approval", "phone call")
	if dataOf(t, doc)["suspended"] != true {
		t.Fatalf("%+v", doc)
	}
	warnings, _ := doc["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "unverified --approval ignored") {
		t.Fatalf("warnings %+v", warnings)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM reglage WHERE cle='auto_suspendu' AND valeur='1' AND parole_id IS NULL"); n != 1 {
		t.Fatalf("the switch is set without an approval: %d", n)
	}
}
