// The registry of the numbered migrations above BaseVersion, so that a migration added after the released ones lives in
// its own migration_NN_<what>.go file and registers itself from init: two lots adding a migration no longer edit the
// same lines, and LatestVersion is never a constant to bump by hand (#757). The released steps stay in migrations.go,
// byte for byte. The chain is sorted by version at each registration, whatever the order of the files; checkChain
// (pure, tested without a database) refuses a gap, a duplicate or a version at or below BaseVersion before any
// migration runs.

package store

import (
	"fmt"
	"sort"
)

// chain is every migration above BaseVersion, sorted by version: the released steps, then the registered ones.
var chain = sortedChain(releasedSteps)

// LatestVersion is the version of the last step of the chain: a database at it is up to date. A database above it was
// migrated by a newer Visum: it is refused, never opened with a schema this code cannot read. It is a variable only
// because registerMigration moves it; nothing else sets it.
var LatestVersion = latestVersion(chain)

// registerMigration adds the step of one migration to the chain. Each migration_NN file calls it from its init. The
// order of those calls does not matter: the chain is sorted at every call.
func registerMigration(version int64, apply migration) {
	chain = sortedChain(append(chain, migrationStep{version, apply}))
	LatestVersion = latestVersion(chain)
}

// sortedChain returns a copy of steps sorted by version. Pure.
func sortedChain(steps []migrationStep) []migrationStep {
	sorted := append([]migrationStep(nil), steps...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].version < sorted[j].version })
	return sorted
}

// latestVersion is the version of the last step of a sorted chain, BaseVersion when it has none. Pure.
func latestVersion(steps []migrationStep) int64 {
	if len(steps) == 0 {
		return BaseVersion
	}
	return steps[len(steps)-1].version
}

// checkChain reports why steps, sorted by version, is not the chain: a version at or below BaseVersion, a duplicate,
// a gap, or a step with nothing to apply. A chain numbered from BaseVersion+1 without gap passes. Pure.
func checkChain(steps []migrationStep) error {
	next := int64(BaseVersion + 1)
	for _, s := range steps {
		switch {
		case s.version <= BaseVersion:
			return fmt.Errorf("migration %d is at or below BaseVersion %d", s.version, BaseVersion)
		case s.version < next:
			return fmt.Errorf("migration %d is registered twice", s.version)
		case s.version > next:
			return fmt.Errorf("migration %d is missing: the chain goes from %d to %d", next, next-1, s.version)
		case s.apply == nil:
			return fmt.Errorf("migration %d has nothing to apply", s.version)
		}
		next++
	}
	return nil
}
