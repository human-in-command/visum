// Pure tests of the migration registry: the chain built from the released steps and the registrations, its check
// (no gap, no duplicate, nothing at or below BaseVersion) and LatestVersion. None opens a database.

package store

import (
	"strings"
	"testing"
)

// noopStep is a step with something to apply, for the chain tests: it is never run.
func noopStep(version int64) migrationStep {
	return migrationStep{version, execScript("")}
}

func TestCheckChainAcceptsTheShippedChain(t *testing.T) {
	if err := checkChain(chain); err != nil {
		t.Errorf("the shipped chain is refused: %v", err)
	}
}

func TestCheckChainRefusesAGap(t *testing.T) {
	steps := []migrationStep{noopStep(24), noopStep(25), noopStep(27)}
	err := checkChain(steps)
	if err == nil || !strings.Contains(err.Error(), "migration 26 is missing") {
		t.Errorf("a gap at 26: got %v", err)
	}
}

func TestCheckChainRefusesADuplicate(t *testing.T) {
	steps := []migrationStep{noopStep(24), noopStep(25), noopStep(25), noopStep(26)}
	err := checkChain(steps)
	if err == nil || !strings.Contains(err.Error(), "migration 25 is registered twice") {
		t.Errorf("a duplicate of 25: got %v", err)
	}
}

func TestCheckChainRefusesAVersionAtOrBelowBase(t *testing.T) {
	for _, version := range []int64{BaseVersion, BaseVersion - 1, 0} {
		steps := []migrationStep{noopStep(version), noopStep(24)}
		if err := checkChain(steps); err == nil {
			t.Errorf("a step %d at or below BaseVersion is accepted", version)
		}
	}
}

func TestCheckChainRefusesAStepWithNothingToApply(t *testing.T) {
	steps := []migrationStep{noopStep(24), {25, nil}}
	if err := checkChain(steps); err == nil {
		t.Error("a step with no apply function is accepted")
	}
}

func TestCheckChainAcceptsAnEmptyChain(t *testing.T) {
	if err := checkChain(nil); err != nil {
		t.Errorf("an empty chain is refused: %v", err)
	}
}

func TestSortedChainOrdersByVersionWithoutTouchingItsInput(t *testing.T) {
	in := []migrationStep{noopStep(26), noopStep(24), noopStep(25)}
	got := sortedChain(in)
	for i, want := range []int64{24, 25, 26} {
		if got[i].version != want {
			t.Errorf("position %d: version %d, want %d", i, got[i].version, want)
		}
	}
	if in[0].version != 26 {
		t.Errorf("the input was reordered: first version %d", in[0].version)
	}
}

// TestRegisterMigrationExtendsTheChainInOrder registers two steps past LatestVersion, the later one first, as two files
// of the registry would be read in any order, then checks the chain and LatestVersion. The chain and LatestVersion
// are restored afterwards: the other tests read the shipped chain. Not parallel, for that reason.
func TestRegisterMigrationExtendsTheChainInOrder(t *testing.T) {
	savedChain, savedLatest := chain, LatestVersion
	t.Cleanup(func() { chain, LatestVersion = savedChain, savedLatest })

	next := LatestVersion + 1
	registerMigration(next+1, execScript(""))
	registerMigration(next, execScript(""))

	if LatestVersion != next+1 {
		t.Errorf("LatestVersion after two registrations: got %d, want %d", LatestVersion, next+1)
	}
	n := len(chain)
	if chain[n-2].version != next || chain[n-1].version != next+1 {
		t.Errorf("the last two steps are %d and %d, want %d and %d",
			chain[n-2].version, chain[n-1].version, next, next+1)
	}
	if err := checkChain(chain); err != nil {
		t.Errorf("the chain with two registered steps is refused: %v", err)
	}
	if err := checkChain(append(append([]migrationStep(nil), chain...), noopStep(next+3))); err == nil {
		t.Error("a registered step after a gap is accepted")
	}
}

func TestLatestVersionIsTheLastStepOfTheChain(t *testing.T) {
	if got := latestVersion(chain); got != LatestVersion {
		t.Errorf("latestVersion(chain) %d, LatestVersion %d", got, LatestVersion)
	}
	if got := latestVersion(nil); got != BaseVersion {
		t.Errorf("latestVersion of no step: got %d, want BaseVersion %d", got, BaseVersion)
	}
}
