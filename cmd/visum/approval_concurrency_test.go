package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func approvalTestEnv(t *testing.T) string {
	t.Helper()
	dir, _ := demoEnv(t)
	trial := filepath.Join(dir, "trial")
	setupCall(t, "--json", "demo", "--dir", trial)
	conf := filepath.Join(dir, "visum.ini")
	if err := os.WriteFile(conf, []byte("[approval]\nverify = notes\n[connecteur]\nmodule = demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANT_CONF", conf)
	t.Setenv("ASSISTANT_DB", filepath.Join(trial, "demo.db"))
	db, err := store.OpenDepot(context.Background(), filepath.Join(trial, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.SetSetting(context.Background(), demoMarkerKey, "0", "code", 0); err != nil {
		t.Fatal(err)
	}
	return dir
}

func setupCall(t *testing.T, argv ...string) {
	t.Helper()
	if stdout, stderr, code := call(t, argv...); code != 0 {
		t.Fatalf("%v: exit %d, %s%s", argv, code, stderr, stdout)
	}
}

func useOneApprovalTwice(t *testing.T, commands [2][]string) {
	t.Helper()
	var (
		wg    sync.WaitGroup
		start = make(chan struct{})
		codes [2]int
		outs  [2]bytes.Buffer
	)
	for i, argv := range commands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var errs bytes.Buffer
			<-start
			codes[i] = run(argv, &outs[i], &errs)
		}()
	}
	close(start)
	wg.Wait()
	winner := 0
	if codes[0] != 0 {
		winner = 1
	}
	if codes[winner] != 0 || codes[1-winner] != 3 {
		t.Fatalf("exits %v:\n%s\n%s", codes, outs[0].String(), outs[1].String())
	}
	refused, _ := decodeEnvelope(t, outs[1-winner].String())["error"].(map[string]any)
	if refused["code"] != "approval_already_used" {
		t.Fatalf("refusal: %v", refused)
	}
}

func TestProposalDecideSpendsAnApprovalOnce(t *testing.T) {
	approvalTestEnv(t)
	setupCall(t, "--json", "propose", "43", "--text", "Second question", "--judgment", "no", "--reason", "test")
	dateApprovalAfterTheQuestions(t)
	decide := func(id string) []string {
		return []string{"--json", "proposal", "decide", id, "--answer", "validated_as_is", "--approval", "notes 108"}
	}
	useOneApprovalTwice(t, [2][]string{decide("1"), decide("2")})
}

func dateApprovalAfterTheQuestions(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenDepot(ctx, os.Getenv("ASSISTANT_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		_, err := ops.Exec(ctx, "UPDATE message SET recu_le=? WHERE id=?",
			core.ToUTCISO(time.Now().Add(time.Minute)), demoApprovalMessageID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMailSendSpendsAnApprovalOnce(t *testing.T) {
	approvalTestEnv(t)
	dir := t.TempDir()
	var sends [2][]string
	for i, name := range []string{"one", "two"} {
		body := filepath.Join(dir, name+".txt")
		if err := os.WriteFile(body, []byte("Hello "+name), 0o600); err != nil {
			t.Fatal(err)
		}
		to, reference := name+"@example.com", "PF-"+string(rune('1'+i))
		setupCall(t, "--json", "preflight", "open", "--action", "mail", "--mail-operation", "create", "--to", to,
			"--topic", "test", "--commitment", "no")
		setupCall(t, "--json", "preflight", "confirm", reference, "--subject", name, "--file", body)
		sends[i] = []string{"--json", "mail", "create", "--to", to, "--subject", name, "--file", body,
			"--preflight", reference, "--approval", "notes 108"}
	}
	useOneApprovalTwice(t, sends)
}

func TestApprovalIsReservedBeforeAnythingIsWritten(t *testing.T) {
	approvalTestEnv(t)
	dateApprovalAfterTheQuestions(t)
	ctx := context.Background()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	var (
		wg    sync.WaitGroup
		start = make(chan struct{})
		errs  [2]error
	)
	for i := range errs {
		db, err := store.OpenDepot(ctx, os.Getenv("ASSISTANT_DB"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = db.CheckNotesApproval(ctx, "108", core.ToUTCISO(time.Now()), tr)
		}()
	}
	close(start)
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !store.IsApprovalRefusal(errors.Join(errs[0], errs[1])) {
		t.Fatalf("exactly one reservation must pass: %v / %v", errs[0], errs[1])
	}
}
