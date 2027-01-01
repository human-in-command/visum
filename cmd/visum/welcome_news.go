package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// stored only once the full welcome is built, so a failed read marks no news as seen; a failed write is a warning
// `--short` writes nothing, nor does a key with a reach: the news are for the owner's own agent (#721)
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

// the git titles stay a local, offline read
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
	section, present := core.NewsSection(tr, seen, installed, titles, hasTitles, "", core.NewsLineLimit)
	return section, present
}

type reviewCommandSetting struct {
	setting string
	argv    func(core.Config) ([]string, error)
}

var welcomeReviewCommandSettings = []reviewCommandSetting{
	{"[routing] command", configuredArgv(core.SectionRouting, core.KeyCommand)},
	{"[bridge] cmd", bridge.BridgeCommand},
	{"[notification] wakeup_command", configuredArgv("notification", core.KeyWakeupCommand)},
}

func configuredArgv(section, key string) func(core.Config) ([]string, error) {
	return func(conf core.Config) ([]string, error) {
		raw, _ := conf.Value(section, key)
		return bridge.SplitCommand(strings.TrimSpace(raw))
	}
}

func welcomeMissingCommands(conf core.Config) []core.ReviewCommand {
	var missing []core.ReviewCommand
	for _, source := range welcomeReviewCommandSettings {
		argv, err := source.argv(conf)
		if err != nil || len(argv) == 0 {
			continue
		}
		if _, err := exec.LookPath(argv[0]); err != nil {
			missing = append(missing, core.ReviewCommand{Setting: source.setting, Program: filepath.Base(argv[0])})
		}
	}
	return missing
}

func welcomeReviewBlock(result store.WelcomeResult, native nativeRead, short bool) (core.Value, bool) {
	if short || native.db.Reach() != nil {
		return core.Value{}, false
	}
	facts := result.Review
	facts.MissingCommands = welcomeMissingCommands(native.conf)
	keyed, role := native.clientKey != nil, ""
	if keyed {
		role = native.clientKey.Role
	}
	if mail, _ := commandOf("message refetch-mail-fields"); !core.ReviewCommandVisible(keyed, role, mail.gateClass()) {
		facts.MailFieldsMissing = 0
	}
	items := core.WelcomeReviewListFiltered(native.rt.tr, facts, core.NormalizeVersion(version), result.ReviewDismissed)
	if len(items) == 0 {
		return core.Value{}, false
	}
	return core.ListValue(items), true
}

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
