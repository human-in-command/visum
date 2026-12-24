// Pure tests of `client-key can` (#913): the verdicts read the command table, on a table of their own and on the real
// one.

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestKeyVerdictsReadTheTable(t *testing.T) {
	table := []commandDescriptor{
		{path: "a read", class: core.ClassRead, reach: true, forms: map[string]core.CommandClass{"--far": core.ClassDraft}},
		{path: "a write", class: core.ClassDraft, reachWrite: true},
		{path: "b whole", class: core.ClassRead},
		{path: "b close", class: core.ClassRead, reach: true, ownPath: true},
		{path: "help", class: core.ClassRead},
	}
	lines := func(key keyProfile) string {
		var out []string
		for _, v := range keyVerdicts(table, key) {
			out = append(out, v.command+"="+strings.Join(v.why, "+")+v.needs)
		}
		return strings.Join(out, " | ")
	}
	for _, c := range []struct {
		key  keyProfile
		want string
	}{
		{keyProfile{role: core.RoleDrafter},
			"a read= | a write= | b close= | b whole="},
		{keyProfile{role: core.RoleReader},
			"a read= | a read --far=roledrafter | a write=roledrafter | b close= | b whole="},
		{keyProfile{role: core.RoleReader, limited: true},
			"a read= | a read --far=role+reachdrafter | a write=roledrafter | b close=subscription | b whole=reach"},
		{keyProfile{role: core.RoleDrafter, limited: true, subscribed: true},
			"a read= | a read --far=reach | a write= | b close= | b whole=reach"},
	} {
		if got := lines(c.key); got != c.want {
			t.Errorf("%+v:\n got %s\nwant %s", c.key, got, c.want)
		}
	}
}

func TestEveryCommandJudgedHasAVerdict(t *testing.T) {
	verdicts := keyVerdicts(commandTable(), keyProfile{role: core.RoleAdmin})
	var judged []string
	for _, v := range verdicts {
		judged = append(judged, v.command)
	}
	for _, d := range commandTable() {
		if d.verb != nil && !slices.Contains(judged, d.path) {
			t.Errorf("%q has no verdict", d.path)
		}
	}
	own := keyVerdicts(commandTable(), keyProfile{role: core.RoleReader, limited: true})
	if !slices.ContainsFunc(own, func(v keyVerdict) bool { return v.command == "client-key can" && len(v.why) == 0 }) {
		t.Error("a reader with a reach must be able to ask what it may run")
	}
}

func TestCheckpointCloseNeedsItsOwnSubscription(t *testing.T) {
	for _, checkpoints := range []bool{false, true} {
		key := keyProfile{role: core.RoleDrafter, limited: true, subscribed: true, checkpoints: checkpoints}
		for _, v := range keyVerdicts(commandTable(), key) {
			if v.command == "checkpoint close" && (len(v.why) == 0) != checkpoints {
				t.Errorf("checkpoints %v: refused for %v", checkpoints, v.why)
			}
		}
	}
}

func TestByObject(t *testing.T) {
	got := strings.Join(byObject([]string{"agenda block link", "agenda list", "brief", "case show"}), " / ")
	if want := "agenda: block link, list / brief / case: show"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
