package m365

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func marked(t *testing.T, ref string) core.WriteAuthorization {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	authorization, err := core.AuthorizeMark(1, Name, ref, tr)
	if err != nil {
		t.Fatal(err)
	}
	return authorization
}

func TestSetMarkRefusesWithoutAnAuthorizationOfActionMark(t *testing.T) {
	opened, provider := writing(t)
	for name, authorization := range map[string]core.WriteAuthorization{
		"none":         {},
		"other action": permitted(t, core.PreflightActionMail, "mail-1="),
		"other mail":   marked(t, "mail-2="),
	} {
		_, err := opened.SetMark(context.Background(), authorization,
			core.MarkWrite{MessageRef: "mail-1=", Kind: core.MarkFlag})
		var refusal *core.RefusalsError
		if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
			t.Errorf("%s: %v", name, err)
		}
	}
	expectAsked(t, provider)
}

func TestSetMarkReadsThenWritesTheFlag(t *testing.T) {
	for name, c := range map[string]struct {
		current string
		clear   bool
		body    string // "" when nothing is written
	}{
		"set":                    {"notFlagged", false, `{"flag":{"flagStatus":"flagged"}}`},
		"the owner flagged it":   {"flagged", false, ""},
		"the owner completed it": {"complete", false, ""},
		"remove":                 {"flagged", true, `{"flag":{"flagStatus":"notFlagged"}}`},
		"already removed":        {"notFlagged", true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			answers := []reply{answer(http.StatusOK, `{"id":"mail-1=","flag":{"flagStatus":"`+c.current+`"}}`)}
			want := []string{"GET /me/messages/mail-1%3D"}
			if c.body != "" {
				answers = append(answers, answer(http.StatusOK, `{"id":"mail-1="}`))
				want = append(want, "PATCH /me/messages/mail-1%3D")
			}
			opened, provider := writing(t, answers...)
			receipt, err := opened.SetMark(context.Background(), marked(t, "mail-1="),
				core.MarkWrite{MessageRef: "mail-1=", Kind: core.MarkFlag, Clear: c.clear})
			if err != nil || receipt.Already != (c.body == "") {
				t.Fatalf("got %+v %v", receipt, err)
			}
			expectAsked(t, provider, want...)
			if c.body != "" && provider.asked[1].body != c.body {
				t.Errorf("body %q", provider.asked[1].body)
			}
		})
	}
}

func TestSetMarkAServerErrorIsUncertain(t *testing.T) {
	opened, _ := writing(t, answer(http.StatusOK, `{"id":"mail-1=","flag":{"flagStatus":"notFlagged"}}`),
		answer(http.StatusServiceUnavailable, `{}`))
	_, err := opened.SetMark(context.Background(), marked(t, "mail-1="),
		core.MarkWrite{MessageRef: "mail-1=", Kind: core.MarkFlag})
	if !core.WriteMayHaveLeft(err) {
		t.Errorf("got %v", err)
	}
}
