// The \Flagged flag of an IMAP mail (visum#843). The flag is read under EXAMINE like every read; only when it differs
// from what is asked is the folder opened read-write with SELECT, for that one UID STORE.

package imap

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const flaggedFlag = `\Flagged`

var _ core.ConnectorMarks = (*Adapter)(nil)

// SetMark flags a mail, or removes its flag.
func (a *Adapter) SetMark(ctx context.Context, authorization core.WriteAuthorization,
	mark core.MarkWrite) (core.MarkReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMark, mark.MessageRef, a.tr); err != nil {
		return core.MarkReceipt{}, err
	}
	if mark.Kind != core.MarkFlag {
		return core.MarkReceipt{}, core.CapabilityMissingError(Name, "marks", a.tr)
	}
	folder, uid := SplitRef(mark.MessageRef, a.cfg.imapFolder)
	if err := a.checkRef(folder, uid); err != nil {
		return core.MarkReceipt{}, err
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.MarkReceipt{}, err
	}
	defer cli.logout(ctx)

	name, expected := SplitFolderVersion(folder)
	flagged, err := a.readFlagged(ctx, cli, name, expected, uid)
	if err != nil {
		return core.MarkReceipt{}, err
	}
	if flagged != mark.Clear { // flagged and asked to set, or not flagged and asked to remove
		return core.MarkReceipt{Already: true}, nil
	}
	if err := a.storeFlagged(ctx, cli, name, expected, uid, mark.Clear); err != nil {
		return core.MarkReceipt{}, err
	}
	return core.MarkReceipt{WriteReceipt: core.WriteReceipt{MessageRef: mark.MessageRef}}, nil
}

func (a *Adapter) staleUID() error {
	return &core.ConnectorError{Code: core.CodeExternal, Status: 404, StaleReference: true,
		Reason: a.tr.T("msg.imap_connecteur.uid_stale")} //nolint:misspell // catalogue key shared with Python
}

// readFlagged reads whether the mail carries \Flagged, under EXAMINE.
func (a *Adapter) readFlagged(ctx context.Context, cli *imapClient, folder, version, uid string) (bool, error) {
	current, err := cli.examine(ctx, folder)
	if errors.Is(err, errFolderInaccessible) || err == nil && version != "" && current != "" && current != version {
		return false, a.staleUID()
	}
	if err != nil {
		return false, err
	}
	status, lines, err := cli.run(ctx, rawArg("UID"), rawArg("FETCH"), rawArg(uid), rawArg("(FLAGS)"))
	if err != nil {
		return false, err
	}
	for _, line := range lines {
		if status.kind == "OK" && strings.Contains(strings.ToUpper(line.text), "FETCH") {
			return slices.ContainsFunc(flagsOf(line.text), func(f string) bool {
				return strings.EqualFold(f, flaggedFlag)
			}), nil
		}
	}
	return false, a.staleUID()
}

// storeFlagged opens the folder read-write and adds or removes \Flagged on one UID. A failure once the STORE may have
// left is uncertain.
func (a *Adapter) storeFlagged(ctx context.Context, cli *imapClient, folder, version, uid string, remove bool) error {
	status, lines, err := cli.run(ctx, rawArg("SELECT"), stringArg(folder))
	if err != nil {
		return err
	}
	current := extractUIDValidity(lines, status.text)
	if status.kind != "OK" || version != "" && current != "" && current != version {
		return a.staleUID()
	}
	item := "+FLAGS.SILENT"
	if remove {
		item = "-FLAGS.SILENT"
	}
	status, _, err = cli.run(ctx, rawArg("UID"), rawArg("STORE"), rawArg(uid), rawArg(item), rawArg("("+flaggedFlag+")"))
	if err != nil {
		var failure *core.ConnectorError
		if errors.As(err, &failure) {
			told := *failure
			told.Code = core.CodeWriteUncertain
			return &told
		}
		return &core.ConnectorError{Code: core.CodeWriteUncertain, Reason: "mail server exchange failed"}
	}
	if status.kind != "OK" {
		return &core.ConnectorError{Code: core.CodeExternal, Reason: "IMAP UID STORE refused"}
	}
	return nil
}
