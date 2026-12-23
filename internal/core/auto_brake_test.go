// The brake of the automatic sends, weighed again where a send is reserved. No test opens a database.

package core

import (
	"errors"
	"testing"
)

func TestTheBrakeAtTheReservation(t *testing.T) {
	tr := testTranslator(t)
	id := int64(3)
	active := &MandateEvidence{State: MandateStateActive}
	cases := []struct {
		name  string
		facts BrakeFacts
		codes []string
		app   string
	}{
		{"nothing moved", BrakeFacts{MandateID: &id, Mandate: active}, nil, ""},
		{"no mandate named", BrakeFacts{}, nil, ""},
		{"global switch", BrakeFacts{Suspension: AutoSuspension{Global: true}}, []string{CodeAutoSuspended}, ""},
		{"key switch", BrakeFacts{Suspension: AutoSuspension{Key: true}}, []string{CodeAutoSuspended}, ""},
		{"mandate gone", BrakeFacts{MandateID: &id}, []string{CodeInactiveMandate}, ""},
		{"mandate revoked", BrakeFacts{MandateID: &id, Mandate: &MandateEvidence{State: "revoque"}},
			[]string{CodeInactiveMandate}, ""},
		{"mandate ended", BrakeFacts{MandateID: &id, Mandate: &MandateEvidence{State: MandateStateActive,
			ExpiresAt: "2026-01-01T00:00:00Z"}}, []string{CodeInactiveMandate}, ""},
		{"suspended and revoked", BrakeFacts{Suspension: AutoSuspension{Global: true}, MandateID: &id},
			[]string{CodeAutoSuspended, CodeInactiveMandate}, ""},
		{"key revoked", BrakeFacts{KeyRevoked: true, MandateID: &id, Mandate: active}, nil, codeClientKeyInvalid},
	}
	for _, c := range cases {
		c.facts.Now, c.facts.InactiveKey = "2026-06-01T00:00:00Z", "regles.mandat_inactif"
		err := BrakeRefusal(c.facts, tr)
		var refusals *RefusalsError
		var app *AppError
		switch {
		case c.app != "":
			if !errors.As(err, &app) || app.Code != c.app {
				t.Errorf("%s: got %v", c.name, err)
			}
		case c.codes == nil:
			if err != nil {
				t.Errorf("%s: got %v", c.name, err)
			}
		case !errors.As(err, &refusals) || len(refusals.Refusals) != len(c.codes):
			t.Errorf("%s: got %v", c.name, err)
		default:
			for i, code := range c.codes {
				if refusals.Refusals[i].Code != code {
					t.Errorf("%s: got %s", c.name, refusals.Refusals[i].Code)
				}
			}
		}
	}
}
