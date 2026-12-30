// None of these handlers mutates remote read state or sends a message.
package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func (s *Server) handleListChats(rt *responseTracker, r *http.Request) {
	if !s.checkSessionReadyForRead(rt) {
		return
	}
	q := r.URL.Query()
	folder, err := parseFolderParam(q.Get("folder"))
	if err != nil {
		rt.writeError(http.StatusBadRequest, "invalid_request", err.Error(), true, 0)
		return
	}
	limit, err := parseLimitParam(q.Get("limit"))
	if err != nil {
		rt.writeError(http.StatusBadRequest, "invalid_request", err.Error(), true, 0)
		return
	}
	cursor, mirrored, err := decodeListCursor(q.Get("cursor"))
	if err != nil {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Invalid pagination cursor.", true, 0)
		return
	}

	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()
	var page chatPage
	mirror := s.backend.ChatMirror()
	if mirror != nil && folder == gmproto.ListConversationsRequest_INBOX && (cursor == nil || mirrored) {
		page, err = s.mirroredChats(ctx, mirror, limit, cursor)
	} else {
		page, err = s.phoneChats(ctx, folder, limit, cursor)
	}
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	chats := make([]Chat, 0, len(page.convs))
	for _, conv := range page.convs {
		if conv == nil {
			continue
		}
		s.backend.CacheConversation(conv)
		chats = append(chats, MapConversation(conv))
	}
	if len(chats) == 0 {
		page.next, page.changedBelow = "", false
	}
	rt.writeOK(http.StatusOK, ChatsListResult{
		Data: chats,
		Pagination: Pagination{
			Limit:        limit,
			Count:        len(chats),
			HasMore:      page.next != "",
			NextCursor:   page.next,
			ChangedBelow: page.changedBelow,
		},
	})
}

func (s *Server) phoneChats(
	ctx context.Context, folder gmproto.ListConversationsRequest_Folder, limit int, cursor *gmproto.Cursor,
) (chatPage, error) {
	resp, err := s.backend.ListConversations(ctx, folder, int64(limit), cursor)
	if err != nil {
		return chatPage{}, err
	}
	s.phoneSilent.Store(false)
	return chatPage{convs: resp.GetConversations(), next: EncodeCursor(resp.GetCursor())}, nil
}

func (s *Server) mirroredChats(ctx context.Context, mirror *ChatMirror, limit int, after *gmproto.Cursor) (chatPage, error) {
	mirror.reading.Lock()
	defer mirror.reading.Unlock()
	page, state := mirror.page(s.now(), limit, after, false)
	if state == mirrorStale {
		if err := mirror.waiting(s.now()); err != nil {
			return chatPage{}, err
		}
		ticket := mirror.begin()
		resp, err := s.backend.ListConversations(ctx, gmproto.ListConversationsRequest_INBOX, maxListLimit, nil)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				mirror.readFailed(s.now(), err)
			}
			return chatPage{}, err
		}
		s.phoneSilent.Store(false)
		mirror.store(ticket, s.now(), resp)
		page, state = mirror.page(s.now(), limit, after, true)
	}
	if state == mirrorBeyond {
		return s.phoneChats(ctx, gmproto.ListConversationsRequest_INBOX, limit, mirror.resumeCursor())
	}
	return page, nil
}

func (s *Server) handleGetChat(rt *responseTracker, r *http.Request, convID string) {
	if !s.checkSessionReadyForRead(rt) {
		return
	}
	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()
	conv, err := s.backend.GetConversation(ctx, convID)
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	if conv == nil || (conv.GetConversationID() == "" && conv.GetSomeKindOfGroupID().GetConversationID() == "") {
		rt.writeError(http.StatusNotFound, "not_found", "Conversation not found.", true, 0)
		return
	}
	s.backend.CacheConversation(conv)
	s.phoneSilent.Store(false)
	rt.writeOK(http.StatusOK, MapConversation(conv))
}

func (s *Server) handleGetParticipants(rt *responseTracker, r *http.Request, convID string) {
	if !s.checkSessionReadyForRead(rt) {
		return
	}
	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()
	conv, err := s.backend.GetConversation(ctx, convID)
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	if conv == nil || (conv.GetConversationID() == "" && conv.GetSomeKindOfGroupID().GetConversationID() == "") {
		rt.writeError(http.StatusNotFound, "not_found", "Conversation not found.", true, 0)
		return
	}
	s.backend.CacheConversation(conv)
	mapped := MapConversation(conv)
	s.phoneSilent.Store(false)
	rt.writeOK(http.StatusOK, ParticipantsResult{
		ConversationID: mapped.ID,
		Data:           mapped.Participants,
	})
}

func (s *Server) handleListMessages(rt *responseTracker, r *http.Request, convID string) {
	if !s.checkSessionReadyForRead(rt) {
		return
	}
	q := r.URL.Query()
	limit, err := parseLimitParam(q.Get("limit"))
	if err != nil {
		rt.writeError(http.StatusBadRequest, "invalid_request", err.Error(), true, 0)
		return
	}
	cursor, err := DecodeCursor(q.Get("cursor"))
	if err != nil {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Invalid pagination cursor.", true, 0)
		return
	}
	var hasSince bool
	var sinceTime time.Time
	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		sinceTime, err = time.Parse(time.RFC3339Nano, rawSince)
		if err != nil {
			rt.writeError(http.StatusBadRequest, "invalid_request", "Invalid since timestamp; expected RFC3339.", true, 0)
			return
		}
		sinceTime = sinceTime.UTC()
		hasSince = true
	}

	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()
	resp, err := s.backend.FetchMessages(ctx, convID, int64(limit), cursor)
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	conv := s.backend.CachedConversation(convID)
	rawMsgs := resp.GetMessages()
	items := make([]Message, 0, len(rawMsgs))
	crossedSince := false
	for _, m := range rawMsgs {
		if m == nil {
			continue
		}
		mapped, descriptors := MapMessage(m, convID, conv)
		s.backend.RememberMedia(descriptors)
		if hasSince && m.GetTimestamp() > 0 && time.UnixMicro(m.GetTimestamp()).UTC().Before(sinceTime) {
			crossedSince = true
			continue
		}
		items = append(items, mapped)
	}
	nextCursor := EncodeCursor(resp.GetCursor())
	if len(rawMsgs) == 0 || crossedSince {
		nextCursor = ""
	}
	total := resp.GetTotalMessages()
	s.phoneSilent.Store(false)
	rt.writeOK(http.StatusOK, MessagesListResult{
		ConversationID: convID,
		Data:           items,
		Pagination: Pagination{
			Limit:      limit,
			Count:      len(items),
			Total:      &total,
			HasMore:    nextCursor != "",
			NextCursor: nextCursor,
		},
	})
}

func (s *Server) handleDownloadAttachment(rt *responseTracker, r *http.Request, convID, msgID, partID string) {
	if !s.checkSessionReadyForRead(rt) {
		return
	}
	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()

	key := MediaKey{ConversationID: convID, MessageID: msgID, PartID: partID}
	desc, found, err := s.findAttachment(ctx, key)
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	if !found {
		rt.writeError(http.StatusNotFound, "not_found", "Attachment part not found.", true, 0)
		return
	}

	if desc.Size > MaxAttachmentBytes {
		rt.writeError(http.StatusRequestEntityTooLarge, "payload_too_large", "Attachment exceeds the 25 MiB limit.", true, 0)
		return
	}

	if desc.MediaID == "" && desc.ThumbnailMediaID != "" && desc.ActionMessageID != "" {
		if fullMsg, err := s.backend.GetFullSizeImage(ctx, msgID, desc.ActionMessageID); err == nil && fullMsg != nil {
			_, updated := MapMessage(fullMsg, convID, s.backend.CachedConversation(convID))
			s.backend.RememberMedia(updated)
			if refreshed, ok := s.backend.LookupMedia(key); ok && refreshed.MediaID != "" {
				desc = refreshed
			}
		}
	}

	var rc io.ReadCloser
	switch {
	case desc.MediaID != "":
		rc, err = s.backend.DownloadMedia(ctx, desc.MediaID, desc.DecryptionKey)
	case desc.ThumbnailMediaID != "":
		rc, err = s.backend.DownloadMedia(ctx, desc.ThumbnailMediaID, desc.ThumbnailDecryptionKey)
	case len(desc.InlineData) > 0:
		rc = io.NopCloser(bytes.NewReader(desc.InlineData))
	default:
		rt.writeError(http.StatusUnprocessableEntity, "attachment_unavailable", "Attachment has no downloadable media.", true, 0)
		return
	}
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(io.LimitReader(rc, MaxAttachmentBytes+1))
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	if len(data) > MaxAttachmentBytes {
		rt.writeError(http.StatusRequestEntityTooLarge, "payload_too_large", "Attachment exceeds the 25 MiB limit.", true, 0)
		return
	}

	writeAttachment(rt, desc, data)
}

func writeAttachment(rt *responseTracker, desc MediaDescriptor, data []byte) {
	mimeType := desc.MimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	safeName := SanitizeASCIIFilename(desc.Filename)
	rt.status = http.StatusOK
	rt.wrote = true
	rt.w.Header().Set("Content-Type", mimeType)
	rt.w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	rt.w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName))
	rt.w.Header().Set("X-Attachment-Filename", safeName)
	rt.w.Header().Set("X-Content-Type-Options", "nosniff")
	rt.w.Header().Set("Cache-Control", "no-store")
	rt.w.WriteHeader(http.StatusOK)
	_, _ = rt.w.Write(data)
}

func (s *Server) findAttachment(ctx context.Context, key MediaKey) (MediaDescriptor, bool, error) {
	if desc, found := s.backend.LookupMedia(key); found {
		return desc, true, nil
	}
	var cursor *gmproto.Cursor
	for range maxAttachmentScanPages {
		resp, err := s.backend.FetchMessages(ctx, key.ConversationID, maxAttachmentScan, cursor)
		if err != nil {
			return MediaDescriptor{}, false, err
		}
		s.rememberPageMedia(key.ConversationID, resp.GetMessages())
		if desc, found := s.backend.LookupMedia(key); found {
			return desc, true, nil
		}
		next := resp.GetCursor()
		if len(resp.GetMessages()) == 0 || next.GetLastItemID() == "" || sameCursor(cursor, next) {
			break
		}
		cursor = next
	}
	return MediaDescriptor{}, false, nil
}

func (s *Server) rememberPageMedia(convID string, msgs []*gmproto.Message) {
	conv := s.backend.CachedConversation(convID)
	for _, m := range msgs {
		if m == nil {
			continue
		}
		_, descs := MapMessage(m, convID, conv)
		s.backend.RememberMedia(descs)
	}
}

func sameCursor(a, b *gmproto.Cursor) bool {
	return a.GetLastItemID() == b.GetLastItemID() && a.GetLastItemTimestamp() == b.GetLastItemTimestamp()
}
