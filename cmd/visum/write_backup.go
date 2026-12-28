// `visum backup` copies the live database owner-only and checks the copy before rotating.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func backupDecl() verbDecl {
	return verbDecl{
		internal: "sauvegarder", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--dir", dest: "dossier", kind: optText, help: "arg.backup.dir"},
			{flag: "--keep", dest: "garder", kind: optInt, help: "arg.sauvegarder.garder"}, //nolint:misspell // internal dest name
			{flag: "--without-secrets", dest: "without_secrets", kind: optFlag, help: "arg.backup.without_secrets"},
		}},
		native: backupVerb,
	}
}

func strerror(detail string) string {
	first, size := utf8.DecodeRuneInString(detail)
	if size == 0 {
		return detail
	}
	return string(unicode.ToUpper(first)) + detail[size:]
}

func backupFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	var unclassified *store.UnclassifiedTablesError
	var folder *store.BackupFolderError
	var corrupt *store.BackupCorruptError
	switch {
	case errors.As(err, &unclassified):
		return failUsage(native, internal, tr.T("msg.trial_copy.unclassified",
			core.StringParam("tables", strings.Join(unclassified.Tables, ", "))), wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrBackupNoFile):
		return failCode(native, internal, "externe", tr.T("msg.sauvegarde.no_file"), wantJSON, stdout, stderr)
	case errors.As(err, &folder):
		return failUsage(native, internal, tr.T("msg.sauvegarde.dossier_impossible",
			core.StringParam("dossier", folder.Folder), core.StringParam("detail", strerror(folder.Detail))),
			wantJSON, stdout, stderr)
	case errors.As(err, &corrupt):
		return failCode(native, internal, "externe", tr.T("msg.sauvegarde.corrupt_copy",
			core.StringParam("detail", corrupt.Detail)), wantJSON, stdout, stderr)
	default:
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
}

func backupVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	if v.flag("without_secrets") {
		return trialCopyVerb(native, v, internal, wantJSON, stdout, stderr)
	}
	keep := 0
	if v.has("garder") { //nolint:misspell // internal dest name
		n, err := strconv.Atoi(strings.TrimSpace(v.text("garder"))) //nolint:misspell // internal dest name
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		keep = n
	}
	result, err := native.db.Backup(context.Background(), v.text("dossier"), native.now, core.BackupKeepCount(keep))
	if err != nil {
		return backupFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("chemin", core.StringValue(result.Path)),       //nolint:misspell // internal key, translated at the boundary
		fld("taille", core.IntValue(result.Size)),          //nolint:misspell // internal key, translated at the boundary
		fld("integrite", core.StringValue("ok")),           //nolint:misspell // internal key, translated at the boundary
		fld("gardees", stringListValue(result.Kept)),       //nolint:misspell // internal key, translated at the boundary
		fld("supprimees", stringListValue(result.Deleted)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func trialCopyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	tr := native.rt.tr
	served, _ := servedIdentity(os.Getenv)
	if served {
		return writeAppFailure(native, internal,
			&core.AppError{Code: core.CodeConsoleOnly, Reason: tr.T("msg.trial_copy.served")}, wantJSON, stdout, stderr)
	}
	if v.has("garder") { //nolint:misspell // internal dest name
		return failUsage(native, internal, tr.T("msg.trial_copy.no_rotation"), wantJSON, stdout, stderr)
	}
	mode, found, err := native.db.Setting(ctx, core.SettingKey(core.SettingAccessMode, ""))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	result, err := native.db.TrialCopy(ctx, v.text("dossier"), native.now)
	if err != nil {
		return backupFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	path := absolutePath(result.Path)
	quoted := path
	if strings.ContainsAny(path, " '()") {
		quoted = strconv.Quote(path)
	}
	on := tr.Prog + " --db " + quoted
	commands := []string{on + " brief --today", on + " to-handle"}
	if core.EffectiveAccessMode(native.rt.conf, mode, found) == core.AccessModeProtected {
		create := on + " client-key create --label trial-owner --role owner"
		commands = []string{create, on + " --client-key KEY brief --today"}
	}
	leftOut := []string{
		tr.T("msg.trial_copy.secrets", core.IntParam("n", result.Secrets)),
		tr.T("msg.trial_copy.client_keys", core.IntParam("n", result.ClientKeys)),
		tr.T("msg.trial_copy.wake", core.IntParam("n", result.WakeCommands)),
		tr.T("msg.trial_copy.cursors", core.IntParam("n", result.Cursors)),
		tr.T("msg.trial_copy.outputs"),
	}
	data := objectOf(
		fld("chemin", core.StringValue(path)),     //nolint:misspell // internal key, translated at the boundary
		fld("taille", core.IntValue(result.Size)), //nolint:misspell // internal key, translated at the boundary
		fld("integrite", core.StringValue("ok")),  //nolint:misspell // internal key, translated at the boundary
		fld("contains", core.StringValue(tr.T("msg.trial_copy.contains"))),
		fld("left_out", stringListValue(leftOut)),
		fld("usage", core.StringValue(tr.T("msg.trial_copy.usage", core.StringParam("db", quoted)))),
		fld("try", stringListValue(commands)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
