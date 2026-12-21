// Tests of the native write commands of #408 end to end on a temporary database: the approval gate in its three
// modes, the kill switch, the phase, the incoming wake-up, the mandate writes with their journal, and the backup.
// Every refusal is checked by its exact public code and exit; nothing here reads a real account.
package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

// writeConf points the test at a configuration file holding text.
func writeConf(t *testing.T, dir, text string) {
	t.Helper()
	path := filepath.Join(dir, "visum.ini")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANT_CONF", path)
}

// mustCall runs a command line and checks its exit code.
func mustCall(t *testing.T, want int, argv ...string) map[string]any {
	t.Helper()
	stdout, stderr, code := call(t, argv...)
	if code != want {
		t.Fatalf("%v: exit %d (want %d)\nstdout %s\nstderr %s", argv, code, want, stdout, stderr)
	}
	return decodeEnvelope(t, stdout)
}

// writeCount counts the rows a query answers on the test database.
func writeCount(t *testing.T, dbPath, query string, args ...any) int64 {
	t.Helper()
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int64
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestKillSwitchNeedsNoApprovalAndIgnoresABlankOne(t *testing.T) {
	_, dbPath := settingEnv(t)
	doc := mustCall(t, 0, "--json", "auto", "suspend", "--approval", "  ")
	if dataOf(t, doc)["suspended"] != true {
		t.Fatalf("%+v", doc)
	}
	warnings, _ := doc["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "empty --approval ignored") {
		t.Fatalf("warnings %+v", warnings)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM parole"); n != 0 {
		t.Fatalf("a blank approval is not recorded: %d", n)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM historique WHERE table_nom='reglage' AND champ='auto_suspendu' AND apres='1'"); n != 1 {
		t.Fatalf("the switch is journaled: %d", n)
	}
}

func TestResumeRefusesWithoutApprovalAndRecordsADeclaredOne(t *testing.T) {
	_, dbPath := settingEnv(t)
	mustCall(t, 0, "--json", "auto", "suspend")
	doc := mustCall(t, 3, "--json", "auto", "resume", "--approval", "")
	if code, _ := errorReason(t, doc); code != "approval_missing" {
		t.Fatalf("code %q", code)
	}
	doc = mustCall(t, 0, "--json", "auto", "resume", "--approval", "phone call, 12/07")
	if dataOf(t, doc)["suspended"] != false {
		t.Fatalf("%+v", doc)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM parole WHERE canal_fil=-1 AND canal_msg=1 AND source='declaree' AND statut_verif='non_verifiee' AND citation='phone call, 12/07'"); n != 1 {
		t.Fatalf("declared approval row: %d", n)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM reglage WHERE cle='auto_suspendu' AND valeur='0' AND parole_id=1"); n != 1 {
		t.Fatalf("the resume cites the approval: %d", n)
	}
}

func TestNotesModeRefusesDeclaredAndThreadApprovals(t *testing.T) {
	dir, dbPath := settingEnv(t)
	writeConf(t, dir, "[approval]\nverify = notes\n")
	for ref, want := range map[string]string{
		"oral, 07/12":    "approval_missing",
		"thread 3 msg 4": "approval_outside_mode",
		"notes 42":       "approval_unverified",
	} {
		doc := mustCall(t, 3, "--json", "phase", "set", "cruise", "--approval", ref)
		if code, _ := errorReason(t, doc); code != want {
			t.Errorf("%q: %q (want %q)", ref, code, want)
		}
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM parole"); n != 0 {
		t.Fatalf("a refused approval writes nothing: %d", n)
	}
	// The migration seeds the four default settings (`depot.REGLAGES_DEFAUT`), `phase` included, in both
	// implementations: a refused phase change must leave the seeded row as it is, never write the new phase
	// on it nor attach an approval to it.
	if n := writeCount(t, dbPath,
		"SELECT COUNT(*) FROM reglage WHERE cle='phase' AND (valeur<>'adoption' OR parole_id IS NOT NULL)"); n != 0 {
		t.Fatalf("a refused phase change writes nothing: %d", n)
	}
}

func TestUnknownVerifyModeIsAConfigurationError(t *testing.T) {
	dir, _ := settingEnv(t)
	writeConf(t, dir, "[approval]\nverify = maybe\n")
	doc := mustCall(t, 2, "--json", "auto", "resume", "--approval", "x")
	if code, _ := errorReason(t, doc); code != "config_invalid" {
		t.Fatalf("code %q", code)
	}
}

func TestBridgeReferencesAreRefusedWithoutBridgeAndNeedTheOwnerChannelWithOne(t *testing.T) {
	dir, _ := settingEnv(t)
	writeConf(t, dir, "[approval]\nverify = bridge\n")
	doc := mustCall(t, 3, "--json", "auto", "resume", "--approval", "thread 3 msg 4")
	if code, _ := errorReason(t, doc); code != "approval_outside_mode" {
		t.Fatalf("code %q", code)
	}
	doc = mustCall(t, 3, "--json", "approval", "verify", "3", "4")
	if code, _ := errorReason(t, doc); code != "approval_outside_mode" {
		t.Fatalf("verify code %q", code)
	}
	writeConf(t, dir, "[approval]\nverify = bridge\n[notification]\nmode = bridge\n")
	// the bridge check is native: without `[bridge] owner_channel` both commands answer a configuration error
	doc = mustCall(t, 2, "--json", "auto", "resume", "--approval", "thread 3 msg 4")
	if code, _ := errorReason(t, doc); code != "config_invalid" {
		t.Fatalf("code %q", code)
	}
	doc = mustCall(t, 2, "--json", "approval", "verify", "3", "4")
	if code, _ := errorReason(t, doc); code != "config_invalid" {
		t.Fatalf("verify code %q", code)
	}
}

func TestIncomingWakeupIsNativeAgain(t *testing.T) {
	_, dbPath := settingEnv(t)
	doc := mustCall(t, 0, "--json", "wakeup", "incoming", "state")
	if data := dataOf(t, doc); data["setting"] != true || data["active"] != true {
		t.Fatalf("%+v", data)
	}
	doc = mustCall(t, 3, "--json", "wakeup", "incoming", "disable")
	if code, _ := errorReason(t, doc); code != "approval_missing" {
		t.Fatalf("code %q", code)
	}
	doc = mustCall(t, 0, "--json", "wakeup", "incoming", "disable", "--approval", "oral")
	if data := dataOf(t, doc); data["setting"] != false || data["active"] != false {
		t.Fatalf("%+v", data)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM reglage WHERE cle='reveil_message_entrant' AND valeur='0'"); n != 1 {
		t.Fatalf("setting row: %d", n)
	}
	mustCall(t, 2, "--json", "wakeup", "incoming", "sometimes")
}

func TestMandateSetActivatesOnADeclaredApprovalAndJournalsEverything(t *testing.T) {
	_, dbPath := settingEnv(t)
	doc := mustCall(t, 0, "--json", "mandate", "set", "--title", "Status replies", "--send", "auto",
		"--channel-type", "notes", "--approval", "oral, 07/12", "--commitment")
	data := dataOf(t, doc)
	mandate, _ := data["mandate"].(map[string]any)
	if data["active"] != true || mandate["state"] != "active" || mandate["approval_id"] != float64(1) {
		t.Fatalf("%+v", data)
	}
	lines, _ := mandate["lines"].([]any)
	states, _ := mandate["states"].([]any)
	if len(lines) != 1 || len(states) != 2 {
		t.Fatalf("lines %v states %v", lines, states)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM historique WHERE table_nom='mandat' AND ligne_id=1"); n != 11 {
		t.Fatalf("nine traced fields and two activation changes: %d", n)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM historique WHERE table_nom='regle_mode' AND parole_id=1"); n != 10 {
		t.Fatalf("ten traced line fields: %d", n)
	}
}

func TestMandateSetRefusalsWriteNothing(t *testing.T) {
	_, dbPath := settingEnv(t)
	cases := []struct {
		argv []string
		exit int
		code string
	}{
		{[]string{"--title", "T"}, 2, "usage"},
		{[]string{"--title", "T", "--mark", "ninja"}, 2, "usage"},
		{[]string{"--title", "T", "--send", "auto"}, 2, "usage"},
		{[]string{"--title", "T", "--send", "auto", "--person", "nobody"}, 5, "not_found"},
		{[]string{"--title", "T", "--send", "never", "--expires-at", "soon"}, 2, "usage"},
		{[]string{"--title", "T", "--send", "never", "--origin", "owner"}, 2, "usage"},
		{[]string{"--title", "T", "--line", "send=auto"}, 2, "usage"},
		{[]string{"--title", "T", "--send", "never", "--approval", " "}, 3, "approval_missing"},
	}
	for _, c := range cases {
		doc := mustCall(t, c.exit, append([]string{"--json", "mandate", "set"}, c.argv...)...)
		code, reason := errorReason(t, doc)
		if code != c.code {
			t.Errorf("%v: %q", c.argv, code)
		}
		if len(c.argv) >= 4 && c.argv[2] == "--line" && c.argv[3] == "send=auto" &&
			!strings.Contains(reason, "automatic sending needs a scope") {
			t.Errorf("send=auto refusal %q must require a scope, not fail on key lookup", reason)
		}
	}
	if _, stderr, code := call(t, "--json", "mandate", "set", "--title", "T", "--line", "canal=1"); code != 2 || stderr != "" { //nolint:misspell // the old internal key, refused
		t.Fatalf("an internal key is refused by the parser: %d", code)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM mandat"); n != 0 {
		t.Fatalf("nothing written: %d", n)
	}
}

func TestMandateSetLineEnglishKeysEndToEnd(t *testing.T) {
	_, dbPath := settingEnv(t)
	doc := mustCall(t, 0, "--json", "mandate", "set", "--title", "T",
		"--line", "channel-type=one_on_one_chat;send=auto;mark=ninja")
	mandate, _ := dataOf(t, doc)["mandate"].(map[string]any)
	lines, _ := mandate["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("lines %+v", mandate)
	}
	line, _ := lines[0].(map[string]any)
	if line["channel_type"] != "one_on_one_chat" || line["send"] != "auto" || line["mark"] != "ninja" {
		t.Fatalf("unexpected channel-type line: %+v", line)
	}
	if n := writeCount(t, dbPath,
		"SELECT COUNT(*) FROM regle_mode WHERE mandat_id=1 AND canal_type='chat_1a1' AND envoi='auto' AND marque='ninja'"); n != 1 {
		t.Fatalf("channel-type row: %d", n)
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(),
		"INSERT INTO personne (slug, nom) VALUES (?, ?)", "alice", "Alice Example"); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()

	doc = mustCall(t, 0, "--json", "mandate", "set", "--title", "Person rule",
		"--line", "person=alice;send=proposal;mark=marked;marked-text=Agent")
	mandate, _ = dataOf(t, doc)["mandate"].(map[string]any)
	lines, _ = mandate["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("person lines %+v", mandate)
	}
	line, _ = lines[0].(map[string]any)
	if line["person_id"] != float64(1) || line["send"] != "proposal" || line["mark"] != "marked" || line["marked_text"] != "Agent" {
		t.Fatalf("unexpected person line: %+v", line)
	}
	if n := writeCount(t, dbPath,
		"SELECT COUNT(*) FROM regle_mode WHERE mandat_id=2 AND personne_id=1 AND envoi='proposition' AND marque='marquee' AND texte_marque='Agent'"); n != 1 {
		t.Fatalf("person row: %d", n)
	}
}

func TestMandateDecisionsFollowTheStates(t *testing.T) {
	_, dbPath := settingEnv(t)
	mustCall(t, 0, "--json", "mandate", "set", "--title", "T", "--send", "auto", "--channel-type", "one_on_one_chat")
	doc := mustCall(t, 5, "--json", "mandate", "confirm", "9", "--approval", "yes")
	if code, _ := errorReason(t, doc); code != "mandate_not_found" {
		t.Fatalf("code %q", code)
	}
	doc = mustCall(t, 6, "--json", "mandate", "review", "1", "--approval", "yes")
	if code, _ := errorReason(t, doc); code != "state_conflict" {
		t.Fatalf("review a proposed mandate: %q", code)
	}
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM parole"); n != 0 {
		t.Fatalf("a state conflict is refused before the approval is recorded: %d", n)
	}
	doc = mustCall(t, 0, "--json", "mandate", "confirm", "1", "--approval", "yes")
	mandate, _ := dataOf(t, doc)["mandate"].(map[string]any)
	if mandate["state"] != "active" {
		t.Fatalf("%+v", mandate)
	}
	mustCall(t, 6, "--json", "mandate", "refuse", "1", "--approval", "no")
	mustCall(t, 0, "--json", "mandate", "review", "1", "--approval", "kept", "--remark", "fine")
	if n := writeCount(t, dbPath, "SELECT COUNT(*) FROM mandat_etat WHERE mandat_id=1 AND raison='review: kept — fine'"); n != 1 {
		t.Fatalf("review reason: %d", n)
	}
	doc = mustCall(t, 5, "--json", "mandate", "topics", "1", "--topic", "1", "--approval", "x")
	if code, _ := errorReason(t, doc); code != "not_found" {
		t.Fatalf("unknown topic: %q", code)
	}
	mustCall(t, 0, "--json", "mandate", "revoke", "1", "--approval", "stop")
	mustCall(t, 6, "--json", "mandate", "revoke", "1", "--approval", "stop")
}

func TestBackupIsOwnerOnlyCheckedAndRotated(t *testing.T) {
	dir, _ := settingEnv(t)
	mustCall(t, 0, "--json", "setting", "list")
	folder := filepath.Join(dir, "copies")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"assistant-20200101-0000.db", "assistant-20200101-0100.db", "unrelated.txt"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	doc := mustCall(t, 0, "--json", "backup", "--dir", folder, "--keep", "1")
	data := dataOf(t, doc)
	path, _ := data["path"].(string)
	if data["integrity"] != "ok" || !strings.HasPrefix(filepath.Base(path), "assistant-") {
		t.Fatalf("%+v", data)
	}
	deleted, _ := data["deleted"].([]any)
	kept, _ := data["kept"].([]any)
	if len(deleted) != 1 || deleted[0] != "assistant-20200101-0100.db" || len(kept) != 2 {
		t.Fatalf("rotation: kept %v deleted %v", kept, deleted)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(folder, "unrelated.txt")); err != nil {
		t.Fatal("a stranger file is never removed")
	}
	copyDB, err := store.OpenDepot(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	_ = copyDB.Close()
	mustCall(t, 2, "--json", "backup", "--keep", "many")
}

func TestBackupOfAMissingFolderParentIsAUsageError(t *testing.T) {
	dir, _ := settingEnv(t)
	mustCall(t, 0, "--json", "setting", "list")
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	doc := mustCall(t, 2, "--json", "backup", "--dir", filepath.Join(blocker, "sub"))
	if code, reason := errorReason(t, doc); code != "usage" || !strings.Contains(reason, "cannot create the backup folder") {
		t.Fatalf("%q %q", code, reason)
	}
}
