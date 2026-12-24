// Every writer and reader of the write journal resolves its path here (#723), so they never disagree.
package main

import (
	"context"
	"path/filepath"
	"runtime"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

func journalPathFor(native nativeRead) string {
	dbPath := native.db.Path()
	if abs, err := filepath.Abs(dbPath); err == nil {
		dbPath = abs
	}
	return core.ResolveJournalPath(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir(), dbPath)
}

// The run marker and wake log sit beside the write journal, so a trial database never shares the real marker.
func wakeHost(native nativeRead) *platform.WakeHost {
	return platform.NewWakeHost(filepath.Dir(journalPathFor(native)))
}

// main is nil when no channel is configured.
func withKeyChannels(ctx context.Context, native nativeRead, main core.WakeupNotifier) (core.WakeupNotifier, error) {
	commands, err := native.db.KeyWakeCommands(ctx)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(journalPathFor(native))
	return notifier.WithKeys(main, native.conf, commands, nil,
		func(keyID int64) core.WakeHost { return platform.NewKeyWakeHost(dir, keyID) }, native.rt.tr), nil
}
