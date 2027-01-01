package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

const configMigrateCommand = "config migrate"

func configMigrateDecl() commandDecl {
	return commandDecl{options: []optDecl{{flag: "--write", dest: "write", kind: optFlag, help: "arg.config.write"}}}
}

func runConfigMigrate(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	if len(argv) <= req.index+1 || argv[req.index+1] != "migrate" {
		if slices.Contains(argv[req.index+1:], "--help") || slices.Contains(argv[req.index+1:], "-h") {
			return writeHelp(argv, "config", stdout, stderr)
		}
		return writeUsage(argv, stringPointer("config"), "the following arguments are required: verb (choose from migrate)",
			stdout, stderr)
	}
	parsed := parseCommandArgs(argv[req.index+2:], before, configMigrateDecl())
	switch {
	case parsed.help:
		return writeHelp(argv, configMigrateCommand, stdout, stderr)
	case parsed.errReason != "":
		return writeUsage(argv, stringPointer("config"), parsed.errReason, stdout, stderr)
	case len(parsed.unknown) > 0:
		return writeUsage(argv, nil, unrecognizedReason(parsed.unknown), stdout, stderr)
	}
	servedBySocket, _ := servedIdentity(os.Getenv)
	if servedBySocket || resolvePresentedClientKey(parsed.globals.clientKey, os.Getenv) != "" {
		tr := bootstrapTranslator(os.Getenv, prog0)
		return writeFailure(configMigrateCommand,
			&core.AppError{Code: core.CodeConsoleOnly, Reason: tr.T("msg.config.console_only")},
			time.Now(), time.Local, tr, parsed.globals.json, stdout, stderr)
	}
	return migrateConfig(platform.ConfigPath(), prog0, parsed.flag("write"), parsed.globals.json, stdout, stderr)
}

func migrateConfig(path, prog0 string, write, wantJSON bool, stdout, stderr io.Writer) int {
	data, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	var migration core.ConfigMigration
	var file, migrated *core.INIFile
	if err == nil {
		if file, err = core.ParseINI(data); err != nil {
			line, _, _ := strings.Cut(err.Error(), ":")
			err = fmt.Errorf("%s: %s cannot be read as a configuration line", path, line)
		} else {
			migration, err = core.PlanConfigMigration(data)
		}
	}
	migrated = file
	if len(migration.Output) > 0 {
		migrated, _ = core.ParseINI(migration.Output)
	}
	tr := migrationTranslator(migrated, prog0)
	fail := func(reason string) int {
		return writeFailure(configMigrateCommand, &core.AppError{Code: "config_invalide", Reason: reason},
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
	}
	if err != nil && !missing {
		return fail(err.Error())
	}
	if len(migration.Conflicts) > 0 {
		lines := make([]string, len(migration.Conflicts))
		for i, c := range migration.Conflicts {
			lines[i] = c.Line()
		}
		return fail(tr.T("msg.config.conflict", core.StringParam("chemin", path),
			core.StringParam("noms", strings.Join(lines, "; "))))
	}
	backup := ""
	written := write && len(migration.Changes) > 0
	if written {
		if backup, err = platform.ReplaceWithBackup(path, migration.Output); err != nil {
			return fail(err.Error())
		}
	}
	var warnings []string
	if migrated != nil {
		if retired := core.FindRetiredSettings(migrated); len(retired) > 0 {
			warnings = append(warnings, tr.T("msg.config.retired", core.StringParam("detail", strings.Join(retired, "; "))))
		}
	}
	changes := make([]core.Value, len(migration.Changes))
	for i, c := range migration.Changes {
		changes[i] = core.StringValue(fmt.Sprintf("%d: %s", c.Line, c.Describe()))
	}
	status := "msg.config.current"
	switch {
	case written:
		status = "msg.config.written"
	case len(migration.Changes) > 0:
		status = "msg.config.preview"
	}
	fields := []core.Field{
		fld("path", core.StringValue(path)),
		fld("change_count", core.IntValue(int64(len(changes)))),
		fld("written", core.BoolValue(written)),
		fld("status", core.StringValue(tr.T(status, core.StringParam("prog", tr.Prog)))),
		fld("changes", core.ListValue(changes)),
	}
	if written {
		fields = append(fields, fld("backup", core.StringValue(backup)))
	}
	return writeSuccess(configMigrateCommand, objectOf(fields...), warnings, time.Now(), time.Local, tr, tr.Lang,
		wantJSON, stdout, stderr)
}

func migrationTranslator(migrated *core.INIFile, prog0 string) *core.Translator {
	configured := ""
	if migrated != nil {
		configured = migrated.Opt("general", core.KeyLanguage)
	}
	lang, err := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang), configured)
	if err != nil {
		lang = core.DefaultLanguage
	}
	tr, err := core.NewTranslator(lang)
	if err != nil {
		tr, _ = core.NewTranslator(core.DefaultLanguage)
	}
	tr.Prog = core.ProgramName(prog0)
	return tr
}
