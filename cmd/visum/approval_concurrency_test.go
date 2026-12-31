package main

import (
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
