// The `nouveautes` (new_since) block of `welcome` and the recording of the welcomed version.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// recordWelcomedVersion stores the installed version as the last welcomed one, once the full
// welcome has been built (so a failed read never marks news as seen). `--short` writes
// nothing, nor does a client key with a reach (#721): the news are for the owner's own agent. A failed write is a warning, not a failure: the welcome itself succeeded.
func recordWelcomedVersion(native nativeRead, seen, actor string, short bool) string {
	if short || native.db.Reach() != nil {
		return ""
	}
	next, ok := core.WelcomedVersionToRecord(version, seen)
	if !ok {
		return ""
	}
	if err := native.db.SetSetting(context.Background(), core.SeenVersionKey, next, actor, 0); err != nil {
		return "could not record the welcomed version: " + err.Error()
	}
	return ""
}

// welcomeNews is the `nouveautes` block: the new-since section when the installed version is
// newer than the last welcomed one. The git titles stay a local, offline read.
func welcomeNews(result store.WelcomeResult, native nativeRead, short bool) (core.Value, bool) {
	tr := native.rt.tr
	seen := core.NormalizeVersion(result.SeenVersion)
	installed := core.NormalizeVersion(version)
	if !core.IsNewerVersion(installed, seen) {
		return core.Value{}, false
	}
	titles, hasTitles := welcomeGitTitles(seen, installed)
	if short {
		line, ok := core.NewsShortLine(tr, seen, installed, titles, hasTitles, core.NewsLineLimit)
		if !ok {
			return core.Value{}, false
		}
		return core.StringValue(line), true
	}
	return core.NewsSection(tr, seen, installed, titles, hasTitles, "", core.NewsLineLimit)
}

// welcomeGitTitles is `titres_git`: local commit subjects between the two version tags.
func welcomeGitTitles(seen, installed string) ([]string, bool) {
	root, found := welcomeInstallRoot()
	if !found {
		return nil, false
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil, false
	}
	tagA, okA := core.VersionTag(seen)
	tagB, okB := core.VersionTag(installed)
	if !okA || !okB {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "log", fmt.Sprintf("%s..%s", tagA, tagB), "--format=%s")
	cmd.Dir = root
	output, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	text := strings.TrimSuffix(string(output), "\n")
	if text == "" {
		return []string{}, true
	}
	return strings.Split(text, "\n"), true
}
