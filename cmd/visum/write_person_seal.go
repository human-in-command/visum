// The native `person seal` and `person unseal` (#352, #668): the owner's decision to close a person, with the
// purge of their sealed messages as an option of the seal (a dry run until `--apply`, after a backup).

//nolint:misspell // the internal command names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// personSealDecl is the native `person seal <ref> [--allow-writing] [--purge] [--apply] --approval <reference>`.
func personSealDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person seal.ref"}},
		options: []optDecl{
			{flag: "--allow-writing", dest: "allow_writing", kind: optFlag, help: "arg.person seal.allow_writing"},
			{flag: "--purge", dest: "purge", kind: optFlag, help: "arg.personne sceller.purge"},
			{flag: "--apply", dest: "appliquer", kind: optFlag, help: "arg.personne sceller.apply"}, //nolint:misspell // internal dest name
			approvalOption(true),
		},
	}
}

// personUnsealDecl is the native `person unseal <ref> --approval <reference>`.
func personUnsealDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person unseal.ref"}},
		options:     []optDecl{approvalOption(true)},
	}
}

// personSealVerb answers `person seal`. The seal is written first; `--purge` then counts, and `--apply` removes
// only once a backup exists.
func personSealVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	purge, apply := v.flag("purge"), v.flag("appliquer") //nolint:misspell // internal dest name
	if !core.SealOptionsValid(purge, apply) {
		return failUsage(native, internal, native.rt.tr.T("msg.person_seal.apply_without_purge"),
			wantJSON, stdout, stderr)
	}
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if !core.SealAllowed(person.IsOwner) {
		return failUsage(native, internal, native.rt.tr.T("msg.person_seal.owner_not_sealable"),
			wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, true, wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	ctx := context.Background()
	state, err := native.db.PersonSeal(ctx, person.ID, v.flag("allow_writing"), v.globals.actor, paroleID,
		nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	block := core.NullValue()
	if purge {
		backupPath := ""
		if apply {
			backup, err := native.db.Backup(ctx, "", native.now, core.BackupKeepCount(0))
			if err != nil {
				return backupFailure(native, internal, err, wantJSON, stdout, stderr)
			}
			backupPath = backup.Path
		}
		result, err := native.db.PersonPurge(ctx, person.ID, v.globals.actor, paroleID, nowISO(native), apply)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		var outcome core.AttachmentFileOutcome
		note := "msg.person_seal.dry_run_note"
		if apply {
			// Files go only after the database commit so a rolled-back purge never loses a file.
			outcome = removePurgedAttachmentFiles(result.FilePaths)
			note = "msg.person_seal.purged_note"
		}
		block = core.SealPurgeValue(result.Counts, outcome, apply, backupPath, native.rt.tr.T(note))
	}
	data := objectOf(append(sealFields(person, state),
		fld("sealed_at", localTextValue(ptrString(state.SealedAt), native.rt.loc)),
		fld("writing_allowed", core.BoolValue(state.WritingAllowed)),
		fld("purge", block))...)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// personUnsealVerb answers `person unseal`.
func personUnsealVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	paroleID, code, ok := memoryApproval(native, v, internal, true, wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	state, err := native.db.PersonUnseal(context.Background(), person.ID, v.globals.actor, paroleID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(append(sealFields(person, state),
		fld("note", core.StringValue(native.rt.tr.T("msg.person_seal.unsealed_note"))))...)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// sealFields are the fields both verbs answer first.
func sealFields(person store.PersonWriteRef, state store.SealState) []core.Field {
	return []core.Field{
		fld("personne", core.IntValue(person.ID)), //nolint:misspell // internal key, translated at the boundary
		fld("slug", core.StringValue(person.Slug)),
		fld("change", core.BoolValue(state.Changed)), //nolint:misspell // internal key, translated at the boundary
	}
}

// removePurgedAttachmentFiles deletes each recorded file path after the purge commit, checking Lstat first so a
// symlink or directory is never followed or removed.
func removePurgedAttachmentFiles(paths []string) core.AttachmentFileOutcome {
	var outcome core.AttachmentFileOutcome
	for _, path := range paths {
		if path == "" || !filepath.IsAbs(path) {
			outcome.Failed++
			continue
		}
		info, err := os.Lstat(path)
		switch core.DecideAttachmentFileRemoval(err, fileModeOf(info)) {
		case core.AttachmentFileMissing:
			outcome.Missing++
		case core.AttachmentFileFailed:
			outcome.Failed++
		case core.AttachmentFileDelete:
			if rerr := os.Remove(path); rerr != nil {
				if errors.Is(rerr, fs.ErrNotExist) {
					outcome.Missing++
				} else {
					outcome.Failed++
				}
				continue
			}
			outcome.Deleted++
		}
	}
	return outcome
}

func fileModeOf(info fs.FileInfo) fs.FileMode {
	if info == nil {
		return 0
	}
	return info.Mode()
}
