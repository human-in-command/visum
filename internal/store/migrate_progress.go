// Telling a long upgrade: a large base takes minutes, and a silent command is taken for a hang. Nothing is said
// of a quick one.

package store

import (
	"sync/atomic"
	"time"
)

const (
	migrationQuiet = 3 * time.Second  // an upgrade shorter than this says nothing
	migrationAgain = 15 * time.Second // then it says where it stands again, however long a step is
)

var migrationProgress atomic.Pointer[func(step, total int)]

// SetMigrationProgress names who is told where a long upgrade stands: the step running out of total, and total+1
// while the whole base is checked before it is saved. say is called from another goroutine.
func SetMigrationProgress(say func(step, total int)) { migrationProgress.Store(&say) }

// watchMigration follows an upgrade of total steps: at names the step that starts, done ends the watch and returns
// once nothing more will be said.
func watchMigration(total int) (at func(step int), done func()) {
	say := migrationProgress.Load()
	if say == nil || *say == nil {
		return func(int) {}, func() {}
	}
	steps, ended := make(chan int), make(chan struct{})
	go func() {
		defer close(ended)
		timer := time.NewTimer(migrationQuiet)
		defer timer.Stop()
		current, said := 1, false
		for {
			select {
			case step, ok := <-steps:
				if !ok {
					return
				}
				current = step
				if said {
					(*say)(current, total)
				}
			case <-timer.C:
				(*say)(current, total)
				said = true
				timer.Reset(migrationAgain)
			}
		}
	}()
	return func(step int) { steps <- step }, func() { close(steps); <-ended }
}
