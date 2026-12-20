// How a file is attached to a draft (ported from `_joindre` of `assistant/connecteurs/m365/connecteur.py` and
// `televerser_morceau` of `graph.py`): in one request when it is small or an image of the body, in parts otherwise.

package m365

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const typeUnknownFile = "application/octet-stream"

type outgoingFile struct {
	Kind      string `json:"@odata.type"`
	Name      string `json:"name"`
	Type      string `json:"contentType"`
	Content   string `json:"contentBytes"`
	Inline    bool   `json:"isInline,omitempty"`
	ContentID string `json:"contentId,omitempty"`
}

type uploadSession struct {
	Item struct {
		Kind string `json:"attachmentType"`
		Name string `json:"name"`
		Size int64  `json:"size"`
		Type string `json:"contentType"`
	} `json:"AttachmentItem"`
}

// attach adds one file. Whether it is whole is judged on the draft read again.
func (d *mailDraft) attach(ctx context.Context, file core.OutgoingFile) error {
	size, kind := int64(len(file.Content)), cmp.Or(file.Type, typeUnknownFile)
	if file.ContentID != "" || !core.NeedsUploadSession(size) {
		_, err := d.graph.write(ctx, http.MethodPost, d.path+"/attachments", outgoingFile{Kind: "#microsoft.graph.fileAttachment",
			Name: file.Name, Type: kind, Content: base64.StdEncoding.EncodeToString(file.Content),
			Inline: file.ContentID != "", ContentID: file.ContentID})
		return err
	}
	session := uploadSession{}
	session.Item.Kind, session.Item.Name, session.Item.Size, session.Item.Type = "file", file.Name, size, kind
	response, err := d.graph.write(ctx, http.MethodPost, d.path+"/attachments/createUploadSession", session)
	if err != nil {
		return err
	}
	address := replyOf[struct {
		URL string `json:"uploadUrl"`
	}](response).URL
	if !isHTTPS(address) {
		return d.refusal("msg.m365_connecteur.no_upload_url", core.StringParam("name", file.Name)) //nolint:misspell // catalogue key shared with Python
	}
	for _, part := range core.UploadParts(size) {
		// The address is a secret of its own: it gets no token, and no error shows it.
		_, err := d.graph.http.Do(ctx, connectors.Request{Method: http.MethodPut, URL: address, HidePath: true,
			Body: file.Content[part.First : part.Last+1], ContentType: typeUnknownFile,
			Header: http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", part.First, part.Last, size)}}})
		if err != nil {
			failure := certain(err)
			if failure.Code == core.CodeAuthRequired { // it is this address that is refused, not the owner
				failure.Code = core.CodeExternal
			}
			return failure
		}
	}
	return nil
}
