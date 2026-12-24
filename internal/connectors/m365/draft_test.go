// A draft left in the mailbox, and an account without keys that writes as it always did. Pure: the answers of Graph
// are given, and nothing is sent.

package m365

import (
	"context"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// draftingAccount is a connected account whose configuration holds the keys given.
func draftingAccount(t *testing.T, keys string, answers ...reply) (*account, *microsoft) {
	t.Helper()
	opened, provider := writing(t, answers...)
	opened.environment.Config = levelled(t, keys).environment.Config
	return opened, provider
}

func TestADraftStaysInTheMailboxAndNothingIsSent(t *testing.T) {
	const created, path = `{"id":"draft-1"}`, "/me/messages/draft-1"
	opened, provider := draftingAccount(t, "mail = draft\n", answer(201, created), answer(200, draftToAlex),
		answer(200, noFile))
	mail := simpleMail()
	mail.DraftOnly = true
	receipt, err := opened.WriteMail(context.Background(),
		permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), mail)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.DraftRef != "draft-1" || receipt.Status != 201 || receipt.Verified.Recipients.To[0] != "alex@example.com" {
		t.Errorf("got %+v", receipt)
	}
	expectAsked(t, provider, "POST /me/messages", "GET "+path, "GET "+path+"/attachments")
}

func TestADraftThatDiffersIsTakenAway(t *testing.T) {
	const created, path = `{"id":"draft-1"}`, "/me/messages/draft-1"
	opened, provider := draftingAccount(t, "mail = draft\n", answer(201, created), answer(200, draftToKim),
		answer(200, noFile), answer(204, ""))
	mail := simpleMail()
	mail.DraftOnly = true
	if _, err := opened.WriteMail(context.Background(),
		permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), mail); err == nil {
		t.Fatal("a draft that differs is kept")
	}
	expectAsked(t, provider, "POST /me/messages", "GET "+path, "GET "+path+"/attachments", "DELETE "+path)
}

func TestWithoutADraftASendAboveTheLevelAsksNothing(t *testing.T) {
	opened, provider := draftingAccount(t, "mail = draft\n")
	_, err := opened.WriteMail(context.Background(),
		permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), simpleMail())
	refusedByLevel(t, "send", err)
	expectAsked(t, provider)
}

// An account whose section has no key sends as before: the same requests, the send included.
func TestAnAccountWithoutKeysSendsAsBefore(t *testing.T) {
	const created, path = `{"id":"draft-1"}`, "/me/messages/draft-1"
	opened, provider := draftingAccount(t, "envoi_mode = brouillon\n", answer(201, created), answer(200, draftToAlex),
		answer(200, noFile), answer(202, ""))
	if _, err := opened.WriteMail(context.Background(),
		permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), simpleMail()); err != nil {
		t.Fatal(err)
	}
	expectAsked(t, provider, "POST /me/messages", "GET "+path, "GET "+path+"/attachments", "POST "+path+"/send")
}
