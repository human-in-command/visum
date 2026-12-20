// The content of a file of a chat or of a team channel, in memory (ported from `telecharger_piece_chat` and
// `telecharger_image_chat` of `assistant/connecteurs/m365/connecteur.py`). A shared file is a link of the message: Graph
// gives for it an address that opens by itself, read without the token of the owner. A pasted image is read from Graph.

package m365

import (
	"cmp"
	"context"
	"encoding/base64"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// imageExtensions are the extensions of the images Teams keeps.
var imageExtensions = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
	"image/webp": ".webp", "image/bmp": ".bmp", "image/x-ms-bmp": ".bmp", "image/tiff": ".tif", "image/svg+xml": ".svg",
	"image/heic": ".heic", "image/avif": ".avif"}

// teamChannel splits the reference of a team channel, `team/channel`. A chat has no slash.
func teamChannel(ref string) (team, channel string, ok bool) {
	team, channel, _ = strings.Cut(ref, "/")
	return team, channel, !isBlankID(team) && !isBlankID(channel)
}

func teamChannelPath(team, channel string) string {
	return "/teams/" + escapeID(team) + "/channels/" + escapeID(channel) + "/messages"
}

// chatMessagePath is the address of a message of a chat, of a team channel, or of a reply there.
func (c *Connector) chatMessagePath(query core.AttachmentQuery) (string, error) {
	if isBlankID(query.ChannelRef) || isBlankID(query.MessageRef) {
		return "", c.fileFailure("msg.m365_connecteur.chat_attachment_not_found") //nolint:misspell // catalogue key shared with Python
	}
	team, channel, ok := teamChannel(query.ChannelRef)
	if !ok {
		return "/chats/" + escapeID(query.ChannelRef) + "/messages/" + escapeID(query.MessageRef), nil
	}
	path := teamChannelPath(team, channel) + "/"
	if !isBlankID(query.ParentRef) {
		path += escapeID(query.ParentRef) + "/replies/"
	}
	return path + escapeID(query.MessageRef), nil
}

// readChatFile reads a file of a message. The message is read first: it says where its files are.
func (c *Connector) readChatFile(ctx context.Context, query core.AttachmentQuery, limit int64) (core.AttachmentContent, error) {
	path, err := c.chatMessagePath(query)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	var message graphChatMessage
	address := path
	if strings.HasPrefix(path, "/chats/") {
		address = "/me" + path // the way every other read of a chat takes
	}
	if err := c.graph.get(ctx, address, nil, &message); err != nil {
		return core.AttachmentContent{}, err
	}
	if query.FileID != "" {
		for _, attachment := range message.Attachments {
			if attachment.ID == query.FileID {
				return c.readSharedFile(ctx, attachment, limit)
			}
		}
		_, images := message.Body.chatText()
		at := slices.IndexFunc(images, func(image core.SourceFile) bool { return image.ID == query.FileID })
		if at >= 0 && isHostedID(query.FileID) {
			return c.readHostedImage(ctx, path, images[at], limit)
		}
	}
	return core.AttachmentContent{}, c.fileFailure("msg.m365_connecteur.chat_attachment_not_found") //nolint:misspell // catalogue key shared with Python
}

// isHostedID says whether the id of an image can be put in a path as it is, already encoded. It comes from the HTML of
// the message, that anybody in the chat writes: it must not lead elsewhere.
func isHostedID(id string) bool {
	decoded, err := url.PathUnescape(id)
	return err == nil && !isBlankID(decoded) && !strings.ContainsAny(decoded, `/\?#`)
}

func (c *Connector) readHostedImage(ctx context.Context, messagePath string, image core.SourceFile, limit int64) (core.AttachmentContent, error) {
	content, err := c.graph.getBytes(ctx, messagePath+"/hostedContents/"+image.ID+"/$value", limit)
	if hasStatus(err, http.StatusForbidden, http.StatusNotFound) {
		return core.AttachmentContent{}, c.refusedFile("msg.m365_connecteur.image_not_accessible", err) //nolint:misspell // catalogue key shared with Python
	}
	if err != nil {
		return core.AttachmentContent{}, err
	}
	kind := mediaType(content)
	return core.AttachmentContent{Name: image.Name + imageExtensions[kind], Type: kind, Content: content.Body}, nil
}

func (c *Connector) readSharedFile(ctx context.Context, attachment graphChatAttachment, limit int64) (core.AttachmentContent, error) {
	if !isHTTPS(attachment.ContentURL) {
		return core.AttachmentContent{}, c.fileFailure("msg.m365_connecteur.attachment_without_link", //nolint:misspell // catalogue key shared with Python
			core.StringParam("name", attachment.Name), core.StringParam("type", attachment.ContentType))
	}
	var item struct {
		Name     string    `json:"name"`
		Size     int64     `json:"size"`
		Folder   *struct{} `json:"folder"`
		Download string    `json:"@microsoft.graph.downloadUrl"`
	}
	share := "u!" + base64.RawURLEncoding.EncodeToString([]byte(attachment.ContentURL))
	err := c.graph.get(ctx, "/shares/"+share+"/driveItem", nil, &item)
	if hasStatus(err, http.StatusForbidden, http.StatusNotFound) {
		return core.AttachmentContent{}, c.refusedFile("msg.m365_connecteur.file_not_accessible", err) //nolint:misspell // catalogue key shared with Python
	}
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if item.Folder != nil || !isHTTPS(item.Download) {
		return core.AttachmentContent{}, c.fileFailure("msg.m365_connecteur.link_not_a_file") //nolint:misspell // catalogue key shared with Python
	}
	if item.Size > limit {
		return core.AttachmentContent{}, c.fileFailure("msg.m365_graph.file_too_large",
			core.IntParam("size", item.Size), core.IntParam("limit", limit))
	}
	// This address is a secret of its own, and it is not one of Graph: it gets no token, and no error shows it.
	content, err := c.graph.http.Do(ctx, connectors.Request{Method: http.MethodGet, URL: item.Download, HidePath: true,
		MaxBytes: limit})
	if failure := asFailure(err); failure != nil && failure.Status != 0 && !isSuccess(failure.Status) {
		return core.AttachmentContent{}, c.refusedFile("msg.m365_graph.download_refused", err)
	}
	if err != nil {
		return core.AttachmentContent{}, err
	}
	return core.AttachmentContent{Name: wire.SafeFileName(cmp.Or(item.Name, attachment.Name)), Type: mediaType(content),
		Content: content.Body}, nil
}

func isHTTPS(address string) bool { return strings.HasPrefix(strings.ToLower(address), "https://") }

func isSuccess(status int) bool { return status >= 200 && status < 300 }

// mediaType is the type of an answer without its parameters, "" when it has none.
func mediaType(response *connectors.Response) string {
	kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	return kind
}

func (c *Connector) fileFailure(key string, params ...core.Param) error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: c.environment.Translator.T(key, params...)}
}

// refusedFile tells a refusal in the words of the file, with its status.
func (c *Connector) refusedFile(key string, err error) error {
	status := asFailure(err).Status
	return &core.ConnectorError{Code: core.CodeExternal, Status: status,
		Reason: c.environment.Translator.T(key, core.IntParam("status", int64(status)))}
}
