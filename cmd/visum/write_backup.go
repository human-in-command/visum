// The native `visum backup` (ported from `cmd_sauvegarder` of `assistant/services_collecte.py` and
// `assistant/sauvegarde.py`): a consistent online copy of the database, owner-only, checked, then rotated. The
// copy and the rotation are the store's and the core's; this file reads the options and words the failures.
package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// backupDecl is the native `backup [--dir DIR] [--keep N]`.
func backupDecl() verbDecl {
	return verbDecl{
		internal: "sauvegarder", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--dir", dest: "dossier", kind: optText},
			{flag: "--keep", dest: "garder", kind: optInt}, //nolint:misspell // internal dest name
		}},
		native: backupVerb,
	}
}

// runBackup answers `backup`.
func runBackup(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runBare(argv, req, prog0, stdout, stderr, backupDecl())
}

// strerror is the reason of a system error the way Python's `strerror` starts it: with a capital.
func strerror(detail string) string {
	first, size := utf8.DecodeRuneInString(detail)
	if size == 0 {
		return detail
	}
	return string(unicode.ToUpper(first)) + detail[size:]
}

// backupFailure words a failed backup, for `backup` and for the writes that take one first.
func backupFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	var folder *store.BackupFolderError
	var corrupt *store.BackupCorruptError
	switch {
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

// backupVerb answers `backup`.
func backupVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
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
