// `visum backup` copies the live database owner-only and checks the copy before rotating.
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

func backupDecl() verbDecl {
	return verbDecl{
		internal: "sauvegarder", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--dir", dest: "dossier", kind: optText, help: "arg.backup.dir"},
			{flag: "--keep", dest: "garder", kind: optInt, help: "arg.sauvegarder.garder"}, //nolint:misspell // internal dest name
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
