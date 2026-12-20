// The content of a file, in memory: those of a mail here (ported from `telecharger_piece_detail` of
// `assistant/connecteurs/m365/connecteur.py`): a file as it is, an attached mail as an `.eml` with its text. A link to a
// hosted file and any other attached item are refused, each with its own words.

package m365

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	// maxFileBytes is the largest file read (`PIECE_LECTURE_MAX`).
	maxFileBytes = 100 << 20
	typeRawMail  = "message/rfc822"
	mailSuffix   = ".eml"
)

// graphFile is an attachment with its content, or with the kind of the item it holds.
type graphFile struct {
	graphAttachment
	Content []byte `json:"contentBytes"`
	Item    *struct {
		Type    string `json:"@odata.type"`
		Subject string `json:"subject"`
	} `json:"item"`
}

// ReadAttachment reads one file of a mail, of a chat or of a team channel: the channel says which (`voie_piece`).
func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	limit := int64(maxFileBytes)
	if query.MaxBytes > 0 {
		limit = query.MaxBytes
	}
	if query.ChannelType == core.ChannelMail || query.ChannelType == "" && query.ChannelRef == "" {
		return c.readMailFile(ctx, query, limit)
	}
	return c.readChatFile(ctx, query, limit)
}

func (c *Connector) readMailFile(ctx context.Context, query core.AttachmentQuery, limit int64) (core.AttachmentContent, error) {
	path, err := c.mailPath(query.MessageRef)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if strings.Trim(query.FileID, ". ") == "" {
		return core.AttachmentContent{}, c.refusedAttachment(graphFile{})
	}
	path += "/attachments/" + escapeID(query.FileID)
	var file graphFile
	// The content comes in base64, a third longer than the file, with the fields around it.
	if err := c.graph.getUpTo(ctx, path, nil, limit+limit/2+1<<20, &file); err != nil {
		return core.AttachmentContent{}, c.mailFailure(err)
	}
	if file.Type == typeFile {
		if size := int64(len(file.Content)); size > limit {
			return core.AttachmentContent{}, &core.ConnectorError{Code: core.CodeExternal,
				Reason: c.environment.Translator.T("msg.m365_graph.content_too_large",
					core.IntParam("size", size), core.IntParam("limit", limit))}
		}
		return core.AttachmentContent{Name: wire.SafeFileName(file.Name), Type: file.ContentType, Content: file.Content}, nil
	}
	if file.Type == typeItem {
		file = graphFile{}
		if err := c.graph.get(ctx, path+"?$expand=microsoft.graph.itemattachment/item", nil, &file); err != nil {
			return core.AttachmentContent{}, c.mailFailure(err)
		}
	}
	if !file.holdsMail() {
		return core.AttachmentContent{}, c.refusedAttachment(file)
	}
	raw, err := c.graph.getBytes(ctx, path+"/$value", limit)
	if err != nil {
		return core.AttachmentContent{}, c.mailFailure(err)
	}
	name := wire.SafeFileName(cmp.Or(file.Name, file.Item.Subject))
	if !strings.HasSuffix(strings.ToLower(name), mailSuffix) {
		name += mailSuffix
	}
	return core.AttachmentContent{Name: name, Type: typeRawMail, Content: raw.Body, Mail: attachedMail(raw.Body)}, nil
}

func (f graphFile) holdsMail() bool {
	return f.Type == typeItem && f.Item != nil &&
		slices.Contains([]string{typeMail, typeMeetingMail, typeMeetingRequest, typeMeetingResponse}, f.Item.Type)
}

func (c *Connector) refusedAttachment(file graphFile) error {
	tr := c.environment.Translator
	reason := tr.T("msg.m365_analyse.attachment_item_unknown")
	switch {
	case file.Type == typeCloudFile:
		reason = tr.T("msg.m365_analyse.attachment_cloud_reference")
	case file.Item != nil && providerCode(strings.TrimPrefix(file.Item.Type, typePrefix)) != "":
		reason = tr.T("msg.m365_analyse.attachment_item_type",
			core.StringParam("type", strings.TrimPrefix(file.Item.Type, typePrefix)))
	}
	return &core.ConnectorError{Code: core.CodeExternal, Reason: reason}
}

// attachedMail reads a raw mail. It never fails: what cannot be read is empty. The files of this mail have no id: they
// stay in the `.eml`.
func attachedMail(raw []byte) *core.SourceMessage {
	read, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return &core.SourceMessage{}
	}
	message := &core.SourceMessage{Subject: strings.TrimSpace(wire.DecodeHeader(read.Header.Get("Subject"))),
		InternetMessageID: strings.TrimSpace(read.Header.Get("Message-ID"))}
	if at, err := mail.ParseDate(read.Header.Get("Date")); err == nil {
		message.ReceivedAt = core.ToUTCISO(at)
	}
	from := read.Header.Get("From")
	parser := mail.AddressParser{WordDecoder: &wire.HeaderWords}
	if author, err := parser.Parse(from); err == nil {
		message.Author = core.SourcePerson{Name: author.Name, Mail: strings.ToLower(author.Address)}
	} else {
		message.Author.Name = strings.TrimSpace(wire.DecodeHeader(from))
	}
	body, err := io.ReadAll(read.Body)
	if err != nil {
		return message
	}
	parts := &mailParts{}
	parts.add(read.Header, body, 0)
	message.Body = wire.TruncateRunes(parts.text(), core.SourceBodyMaxRunes)
	message.Attachments, message.HasAttachments = parts.files, len(parts.files) > 0
	return message
}

// maxPartDepth bounds the parts inside parts.
const maxPartDepth = 20

// mailParts gathers the first plain text, the first HTML text and the files of a raw mail.
type mailParts struct {
	plain, html *string
	files       []core.SourceFile
}

// partHeader is the header of a mail or of one of its parts.
type partHeader interface{ Get(key string) string }

func (p *mailParts) add(header partHeader, raw []byte, depth int) {
	kind, parameters, err := mime.ParseMediaType(header.Get("Content-Type"))
	if (err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter)) || kind == "" {
		kind, parameters = "text/plain", map[string]string{}
	}
	if strings.HasPrefix(kind, "multipart/") && parameters["boundary"] != "" && depth < maxPartDepth {
		reader := multipart.NewReader(bytes.NewReader(raw), parameters["boundary"])
		for {
			part, err := reader.NextRawPart()
			if err != nil {
				return
			}
			content, err := io.ReadAll(part)
			if err != nil {
				return
			}
			p.add(part.Header, content, depth+1)
		}
	}
	content := wire.DecodeTransfer(raw, header.Get("Content-Transfer-Encoding"))
	disposition, named, _ := mime.ParseMediaType(header.Get("Content-Disposition"))
	name := wire.PartFileName(named["filename"], parameters["name"])
	text := map[string]**string{"text/plain": &p.plain, "text/html": &p.html}[kind]
	if text != nil && *text == nil && disposition != "attachment" && name == "" {
		decoded := wire.DecodeCharset(content, parameters["charset"])
		*text = &decoded
		return
	}
	if name == "" && kind == typeRawMail {
		if inner, err := mail.ReadMessage(bytes.NewReader(content)); err == nil {
			name = strings.TrimSpace(wire.DecodeHeader(inner.Header.Get("Subject")))
		}
	}
	p.files = append(p.files, core.SourceFile{Name: name, Type: kind, Size: int64(len(content))})
}

func (p *mailParts) text() string {
	switch {
	case p.plain != nil:
		return strings.TrimSpace(*p.plain)
	case p.html != nil:
		return plainText(*p.html)
	}
	return ""
}
