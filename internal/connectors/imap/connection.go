// The live IMAP connection check of `visum connection` (`connexion` of `assistant/connecteurs/imap/connecteur.py`):
// sign in, select the collected folder read-only, sign out. The state without a call is answered from the vault.

package imap

import (
	"context"
	"errors"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorConnectionProbe = (*Adapter)(nil)

// ConnectionCheck opens the mailbox without altering anything and tells the servers in use.
func (a *Adapter) ConnectionCheck(ctx context.Context, stateOnly bool, rights core.OrderedObject) (core.OrderedObject, error) {
	if stateOnly {
		return core.NewOrderedObject(
			core.Field{Key: "connecte", Value: core.BoolValue(true)},
			core.Field{Key: "droits", Value: core.ObjectValue(rights)},
		), nil
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.OrderedObject{}, err
	}
	defer cli.logout(ctx)
	if _, err := cli.examine(ctx, a.cfg.imapFolder); err != nil {
		if errors.Is(err, errFolderInaccessible) {
			err = &core.ConnectorError{Code: core.CodeExternal,
				Reason: a.tr.T("msg.imap_connecteur.folder_not_found", core.StringParam("folder", a.cfg.imapFolder))} //nolint:misspell // catalogue key shared with Python
		}
		return core.OrderedObject{}, err
	}
	server := func(host string, port int) core.Value {
		return core.StringValue(host + ":" + strconv.Itoa(port))
	}
	return core.NewOrderedObject(
		core.Field{Key: "connecte", Value: core.BoolValue(true)},
		core.Field{Key: "compte", Value: core.StringValue(a.cfg.fromEmail)},
		core.Field{Key: "serveur_imap", Value: server(a.cfg.imapHost, a.cfg.imapPort)},
		core.Field{Key: "serveur_smtp", Value: server(a.cfg.smtpHost, a.cfg.smtpPort)},
		core.Field{Key: "envoi", Value: core.StringValue(a.cfg.sendMode)},
		core.Field{Key: "droits", Value: core.ObjectValue(rights)},
	), nil
}
