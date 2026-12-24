// A large base takes minutes to upgrade, and a silent command is taken for a hang.

package store

import (
	"sync/atomic"
	"time"
)

const (
	migrationQuiet = 3 * time.Second
	migrationAgain = 15 * time.Second
)

var migrationProgress atomic.Pointer[func(step, total int)]

// step runs to total, then total+1 while the whole base is checked before it is saved.
// say is called from another goroutine.
func SetMigrationProgress(say func(step, total int)) { migrationProgress.Store(&say) }

// done returns only once nothing more will be said.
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
