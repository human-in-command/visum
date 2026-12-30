package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func sealedRecipientNative(t *testing.T, reach *core.Reach) nativeRead {
	t.Helper()
	ctx := context.Background()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenDepot(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		for _, statement := range []string{
			"INSERT INTO personne (id, slug, nom, scelle_le) VALUES (1,'open-person','Open Person',NULL), (2,'closed-person','Closed Person','2026-10-01T08:00:00Z')",
			"INSERT INTO personne_alias (personne_id, alias, alias_normalise) VALUES (2,'C. Person','c person')",                                                                                                     //nolint:misspell // stored names
			"INSERT INTO identite (personne_id, systeme, type, valeur, valide_du) VALUES (1,'demo','mail','open@example.com','2026-01-01T08:00:00Z'), (2,'demo','mail','closed@example.com','2026-01-01T08:00:00Z')", //nolint:misspell // stored names
		} {
			if _, err := ops.Exec(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetReach(ctx, reach, false); err != nil {
		t.Fatal(err)
	}
	return nativeRead{db: db, now: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		rt: runtimeConfig{tr: tr, loc: time.UTC, lang: core.LangEnglish}}
}

func mailToSeveral() core.SourceMessage {
	return core.SourceMessage{Ref: "ref-1", Author: core.SourcePerson{Name: "Open Person", Mail: "open@example.com"},
		Subject: "Plan", Body: "Hello", Recipients: []core.SourceRecipient{
			{Name: "Third Person", Mail: "third@example.com", Role: "to"},
			{Name: "Closed Person", Mail: "Closed@Example.com", Role: "to"},
			{Name: "closed person", Role: "cc"},
			{Name: "C. Person", Role: "bcc"},
			{Name: "Unaddressed Guest", Role: "cc"},
		}}
}

func assertRecipientsShown(t *testing.T, text string, warned, reached bool) {
	t.Helper()
	for _, want := range []string{"third@example.com", "Unaddressed Guest"} {
		if !strings.Contains(text, want) {
			t.Errorf("misses %q: %s", want, text)
		}
	}
	lower := strings.ToLower(text)
	for _, name := range []string{"closed@example.com", "closed person", "c. person"} {
		if strings.Contains(lower, name) == reached {
			t.Errorf("%q shown: %v: %s", name, !reached, text)
		}
	}
	if warned != reached {
		t.Errorf("warned: %v, want %v", warned, reached)
	}
}

func TestSourceReadsLeaveOutASealedRecipientUnderAReach(t *testing.T) {
	for name, reach := range map[string]*core.Reach{"without a reach": nil, "with a reach": {}} {
		t.Run(name, func(t *testing.T) {
			native := sealedRecipientNative(t, reach)
			notShown := native.rt.tr.T("msg.sealed.participant_not_shown")

			var out, errs bytes.Buffer
			code := mailThreadAnswer(context.Background(), native, "mail fil", 1, "demo", //nolint:misspell // internal command name
				[]core.SourceMessage{mailToSeveral()}, true, &out, &errs)
			if code != 0 {
				t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
			}
			assertRecipientsShown(t, out.String(), strings.Contains(out.String(), notShown), reach != nil)

			value, warnings, err := messageFreshShown(context.Background(), native, mailToSeveral(), "Hello")
			if err != nil {
				t.Fatal(err)
			}
			text, err := core.EncodeJSON(core.Translate(value, native.rt.tr), false)
			if err != nil {
				t.Fatal(err)
			}
			assertRecipientsShown(t, text, len(warnings) == 1 && warnings[0] == notShown, reach != nil)
		})
	}
}

func TestSourceReadsSayNothingWhenEveryRecipientIsShown(t *testing.T) {
	native := sealedRecipientNative(t, &core.Reach{})
	mail := mailToSeveral()
	mail.Recipients = mail.Recipients[:1]
	shown, warnings, err := shownSourceRecipients(context.Background(), native, []core.SourceMessage{mail})
	if err != nil || len(warnings) != 0 || len(shown) != 1 || len(shown[0].Recipients) != 1 {
		t.Fatalf("shown %+v, warnings %v (%v)", shown, warnings, err)
	}
}
