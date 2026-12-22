// Read-only HTTP handlers for listing conversations, participants, messages, and downloading decrypted attachments.
// None of these handlers ever mutate remote read state or send messages.
package bridge

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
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
	cursor, err := DecodeCursor(q.Get("cursor"))
	if err != nil {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Invalid pagination cursor.", true, 0)
		return
	}

	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()
	resp, err := s.backend.ListConversations(ctx, folder, int64(limit), cursor)
	if err != nil {
		s.writeReadError(rt, err)
		return
	}
	convs := resp.GetConversations()
	chats := make([]Chat, 0, len(convs))
	for _, conv := range convs {
		if conv == nil {
			continue
		}
		s.backend.CacheConversation(conv)
		chats = append(chats, MapConversation(conv))
	}
	nextCursor := EncodeCursor(resp.GetCursor())
	if len(chats) == 0 {
		nextCursor = ""
	}
	s.phoneSilent.Store(false)
	rt.writeOK(http.StatusOK, ChatsListResult{
		Data: chats,
		Pagination: Pagination{
			Limit:      limit,
			Count:      len(chats),
			HasMore:    nextCursor != "",
			NextCursor: nextCursor,
		},
	})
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
	desc, found := s.backend.LookupMedia(key)
	if !found {
		resp, err := s.backend.FetchMessages(ctx, convID, maxAttachmentScan, nil)
		if err != nil {
			s.writeReadError(rt, err)
			return
		}
		conv := s.backend.CachedConversation(convID)
		for _, m := range resp.GetMessages() {
			if m == nil {
				continue
			}
			_, descs := MapMessage(m, convID, conv)
			s.backend.RememberMedia(descs)
		}
		desc, found = s.backend.LookupMedia(key)
		if !found {
			rt.writeError(http.StatusNotFound, "not_found", "Attachment part not found.", true, 0)
			return
		}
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

	var (
		rc  io.ReadCloser
		err error
	)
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
