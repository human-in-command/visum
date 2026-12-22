package gmail

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func markingAccount(t *testing.T, granted []string, answers ...reply) (*testAccount, *fakeGoogle) {
	t.Helper()
	google := &fakeGoogle{answers: answers}
	token := stored(time.Hour)
	token.Scope = strings.Join(granted, " ")
	return openAccount(t, google, &token, application()), google
}

func setStar(t *testing.T, account *testAccount, authorized, clear bool) (core.MarkReceipt, error) {
	t.Helper()
	var authorization core.WriteAuthorization
	if authorized {
		tr, err := core.NewTranslator("en")
		if err != nil {
			t.Fatal(err)
		}
		if authorization, err = core.AuthorizeMark(1, Name, "m1", tr); err != nil {
			t.Fatal(err)
		}
	}
	return account.SetMark(context.Background(), authorization,
		core.MarkWrite{MessageRef: "m1", Kind: core.MarkStar, Clear: clear})
}

func withModify() []string { return append(slices.Clone(defaultScopes), scopeModify) }

func TestSetMarkRefusesWithoutAuthorizationOrRight(t *testing.T) {
	account, google := markingAccount(t, withModify())
	_, err := setStar(t, account, false, false)
	var refusal *core.RefusalsError
	if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
		t.Errorf("no authorization: %v", err)
	}
	narrow, silent := markingAccount(t, defaultScopes)
	if _, err := setStar(t, narrow, true, false); !core.IsAuthFailure(err) {
		t.Errorf("no gmail.modify: %v", err)
	}
	if len(google.asked)+len(silent.asked) != 0 {
		t.Error("a refused mark reached Google")
	}
}

func TestSetMarkStarsOnlyWhenTheLabelDiffers(t *testing.T) {
	plain := reply{status: 200, body: `{"id":"m1","labelIds":["INBOX"]}`}
	starred := reply{status: 200, body: `{"id":"m1","labelIds":["INBOX","STARRED"]}`}
	done := reply{status: 200, body: `{"id":"m1"}`}
	for name, c := range map[string]struct {
		read    reply
		clear   bool
		already bool
		body    string
	}{
		"set":           {read: plain, body: `{"addLabelIds":["STARRED"]}`},
		"owner's":       {read: starred, already: true},
		"remove":        {read: starred, clear: true, body: `{"removeLabelIds":["STARRED"]}`},
		"already unset": {read: plain, clear: true, already: true},
	} {
		account, google := markingAccount(t, withModify(), c.read, done)
		receipt, err := setStar(t, account, true, c.clear)
		if err != nil || receipt.Already != c.already {
			t.Errorf("%s: %+v %v", name, receipt, err)
			continue
		}
		if c.body == "" {
			if len(google.asked) != 1 {
				t.Errorf("%s: %d requests", name, len(google.asked))
			}
			continue
		}
		if len(google.asked) != 2 {
			t.Fatalf("%s: %d requests", name, len(google.asked))
		}
		write := google.asked[1]
		if write.method != "POST" || write.address != gmailRoot+"/messages/m1/modify" || write.body != c.body {
			t.Errorf("%s: %s %s %s", name, write.method, write.address, write.body)
		}
	}
}

func TestSignInAsksTheWiderRightOnlyWhenMarking(t *testing.T) {
	account, _ := markingAccount(t, defaultScopes)
	if slices.Contains(account.scopes(), scopeModify) {
		t.Error("asked without marking")
	}
	account.AskMarkRight()
	address := authorizationURL(testClientID, "http://127.0.0.1:1/", "s", "v", account.scopes())
	if !strings.Contains(address, "gmail.modify") || slices.Contains(defaultScopes, scopeModify) {
		t.Error(address)
	}
}
