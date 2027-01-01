package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

func attachmentListLeaf() verbDecl {
	return verbDecl{
		internal: "piece lister", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, help: "arg.piece lister.id"}}, //nolint:misspell // internal positional name
		},
		native: attachmentListVerb,
	}
}

func attachmentReadLeaf() verbDecl {
	return verbDecl{
		internal: "piece lire", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, help: "arg.attachment read.id"}}, //nolint:misspell // internal positional name
		},
		native: attachmentReadVerb,
	}
}

func attachmentListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id, code := attachmentIDOfArg(native, v, internal, "label.table.message", wantJSON, stdout, stderr)
	if code >= 0 {
		return code
	}
	message, err := native.db.MessageForListing(ctx, id)
	if err != nil {
		return attachmentLookupFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	trial, err := trialDatabase(ctx, native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if trial { // whoever reads the message gets the same answer: there is no source to ask (#943)
		return succeed(native, internal, objectOf(
			fld("message", core.IntValue(id)),                //nolint:misspell // internal key, translated at the boundary
			fld("objet", nullableTextValue(message.Subject)), //nolint:misspell // internal key, translated at the boundary
			fld("pieces", core.ListValue(nil)),               //nolint:misspell // internal key, translated at the boundary
			fld("note", core.StringValue(native.rt.tr.T("msg.demo.no_attachment"))),
		), nil, wantJSON, stdout, stderr)
	}
	if message.MessageRef == "" {
		return failUsage(native, internal, native.rt.tr.T("msg.services_etat.no_graph_id"), wantJSON, stdout, stderr) //nolint:misspell // internal message key
	}
	channel, conn, code, done := attachmentSource(ctx, native, v, internal, message.ChannelID, wantJSON, stdout, stderr)
	if done {
		return code
	}
	brut, err := readMessageAtSource(ctx, native, conn, channel, message)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if brut == nil {
		return failCode(native, internal, "message_introuvable", //nolint:misspell // internal error code
			native.rt.tr.T("msg.services_etat.not_found_in_graph"), wantJSON, stdout, stderr) //nolint:misspell // internal message key
	}
	if err := native.db.RecordMessageAttachments(ctx, id, *brut); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	block, err := native.db.MessageAttachments(ctx, id, channel.Type == core.ChannelMail, native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := core.NewOrderedObject(
		fld("message", core.IntValue(id)),                //nolint:misspell // internal key, translated at the boundary
		fld("objet", nullableTextValue(message.Subject)), //nolint:misspell // internal key, translated at the boundary
	)
	appendAttachmentsBlock(&data, id, block, native)
	if len(block.Lines) == 0 {
		data.Set("note", core.StringValue(native.rt.tr.T("msg.services_etat.no_attachment_at_source"))) //nolint:misspell // internal message key
	}
	return succeed(native, internal, core.ObjectValue(data), nil, wantJSON, stdout, stderr)
}

func attachmentReadVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	pieceID, code := attachmentIDOfArg(native, v, internal, "label.table.piece", wantJSON, stdout, stderr)
	if code >= 0 {
		return code
	}
	if trial, err := trialDatabase(ctx, native); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	} else if trial { // the same for every id, so it tells nothing of what exists (#943)
		return writeAppFailure(native, internal, &core.AppError{Code: core.CodeUnsupportedCapability,
			Reason: native.rt.tr.T("msg.demo.no_attachment")}, wantJSON, stdout, stderr)
	}
	line, err := native.db.AttachmentOf(ctx, pieceID)
	if err != nil {
		return attachmentLookupFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	message, err := native.db.AttachmentMessage(ctx, line)
	if err != nil {
		return attachmentLookupFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if message.MessageRef == "" || line.Ref == "" {
		return failUsage(native, internal, native.rt.tr.T("msg.services_etat.attachment_no_graph_id", //nolint:misspell // internal message key
			core.IntParam("id", line.ID)), wantJSON, stdout, stderr)
	}
	channel, conn, code, done := attachmentSource(ctx, native, v, internal, message.ChannelID, wantJSON, stdout, stderr)
	if done {
		return code
	}
	directory, err := piecesDirectory()
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	content, message, line, err := downloadAttachment(ctx, native, conn, channel, message, line)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	path, err := storeAttachmentFile(directory, wire.SafeFileName(content.Name), content.Content)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	now := nowISO(native)
	if err := native.db.MarkAttachmentRead(ctx, line.ID, path, v.globals.actor, now); err != nil {
		return failUsage(native, internal,
			fmt.Sprintf("attachment written to %s (kept on disk), failed to record in database: %v", path, err),
			wantJSON, stdout, stderr)
	}
	summary, err := native.db.AgentSummaryOfAttachment(ctx, line.ID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := core.NewOrderedObject(
		fld("piece", core.IntValue(line.ID)),                                         //nolint:misspell // internal key, translated at the boundary
		fld("nom", core.StringValue(line.Name)),                                      //nolint:misspell // internal key, translated at the boundary
		fld("message", core.IntValue(message.ID)),                                    //nolint:misspell // internal key, translated at the boundary
		fld("chemin", core.StringValue(path)),                                        //nolint:misspell // internal key, translated at the boundary
		fld("lue_paris", core.StringValue(core.LocalISO(native.now, native.rt.loc))), //nolint:misspell // internal key, translated at the boundary
		fld("rappel", core.StringValue(native.rt.tr.T("msg.services_etat.delete_after_reading", //nolint:misspell // internal message key
			core.StringParam("chemin", path)))),
	)
	if content.Mail != nil {
		data.Set("mail_joint", attachedMailValue(content.Mail, native)) //nolint:misspell // internal key, translated at the boundary
	}
	if summary != nil {
		data.Set("resume_agent", core.StringValue(*summary)) //nolint:misspell // internal key, translated at the boundary
	}
	if core.ToSummariseAfterRead(summary != nil) {
		data.Set("a_resumer", core.StringValue(native.rt.tr.T("msg.services_etat.to_summarise", //nolint:misspell // internal message key
			core.IntParam("id", line.ID), core.StringParam("ids", int64Text(line.ID)))))
	}
	return succeed(native, internal, core.ObjectValue(data), nil, wantJSON, stdout, stderr)
}

func attachmentIDOfArg(native nativeRead, v *leafValues, internal, labelKey string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int) {
	ref := strings.TrimSpace(v.pos(0))
	id, err := parseStrictInt(ref)
	if err != nil {
		return 0, contextIDFailure(native, internal, ref, labelKey, wantJSON, stdout, stderr)
	}
	return id, -1
}

func attachmentLookupFailure(native nativeRead, internal string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrMessageNotFound) {
		code, reason := messageNotFoundRefusal(native, messageIDOf(err))
		return failCode(native, internal, code, reason, wantJSON, stdout, stderr)
	}
	if errors.Is(err, store.ErrAttachmentNotFound) {
		reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
			core.StringParam("nom", native.rt.tr.T("label.table.piece")), //nolint:misspell // internal param name
			core.IntParam("id", attachmentIDOfText(err)))
		return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// The id is parsed from the error text: the store appends "#<id>".
func attachmentIDOfText(err error) int64 {
	text := err.Error()
	at := strings.LastIndex(text, "#")
	if at < 0 {
		return 0
	}
	id, perr := parseStrictInt(text[at+1:])
	if perr != nil {
		return 0
	}
	return id
}

func attachmentSource(ctx context.Context, native nativeRead, _ *leafValues, internal string, channelID int64,
	wantJSON bool, stdout, stderr io.Writer) (*store.PreflightChannel, core.ConnectorRead, int, bool) {
	channel, err := native.db.PreflightChannelOf(ctx, channelID)
	if err != nil {
		return nil, nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if channel == nil {
		return nil, nil, failCode(native, internal, "message_introuvable", //nolint:misspell // internal error code
			native.rt.tr.T("msg.services_etat.not_found_in_graph"), wantJSON, stdout, stderr), true //nolint:misspell // internal message key
	}
	choice, err := resolveChannelSource(ctx, native, channel.System, channel.AccountID)
	if err != nil {
		return nil, nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	conn, err := openTrialConnector(ctx, native, choice.Provider, choice.Account)
	if err != nil {
		return nil, nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	return channel, conn, 0, false
}

func teamReplyParentRef(ctx context.Context, native nativeRead, channel *store.PreflightChannel,
	message store.MessageSourceRow) string {
	if channel.Type != core.ChannelTypeTeam || message.ReplyToID == nil {
		return ""
	}
	parent, err := native.db.MessageForListing(ctx, *message.ReplyToID)
	if err != nil {
		return ""
	}
	return parent.MessageRef
}

// A nil message means the source no longer has it.
func readMessageAtSource(ctx context.Context, native nativeRead, conn core.ConnectorRead,
	channel *store.PreflightChannel, message store.MessageSourceRow) (*core.SourceMessage, error) {
	if channel.Type == core.ChannelMail {
		read, err := conn.ReadMail(ctx, message.MessageRef)
		if err != nil && core.StaleRetry(err, false) {
			refreshed, rerr := refreshMovedMail(ctx, native, conn, message)
			if rerr != nil {
				return nil, rerr
			}
			read, err = conn.ReadMail(ctx, refreshed.MessageRef)
		}
		if errors.Is(err, core.ErrRemoteAbsent) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &read, nil
	}
	if channel.Type == core.ChannelTypeTeam {
		reader, err := connectors.Ability[core.ConnectorTeamChannelRead](conn, "lire_message_canal_equipe", native.rt.tr) //nolint:misspell // capability key
		if err != nil {
			return nil, err
		}
		return reader.ReadTeamChannelMessage(ctx, channel.Ref, message.MessageRef,
			teamReplyParentRef(ctx, native, channel, message))
	}
	after, until, err := secondAround(message.ReceivedAt)
	if err != nil {
		return nil, err
	}
	messages, err := conn.ReadChat(ctx, core.ChatQuery{Ref: channel.Ref, After: after, Until: until, Limit: 20})
	if err != nil {
		return nil, err
	}
	for i := range messages {
		if messages[i].Ref == message.MessageRef {
			return &messages[i], nil
		}
	}
	return nil, nil
}

// A mail whose id answers nothing is found by its internet message id and read ONE more time only,
// the stored ids moving first.
func downloadAttachment(ctx context.Context, native nativeRead, conn core.ConnectorRead,
	channel *store.PreflightChannel, message store.MessageSourceRow, piece store.AttachmentLine) (core.AttachmentContent,
	store.MessageSourceRow, store.AttachmentLine, error) {
	if channel.Type == core.ChannelTypeTeam && conn.Capabilities().Source != demo.Name {
		if _, ok := conn.(core.ConnectorTeamChannelRead); !ok {
			return core.AttachmentContent{}, message, piece, capabilityMissingError(native.rt.tr,
				conn.Capabilities().Source, "voie_piece") //nolint:misspell // capability key
		}
	}
	query := core.AttachmentQuery{MessageRef: message.MessageRef, FileID: piece.Ref,
		ChannelRef: channel.Ref, ChannelType: channel.Type, ParentRef: teamReplyParentRef(ctx, native, channel, message)}
	content, err := conn.ReadAttachment(ctx, query)
	if err != nil && core.AttachmentReadWay(channel.Type) == core.AttachmentWayMail && core.StaleRetry(err, false) {
		refreshed, rerr := refreshMovedMail(ctx, native, conn, message)
		if rerr != nil {
			return core.AttachmentContent{}, message, piece, rerr
		}
		moved, aerr := native.db.AttachmentOf(ctx, piece.ID) // the id of a piece moved with its message: read the row again
		if aerr != nil {
			return core.AttachmentContent{}, refreshed, piece, aerr
		}
		query.MessageRef, query.FileID = refreshed.MessageRef, moved.Ref
		content, err = conn.ReadAttachment(ctx, query)
		if err != nil {
			return core.AttachmentContent{}, refreshed, moved, err
		}
		return content, refreshed, moved, nil
	}
	if err != nil {
		return core.AttachmentContent{}, message, piece, err
	}
	return content, message, piece, nil
}

// Never a guess: without an internet message id, or with no or several results, the failure stands.
func refreshMovedMail(ctx context.Context, native nativeRead, conn core.ConnectorRead,
	message store.MessageSourceRow) (store.MessageSourceRow, error) {
	internetID := strings.TrimSpace(message.InternetID)
	if internetID == "" {
		return store.MessageSourceRow{}, &core.AppError{Code: "externe", //nolint:misspell // internal error code
			Reason: native.rt.tr.T("msg.services_mail.stale_id_no_internet_id", //nolint:misspell // internal message key
				core.IntParam("id", message.ID))}
	}
	var refs []string
	if finder, ok := conn.(core.ConnectorMailFinder); ok {
		found, err := finder.FindMail(ctx, internetID)
		if err != nil {
			return store.MessageSourceRow{}, err
		}
		refs = found
	}
	if len(refs) != 1 {
		return store.MessageSourceRow{}, &core.AppError{Code: "externe", //nolint:misspell // internal error code
			Reason: native.rt.tr.T("msg.services_mail.no_id_for_found_mail", //nolint:misspell // internal message key
				core.IntParam("id", message.ID), core.StringParam("internet_id", internetID))}
	}
	fresh, err := conn.ReadMail(ctx, refs[0])
	if err != nil {
		return store.MessageSourceRow{}, err
	}
	if err := native.db.RefreshMovedMailRef(ctx, message.ID, fresh, nowISO(native),
		native.rt.tr.T("msg.collecte.graph_id_updated")); err != nil {
		return store.MessageSourceRow{}, err
	}
	return native.db.MessageForListing(ctx, message.ID)
}

func secondAround(stored string) (before, after string, err error) {
	at, err := core.ParseUTC(stored)
	if err != nil {
		return "", "", fmt.Errorf("read the received instant: %w", err)
	}
	return core.ToUTCISO(at.Add(-time.Second)), core.ToUTCISO(at.Add(time.Second)), nil
}

func piecesDirectory() (string, error) {
	directory := os.Getenv("ASSISTANT_PIECES")
	if directory == "" {
		directory = core.PiecesPath(core.GoSystem(runtime.GOOS), environmentMap(), platform.HomeDir())
		if directory == "" {
			return "", errors.New("cannot determine the default attachments directory: set ASSISTANT_PIECES or the user profile directory")
		}
	}
	absDirectory, err := filepath.Abs(directory)
	if err != nil {
		return "", fmt.Errorf("resolve the pieces directory: %w", err)
	}
	if err := os.MkdirAll(absDirectory, 0o700); err != nil {
		return "", fmt.Errorf("create the pieces directory: %w", err)
	}
	if _, err := platform.Protect(absDirectory); err != nil {
		return "", fmt.Errorf("protect the pieces directory: %w", err)
	}
	return absDirectory, nil
}

func environmentMap() map[string]string {
	out := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		out[key] = value
	}
	return out
}

// Owner-only and NEVER over an existing file: a homonym gets " (2)", " (3)"… before its extension.
func storeAttachmentFile(directory, name string, content []byte) (string, error) {
	root, ext := splitFileExt(name)
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", root, n, ext)
		}
		path := filepath.Join(directory, candidate)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("store the attachment: %w", err)
		}
		if _, err := file.Write(content); err != nil {
			_ = file.Close()
			return "", fmt.Errorf("store the attachment: %w", err)
		}
		return path, file.Close()
	}
}

func splitFileExt(name string) (string, string) {
	at := strings.LastIndex(name, ".")
	if at <= 0 {
		return name, ""
	}
	return name[:at], name[at:]
}

func attachedMailValue(mail *core.SourceMessage, native nativeRead) core.Value {
	files := make([]core.Value, len(mail.Attachments))
	for i, file := range mail.Attachments {
		files[i] = objectOf(
			fld("nom", nullableTextValue(nilIfEmpty(file.Name))), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(file.Type)),
			fld("taille", core.IntValue(file.Size)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("expediteur", nullableTextValue(senderOf(mail))),                         //nolint:misspell // internal key, translated at the boundary
		fld("date_paris", localTextValue(ptrString(mail.ReceivedAt), native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
		fld("objet", nullableTextValue(nilIfEmpty(mail.Subject))),                    //nolint:misspell // internal key, translated at the boundary
		fld("texte", core.StringValue(mail.Body)),                                    //nolint:misspell // internal key, translated at the boundary
		fld("pieces", core.ListValue(files)),                                         //nolint:misspell // internal key, translated at the boundary
	)
}

func senderOf(mail *core.SourceMessage) *string {
	if mail.Author.Name != "" {
		return ptrString(mail.Author.Name)
	}
	if mail.Author.Mail != "" {
		return ptrString(mail.Author.Mail)
	}
	return nil
}

func ptrString(text string) *string { return &text }

func nilIfEmpty(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
