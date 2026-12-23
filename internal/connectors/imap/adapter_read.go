// IMAP/SMTP on-demand reading methods: mail fetch, conversation thread read, live search,
// Message-ID lookup, and in-memory attachment download.

package imap

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// checkRef rejects a malformed folder or UID before any network connection is opened, so a crafted
// reference such as "INBOX:1\r\nLOGOUT" can never reach the IMAP command stream.
func (a *Adapter) checkRef(folderWithVersion, uid string) error {
	if isDigits(uid) && isSafeFolder(folderWithVersion) {
		return nil
	}
	return &core.ConnectorError{
		Code:           core.CodeExternal,
		Status:         404,
		StaleReference: true,
		Reason:         a.tr.T("msg.imap_connecteur.uid_stale"), //nolint:misspell // catalogue key shared with Python
	}
}

// fetchRaw returns the mail as read under EXAMINE (no \Seen change), cut when it is too large.
func (a *Adapter) fetchRaw(ctx context.Context, cli *imapClient, folderWithVersion, uid string) (fetchedMail, error) {
	if err := a.checkRef(folderWithVersion, uid); err != nil {
		return fetchedMail{}, err
	}
	folderName, expectedVersion := SplitFolderVersion(folderWithVersion)
	version, err := cli.examine(ctx, folderName)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			return fetchedMail{}, &core.ConnectorError{
				Code:           core.CodeExternal,
				Status:         404,
				StaleReference: true,
				Reason:         a.tr.T("msg.imap_connecteur.folder_inaccessible", core.StringParam("folder", folderName)), //nolint:misspell // catalogue key shared with Python
			}
		}
		return fetchedMail{}, err
	}
	if expectedVersion != "" && version != "" && version != expectedVersion {
		return fetchedMail{}, &core.ConnectorError{
			Code:           core.CodeExternal,
			Status:         404,
			StaleReference: true,
			Reason:         a.tr.T("msg.imap_connecteur.uid_stale"), //nolint:misspell // catalogue key shared with Python
		}
	}
	mail, err := cli.uidFetchMail(ctx, uid)
	if errors.Is(err, errMailUnreadable) {
		return fetchedMail{}, &core.ConnectorError{Code: core.CodeExternal, Status: 404, Reason: "unreadable RFC-5322 message"}
	}
	if err != nil {
		if errors.Is(err, errUIDStale) {
			return fetchedMail{}, &core.ConnectorError{
				Code:           core.CodeExternal,
				Status:         404,
				StaleReference: true,
				Reason:         a.tr.T("msg.imap_connecteur.uid_stale"), //nolint:misspell // catalogue key shared with Python
			}
		}
		return fetchedMail{}, err
	}
	return mail, nil
}

// ReadMail fetches and normalizes one mail by its `<folder>[;UIDVALIDITY=<v>]:<uid>` reference.
func (a *Adapter) ReadMail(ctx context.Context, messageRef string) (core.SourceMessage, error) {
	folder, uid := SplitRef(messageRef, a.cfg.imapFolder)
	if err := a.checkRef(folder, uid); err != nil {
		return core.SourceMessage{}, err
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.SourceMessage{}, err
	}
	defer cli.logout(ctx)

	mail, err := a.fetchRaw(ctx, cli, folder, uid)
	if err != nil {
		return core.SourceMessage{}, err
	}
	msg, err := a.parseFetched(folder+":"+uid, mail)
	if err != nil {
		return core.SourceMessage{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable RFC-5322 message"}
	}
	return msg, nil
}

// ReadConversation reads messages matching a conversation reference, optionally filtered after query.After.
func (a *Adapter) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	top := query.Limit
	if top <= 0 {
		top = 30
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return nil, err
	}
	defer cli.logout(ctx)

	version, err := cli.examine(ctx, a.cfg.imapFolder)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			return nil, nil
		}
		return nil, err
	}
	prefix := VersionedFolder(a.cfg.imapFolder, version)
	uids, err := cli.uidSearch(ctx, rawArg("ALL"))
	if err != nil {
		return nil, err
	}
	slices.Sort(uids)
	window := max(top*3, 50)
	if len(uids) > window {
		uids = uids[len(uids)-window:]
	}
	var out []core.SourceMessage
	for _, uid := range uids {
		uidStr := strconv.Itoa(uid)
		mail, fetchErr := a.fetchRaw(ctx, cli, prefix, uidStr)
		if fetchErr != nil {
			var ce *core.ConnectorError
			if errors.As(fetchErr, &ce) && ce.Status == 404 {
				continue
			}
			return nil, fetchErr
		}
		msg, parseErr := a.parseFetched(prefix+":"+uidStr, mail)
		if parseErr != nil {
			continue
		}
		if msg.ConversationRef == query.Ref && (query.After == "" || msg.ReceivedAt > query.After) {
			out = append(out, msg)
		}
	}
	slices.SortFunc(out, func(x, y core.SourceMessage) int {
		return cmp.Compare(x.ReceivedAt, y.ReceivedAt)
	})
	if len(out) > top {
		out = out[len(out)-top:]
	}
	return out, nil
}

// SearchMail performs a live IMAP UID SEARCH TEXT query (or ALL when query is blank).
func (a *Adapter) SearchMail(ctx context.Context, query string, limit int) ([]core.SourceMessage, error) {
	top := limit
	if top <= 0 {
		top = 20
	}
	top = min(max(top, 1), 100)
	term := strings.TrimSpace(strings.ReplaceAll(query, `"`, " "))

	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return nil, err
	}
	defer cli.logout(ctx)

	version, err := cli.examine(ctx, a.cfg.imapFolder)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			return nil, &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: a.tr.T("msg.imap_connecteur.folder_inaccessible", core.StringParam("folder", a.cfg.imapFolder)), //nolint:misspell // catalogue key shared with Python
			}
		}
		return nil, err
	}
	prefix := VersionedFolder(a.cfg.imapFolder, version)
	var searchArgs []imapArg
	if term == "" {
		searchArgs = []imapArg{rawArg("ALL")}
	} else {
		searchArgs = []imapArg{rawArg("TEXT"), stringArg(term)}
	}
	uids, err := cli.uidSearch(ctx, searchArgs...)
	if err != nil {
		return nil, err
	}
	slices.Sort(uids)
	if len(uids) > top {
		uids = uids[len(uids)-top:]
	}
	var out []core.SourceMessage
	for i := len(uids) - 1; i >= 0; i-- {
		uidStr := strconv.Itoa(uids[i])
		mail, fetchErr := a.fetchRaw(ctx, cli, prefix, uidStr)
		if fetchErr != nil {
			var ce *core.ConnectorError
			if errors.As(fetchErr, &ce) && ce.Status == 404 {
				continue
			}
			return nil, fetchErr
		}
		msg, parseErr := a.parseFetched(prefix+":"+uidStr, mail)
		if parseErr != nil {
			continue
		}
		out = append(out, msg)
	}
	return out, nil
}

// FindMail searches for messages matching an internet Message-ID header, returning up to 5 current references.
func (a *Adapter) FindMail(ctx context.Context, internetMessageID string) ([]string, error) {
	value := strings.Trim(strings.TrimSpace(internetMessageID), "<>")
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.T("msg.imap_connecteur.unusable_internet_message_id"), //nolint:misspell // catalogue key shared with Python
		}
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return nil, err
	}
	defer cli.logout(ctx)

	version, err := cli.examine(ctx, a.cfg.imapFolder)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			return nil, nil
		}
		return nil, err
	}
	prefix := VersionedFolder(a.cfg.imapFolder, version)
	uids, err := cli.uidSearch(ctx, rawArg("HEADER"), rawArg("Message-ID"), stringArg(value))
	if err != nil {
		return nil, err
	}
	if len(uids) > 5 {
		uids = uids[:5]
	}
	refs := make([]string, len(uids))
	for i, uid := range uids {
		refs[i] = prefix + ":" + strconv.Itoa(uid)
	}
	return refs, nil
}

// ListAttachments returns the attachment metadata of one mail.
func (a *Adapter) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	msg, err := a.ReadMail(ctx, messageRef)
	if err != nil {
		return nil, err
	}
	return msg.Attachments, nil
}

// ReadAttachment downloads one attachment in memory without writing to disk.
func (a *Adapter) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	folder, uid := SplitRef(query.MessageRef, a.cfg.imapFolder)
	if err := a.checkRef(folder, uid); err != nil {
		return core.AttachmentContent{}, err
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	defer cli.logout(ctx)

	mail, err := a.fetchRaw(ctx, cli, folder, uid)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if mail.cut {
		return core.AttachmentContent{}, a.cutMailAttachments()
	}
	files, payloads, err := ExtractAttachments(mail.raw)
	if err != nil {
		return core.AttachmentContent{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable RFC-5322 message"}
	}
	payload, ok := payloads[query.FileID]
	if !ok {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: 404,
			Reason: a.tr.T("msg.imap_connecteur.attachment_not_found", core.StringParam("id", query.FileID)), //nolint:misspell // catalogue key shared with Python
		}
	}
	if query.MaxBytes > 0 && int64(len(payload)) > query.MaxBytes {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.T("msg.rest.response_too_large", core.IntParam("max", query.MaxBytes)),
		}
	}
	var meta core.SourceFile
	for _, f := range files {
		if f.ID == query.FileID {
			meta = f
			break
		}
	}
	return core.AttachmentContent{
		Name:    meta.Name,
		Type:    meta.Type,
		Content: payload,
	}, nil
}

// ReadChat is unsupported by IMAP/SMTP.
func (a *Adapter) ReadChat(_ context.Context, _ core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: a.tr.T("msg.imap_connecteur.no_chat")} //nolint:misspell // catalogue key shared with Python
}

// ChatMembers is unsupported by IMAP/SMTP.
func (a *Adapter) ChatMembers(_ context.Context, _ string) ([]core.SourcePerson, error) {
	return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: a.tr.T("msg.imap_connecteur.no_chat")} //nolint:misspell // catalogue key shared with Python
}

// cutMailAttachments refuses the files of a mail read cut: what was read of them is not the file.
func (a *Adapter) cutMailAttachments() error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: a.tr.T("msg.imap_connecteur.cut_mail_attachments")} //nolint:misspell // catalogue key shared with Python
}
