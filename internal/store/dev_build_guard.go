// The lock that keeps a development build off the database of an installation: one read-only look at it,
// before anything is created, opened or migrated.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/human-in-command/visum/internal/core"
)

// guardedProgram is the version of the running program when the lock is on, "" when it is off (the default:
// only the command line program turns it on).
var guardedProgram string

// GuardDevBuild turns the lock on when program is a development build.
func GuardDevBuild(program string) {
	if core.IsDevelopmentBuild(program) {
		guardedProgram = program
	}
}

// refuseInstalled answers an error when the lock is on and the database at path is that of an installation.
func refuseInstalled(ctx context.Context, path string, busyMs int) (err error) {
	if guardedProgram == "" {
		return nil
	}
	if _, serr := os.Stat(path); errors.Is(serr, fs.ErrNotExist) {
		return nil
	}
	db, err := Open(fileDSNWith(path, fmt.Sprintf("mode=ro&_pragma=busy_timeout(%d)", busyMs)))
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close the database: %w", cerr))
		}
	}()
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name='reglage'").Scan(&tables); err != nil {
		return fmt.Errorf("check which program may open the database: %w", err)
	}
	if tables == 0 {
		return nil
	}
	var welcomed, trial sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT (SELECT valeur FROM reglage WHERE cle=?), (SELECT valeur FROM reglage WHERE cle=?)",
		core.SeenVersionKey, core.DemoSettingKey).Scan(&welcomed, &trial); err != nil {
		return fmt.Errorf("check which program may open the database: %w", err)
	}
	if !core.DevBuildRefused(guardedProgram, welcomed.String, trial.Valid) {
		return nil
	}
	return fmt.Errorf("this is a development build (%s): it does not open %s, the database of an installation "+
		"(version %s). Use the installed visum, or set %s=1 to open it anyway",
		guardedProgram, path, welcomed.String, core.DevBuildOpenEnv)
}
