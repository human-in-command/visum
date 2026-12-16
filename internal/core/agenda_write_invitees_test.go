package core

import (
	"slices"
	"testing"
)

func TestResolveInvitees(t *testing.T) {
	tr := mustTranslator(t, "en")
	got := ResolveInvitees([]string{"B@x.example", "a@x.example", "me@x.example", "a@x.example"}, []string{"b@x.example", "z@y.example"}, []string{"Me@x.example"}, tr)
	want := []CalendarInvitee{{"a@x.example", InviteeRequired}, {"b@x.example", InviteeRequired}, {"z@y.example", InviteeOptional}}
	if !slices.Equal(got.Invitees, want) || len(got.Errors) != 0 || len(got.Removed) != 2 {
		t.Errorf("invitees %+v", got)
	}
	for name, c := range map[string]struct{ required, optional []string }{
		"nobody":                     {},
		"the owner alone":            {required: []string{"me@x.example"}},
		"address that does not read": {required: []string{"a@x.example", "nope"}},
		"blank address":              {required: []string{"a@x.example"}, optional: []string{"\u00a0"}},
	} {
		got := ResolveInvitees(c.required, c.optional, []string{"me@x.example"}, tr)
		if len(got.Errors) != 1 {
			t.Errorf("%s: %+v", name, got)
		}
		for _, text := range append(got.Errors, got.Removed...) {
			checkSentence(t, name, text)
		}
	}
}

func TestInviteesOutside(t *testing.T) {
	ida, lou, odd := CalendarInvitee{"ida@x.example", InviteeRequired}, CalendarInvitee{"lou@sub.x.example", InviteeRequired}, CalendarInvitee{"odd", InviteeOptional}
	domains := DomainsOf([]string{"Me@X.example", "me@x.example", "nope"})
	if !slices.Equal(domains, []string{"x.example"}) {
		t.Errorf("domains %q", domains)
	}
	for _, c := range []struct {
		name    string
		domains []string
		want    []CalendarInvitee
	}{
		{"known domain", domains, []CalendarInvitee{lou, odd}},
		{"domain with its sign", []string{" @X.example"}, []CalendarInvitee{lou, odd}},
		{"no domain", nil, []CalendarInvitee{ida, lou, odd}},
		{"blank domain", []string{"", "@"}, []CalendarInvitee{ida, lou, odd}},
	} {
		if got := InviteesOutside([]CalendarInvitee{ida, lou, odd}, c.domains); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestCompareInvitees(t *testing.T) {
	ida, zoe := CalendarInvitee{"ida@x.example", InviteeRequired}, CalendarInvitee{"zoe@x.example", InviteeRequired}
	optional := CalendarInvitee{"ida@x.example", InviteeOptional}
	if extra, missing := CompareInvitees([]CalendarInvitee{ida, zoe}, []CalendarInvitee{zoe, ida}); len(extra) != 0 || len(missing) != 0 {
		t.Errorf("the same invitees differ: %v, %v", extra, missing)
	}
	extra, missing := CompareInvitees([]CalendarInvitee{ida}, []CalendarInvitee{optional, zoe})
	if !slices.Equal(extra, []CalendarInvitee{zoe, optional}) || !slices.Equal(missing, []CalendarInvitee{ida}) {
		t.Errorf("extra %v, missing %v", extra, missing)
	}
}
