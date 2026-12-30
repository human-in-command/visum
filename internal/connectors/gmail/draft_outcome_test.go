package gmail

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestCreateDraftKeepsAnUncertainOutcome(t *testing.T) {
	auth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	for name, tc := range map[string]struct {
		status    int
		code      string
		uncertain bool
	}{
		"server error": {http.StatusServiceUnavailable, core.CodeWriteUncertain, true},
		"refusal":      {http.StatusForbidden, core.CodeExternal, false},
		"unauthorized": {http.StatusUnauthorized, core.CodeAuthRequired, false},
	} {
		t.Run(name, func(t *testing.T) {
			acc, google := writingAccount(t, true, answer(tc.status, `{}`))
			_, err := acc.WriteMail(context.Background(), auth, simpleMailWrite())
			failure := failureOf(t, err)
			if failure.Code != tc.code || core.WriteMayHaveLeft(err) != tc.uncertain {
				t.Fatalf("got %+v", failure)
			}
			if got := askedMethods(google); !slices.Equal(got, []string{"POST /drafts"}) {
				t.Fatalf("asked %v", got)
			}
		})
	}
}

func TestCreateDraftWithoutAnIDIsUncertain(t *testing.T) {
	auth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	acc, google := writingAccount(t, true, answer(http.StatusOK, `{}`))
	_, err := acc.WriteMail(context.Background(), auth, simpleMailWrite())
	if failure := failureOf(t, err); failure.Code != core.CodeWriteUncertain || !core.WriteMayHaveLeft(err) {
		t.Fatalf("got %+v", failure)
	}
	if got := askedMethods(google); !slices.Equal(got, []string{"POST /drafts"}) {
		t.Fatalf("asked %v", got)
	}
}
