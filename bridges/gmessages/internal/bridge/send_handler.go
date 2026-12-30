package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

const readbackTimeout = 3 * time.Second

func decodeStrictJSON(r *http.Request, dst any) (int, string, string) {
	if r.Body == nil {
		return http.StatusBadRequest, "invalid_request", "Request body is required."
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxRequestBodyBytes+1))
	if err != nil {
		return http.StatusBadRequest, "invalid_request", "Could not read request body."
	}
	if len(raw) > MaxRequestBodyBytes {
		return http.StatusRequestEntityTooLarge, "payload_too_large", "Request body exceeds the 64 KiB limit."
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return http.StatusBadRequest, "invalid_request", "Request body is empty."
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return http.StatusBadRequest, "invalid_request", "Malformed JSON body or unknown field."
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return http.StatusBadRequest, "invalid_request", "Unexpected trailing content in JSON body."
	}
	return 0, "", ""
}

func (s *Server) checkSessionReadyForWrite(rt *responseTracker) bool {
	st := s.backend.Status()
	switch st.State {
	case "unpaired":
		rt.writeError(http.StatusUnauthorized, "session_unpaired", "Google Messages session is not paired.", true, 0)
		return false
	case "revoked":
		rt.writeError(http.StatusUnauthorized, "session_revoked", "Google Messages session was unpaired or revoked; re-pair the bridge.", true, 0)
		return false
	case "disconnected", "connecting", "phone_unreachable":
		rt.writeError(http.StatusPreconditionFailed, "bridge_not_connected", "Bridge is not connected to the paired phone; write refused before send.", true, 0)
		return false
	default:
		return true
	}
}

func classifyPreSendError(err error) (int, string, string, int) {
	switch {
	case errors.Is(err, ErrNotPaired):
		return http.StatusUnauthorized, "session_unpaired", "Google Messages session is not paired.", 0
	case errors.Is(err, ErrSessionRevoked), isLibGMCredentialError(err):
		return http.StatusUnauthorized, "session_revoked", "Google Messages session was unpaired or revoked; re-pair the bridge.", 0
	case errors.Is(err, libgm.ErrClientIsNil), errors.Is(err, libgm.ErrConnectionClosed):
		return http.StatusPreconditionFailed, "bridge_not_connected", "Bridge disconnected before send.", 0
	default:
		var httpErr events.HTTPError
		if errors.As(err, &httpErr) && httpErr.Resp != nil {
			if httpErr.Resp.StatusCode == http.StatusTooManyRequests {
				return http.StatusTooManyRequests, "rate_limited", "Upstream Google Messages rate limit reached.", retryAfterFromErr(err)
			}
			if httpErr.Resp.StatusCode == http.StatusNotFound {
				return http.StatusNotFound, "not_found", "Target conversation not found.", 0
			}
		}
		return http.StatusUnprocessableEntity, "upstream_rejected", "Could not resolve target conversation before send.", 0
	}
}

func (s *Server) handleSend(rt *responseTracker, r *http.Request) {
	if s.readOnly {
		rt.writeError(http.StatusForbidden, "bridge_read_only", "Bridge is running in read-only mode.", true, 0)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !ValidateIdempotencyKey(idemKey) {
		rt.writeError(http.StatusBadRequest, "idempotency_key_required", "A valid Idempotency-Key header is required on POST /send.", true, 0)
		return
	}
	req, ok := decodeSendRequest(rt, r)
	if !ok {
		return
	}

	payloadHash := HashSendPayload(req)
	// A known key is resolved before the connectivity check: a sent or uncertain send is never masked as a certain 412.
	if existingOutcome, existingRec, found := s.idempotency.Lookup(idemKey, payloadHash); found {
		s.writeKnownSend(rt, existingOutcome, existingRec)
		return
	}

	if !s.checkSessionReadyForWrite(rt) {
		return
	}

	outcome, rec, err := s.idempotency.Begin(idemKey, payloadHash, s.newTmpID())
	if err != nil {
		rt.writeError(http.StatusPreconditionFailed, "bridge_not_connected", "Failed to persist idempotency record before send.", true, 0)
		return
	}
	if s.writeKnownSend(rt, outcome, rec) {
		return
	}

	failCertain := func(status int, code, msg string, retryAfter int) {
		// Nothing was sent: the key is released, so the owner can retry once the issue is fixed.
		_ = s.idempotency.Release(idemKey)
		rt.writeError(status, code, msg, true, retryAfter)
	}
	failUncertain := func(status int, code, msg string) {
		body := ErrorBody{Code: code, Message: msg, Certain: false}
		_ = s.idempotency.CompleteError(idemKey, IdempotencyUncertain, status, body)
		rt.writeError(status, code, msg, false, 0)
	}

	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()

	conv, ok := s.resolveSendConversation(ctx, req, failCertain)
	if !ok {
		return
	}
	s.backend.CacheConversation(conv)

	if conv.GetReadOnly() && !conv.GetIsGroupChat() {
		failCertain(http.StatusUnprocessableEntity, "conversation_read_only", "Target conversation is read-only.", 0)
		return
	}

	convID := sendConversationID(conv)
	tmpID := rec.TmpID
	gmReq := s.buildSendMessageRequest(conv, req, tmpID)

	echoCh, cancelEcho := s.backend.RegisterEchoWaiter(tmpID)
	defer cancelEcho()

	// Single attempt only: never retry SendMessage inside the bridge.
	resp, sendErr := s.backend.SendMessage(ctx, gmReq)
	if sendErr != nil {
		s.handleSendRPCError(sendErr, failCertain, failUncertain)
		return
	}

	if resp.GetStatus() == gmproto.SendMessageResponse_SUCCESS {
		s.finishAcceptedSend(rt, r, idemKey, convID, tmpID, echoCh, failUncertain)
		return
	}
	failRefusedSend(resp, failCertain, failUncertain)
}

func decodeSendRequest(rt *responseTracker, r *http.Request) (SendRequest, bool) {
	var req SendRequest
	if st, code, msg := decodeStrictJSON(r, &req); st != 0 {
		rt.writeError(st, code, msg, true, 0)
		return req, false
	}
	req.ConversationID = strings.TrimSpace(req.ConversationID)
	req.Phone = strings.TrimSpace(req.Phone)
	req.ReplyToID = strings.TrimSpace(req.ReplyToID)

	if (req.ConversationID == "") == (req.Phone == "") {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Provide exactly one of conversation_id or phone.", true, 0)
		return req, false
	}
	if req.Phone != "" && !ValidateE164(req.Phone) {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Phone must be a valid E.164 number.", true, 0)
		return req, false
	}
	if strings.TrimSpace(req.Text) == "" {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Message text must not be empty.", true, 0)
		return req, false
	}
	if utf8.RuneCountInString(req.Text) > MaxTextRunes {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Message text exceeds maximum length.", true, 0)
		return req, false
	}
	return req, true
}

func (s *Server) writeKnownSend(rt *responseTracker, outcome BeginOutcome, rec *IdempotencyRecord) bool {
	switch outcome {
	case BeginConflict:
		rt.writeError(http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different payload.", true, 0)
	case BeginInFlight:
		rt.writeError(http.StatusConflict, "idempotency_in_flight", "A send with this Idempotency-Key is already in progress.", true, 0)
	case BeginReplay:
		s.writeIdempotentReplay(rt, rec)
	case BeginAcquired:
		return false
	}
	return true
}

func sendConversationID(conv *gmproto.Conversation) string {
	if id := conv.GetConversationID(); id != "" {
		return id
	}
	return conv.GetSomeKindOfGroupID().GetConversationID()
}

func (s *Server) resolveSendConversation(
	ctx context.Context,
	req SendRequest,
	failCertain func(status int, code, msg string, retryAfter int),
) (*gmproto.Conversation, bool) {
	var conv *gmproto.Conversation
	var lookupErr error
	if req.ConversationID != "" {
		conv = s.backend.CachedConversation(req.ConversationID)
		if conv == nil || conv.GetDefaultOutgoingID() == "" {
			conv, lookupErr = s.backend.GetConversation(ctx, req.ConversationID)
		}
	} else {
		conv, lookupErr = s.backend.GetOrCreateConversation(ctx, req.Phone)
	}
	if lookupErr != nil {
		st, code, msg, ra := classifyPreSendError(lookupErr)
		failCertain(st, code, msg, ra)
		return nil, false
	}
	if conv == nil || sendConversationID(conv) == "" {
		if req.ConversationID != "" {
			failCertain(http.StatusNotFound, "not_found", "Target conversation not found.", 0)
		} else {
			failCertain(http.StatusUnprocessableEntity, "upstream_rejected", "Could not resolve conversation for phone number.", 0)
		}
		return nil, false
	}
	return conv, true
}

func (s *Server) buildSendMessageRequest(conv *gmproto.Conversation, req SendRequest, tmpID string) *gmproto.SendMessageRequest {
	convID := sendConversationID(conv)
	gmReq := &gmproto.SendMessageRequest{
		ConversationID: convID,
		MessagePayload: &gmproto.MessagePayload{
			TmpID:          tmpID,
			ConversationID: convID,
			ParticipantID:  conv.GetDefaultOutgoingID(),
			MessageInfo: []*gmproto.MessageInfo{{
				Data: &gmproto.MessageInfo_MessageContent{
					MessageContent: &gmproto.MessageContent{Content: req.Text},
				},
			}},
			TmpID2: tmpID,
		},
		SIMPayload: s.backend.ResolveSIMPayload(conv),
		TmpID:      tmpID,
	}
	if req.ReplyToID != "" {
		gmReq.Reply = &gmproto.ReplyPayload{MessageID: req.ReplyToID}
	}
	return gmReq
}

func failRefusedSend(
	resp *gmproto.SendMessageResponse,
	failCertain func(status int, code, msg string, retryAfter int),
	failUncertain func(status int, code, msg string),
) {
	switch resp.GetStatus() {
	case gmproto.SendMessageResponse_FAILURE_4:
		failCertain(http.StatusUnprocessableEntity, "not_default_sms_app", "Phone reports Google Messages is not the default SMS app.", 0)
	case gmproto.SendMessageResponse_UNKNOWN:
		if resp.GetGoogleAccountSwitch() != nil && strings.ContainsRune(resp.GetGoogleAccountSwitch().GetAccount(), '@') {
			failCertain(http.StatusUnprocessableEntity, "account_switch_required", "Phone requested a Google account switch before sending.", 0)
			return
		}
		failUncertain(http.StatusBadGateway, "send_uncertain", "Phone returned an ambiguous send status; do not replay blindly.")
	case gmproto.SendMessageResponse_FAILURE_2, gmproto.SendMessageResponse_FAILURE_3:
		failUncertain(http.StatusBadGateway, "send_uncertain", "Phone reported an ambiguous send failure; do not replay blindly.")
	case gmproto.SendMessageResponse_SUCCESS:
	default:
		failUncertain(http.StatusBadGateway, "send_uncertain", "Phone returned an unrecognized send status; do not replay blindly.")
	}
}

func (s *Server) finishAcceptedSend(
	rt *responseTracker,
	r *http.Request,
	idemKey, convID, tmpID string,
	echoCh <-chan *gmproto.Message,
	failUncertain func(status int, code, msg string),
) {
	echoed := s.waitForEcho(r.Context(), convID, tmpID, echoCh)
	if echoed == nil || echoed.GetMessageID() == "" {
		res := SendResult{
			ConversationID:   convID,
			MessageID:        nil,
			TmpID:            tmpID,
			Status:           "pending",
			MessageStatus:    gmproto.MessageStatusType_OUTGOING_SENDING.String(),
			Timestamp:        s.now().UTC().Format(time.RFC3339),
			Pending:          true,
			IdempotentReplay: false,
		}
		_ = s.idempotency.CompleteSuccess(idemKey, http.StatusAccepted, res)
		rt.writeOK(http.StatusAccepted, res)
		return
	}
	status := echoed.GetMessageStatus().GetStatus()
	if isOutgoingFailureStatus(status) {
		failUncertain(http.StatusBadGateway, "send_uncertain",
			"Phone reported the outgoing message as "+status.String()+"; check the conversation before retrying.")
		return
	}
	id := echoed.GetMessageID()
	ts := FormatMicrosUTC(echoed.GetTimestamp())
	if ts == "" {
		ts = s.now().UTC().Format(time.RFC3339)
	}
	msgStatus := status.String()
	if msgStatus == "" || msgStatus == gmproto.MessageStatusType_STATUS_UNKNOWN.String() {
		msgStatus = gmproto.MessageStatusType_OUTGOING_COMPLETE.String()
	}
	res := SendResult{
		ConversationID:   convID,
		MessageID:        &id,
		TmpID:            tmpID,
		Status:           "sent",
		MessageStatus:    msgStatus,
		Timestamp:        ts,
		Pending:          false,
		IdempotentReplay: false,
	}
	_ = s.idempotency.CompleteSuccess(idemKey, http.StatusOK, res)
	rt.writeOK(http.StatusOK, res)
}

func isOutgoingFailureStatus(status gmproto.MessageStatusType) bool {
	return status == gmproto.MessageStatusType_OUTGOING_CANCELED ||
		strings.Contains(status.String(), "OUTGOING_FAILED_")
}

func (s *Server) handleSendRPCError(
	err error,
	failCertain func(status int, code, msg string, retryAfter int),
	failUncertain func(status int, code, msg string),
) {
	switch {
	case errors.Is(err, ErrNotPaired):
		failCertain(http.StatusUnauthorized, "session_unpaired", "Google Messages session is not paired.", 0)
	case errors.Is(err, ErrSessionRevoked), isLibGMCredentialError(err):
		failCertain(http.StatusUnauthorized, "session_revoked", "Google Messages session was unpaired or revoked; re-pair the bridge.", 0)
	case errors.Is(err, libgm.ErrResponseWasAccountChange):
		failCertain(http.StatusUnprocessableEntity, "account_switch_required", "Phone requested a Google account switch before sending.", 0)
	case errors.Is(err, libgm.ErrPhoneNotResponding), errors.Is(err, context.DeadlineExceeded):
		failUncertain(http.StatusGatewayTimeout, "phone_timeout", "Timed out waiting for the paired phone after send; do not replay blindly.")
	default:
		var httpErr events.HTTPError
		if errors.As(err, &httpErr) && httpErr.Resp != nil {
			code := httpErr.Resp.StatusCode
			if code == http.StatusTooManyRequests {
				failCertain(http.StatusTooManyRequests, "rate_limited", "Upstream Google Messages rate limit reached.", retryAfterFromErr(err))
				return
			}
			if code >= 400 && code < 500 {
				failCertain(http.StatusUnprocessableEntity, "upstream_rejected", "Google Messages rejected the send request before delivery.", 0)
				return
			}
		}
		failUncertain(http.StatusBadGateway, "send_uncertain", "Send outcome is uncertain; check the conversation before retrying.")
	}
}

func (s *Server) waitForEcho(ctx context.Context, convID, tmpID string, echoCh <-chan *gmproto.Message) *gmproto.Message {
	timer := time.NewTimer(s.echoWait)
	defer timer.Stop()
	select {
	case msg, ok := <-echoCh:
		if ok && msg != nil && msg.GetMessageID() != "" {
			return msg
		}
	case <-timer.C:
	case <-ctx.Done():
		return nil
	}
	rbCtx, cancel := context.WithTimeout(ctx, readbackTimeout)
	defer cancel()
	resp, err := s.backend.FetchMessages(rbCtx, convID, 10, nil)
	if err != nil {
		return nil
	}
	for _, m := range resp.GetMessages() {
		if m != nil && m.GetTmpID() == tmpID && m.GetMessageID() != "" {
			return m
		}
	}
	return nil
}

func (s *Server) writeIdempotentReplay(rt *responseTracker, rec *IdempotencyRecord) {
	if rec == nil {
		rt.writeError(http.StatusBadGateway, "send_uncertain", "Previous send outcome is uncertain; do not replay blindly.", false, 0)
		return
	}
	switch rec.State {
	case IdempotencySucceeded:
		if rec.SendResult != nil {
			res := cloneSendResult(*rec.SendResult)
			res.IdempotentReplay = true
			status := rec.HTTPStatus
			if status == 0 {
				status = http.StatusOK
			}
			rt.writeOK(status, res)
			return
		}
	case IdempotencyFailedCertain:
		if rec.ErrorBody != nil {
			status := rec.HTTPStatus
			if status == 0 {
				status = http.StatusUnprocessableEntity
			}
			rt.writeError(status, rec.ErrorBody.Code, rec.ErrorBody.Message, true, rec.ErrorBody.RetryAfter)
			return
		}
	case IdempotencyInFlight, IdempotencyUncertain:
	}
	rt.writeError(http.StatusBadGateway, "send_uncertain", "Previous send attempt outcome is uncertain; do not replay blindly.", false, 0)
}

func (s *Server) handleMarkRead(rt *responseTracker, r *http.Request, convID string) {
	if s.readOnly {
		rt.writeError(http.StatusForbidden, "bridge_read_only", "Bridge is running in read-only mode.", true, 0)
		return
	}
	var req ReadRequest
	if st, code, msg := decodeStrictJSON(r, &req); st != 0 {
		rt.writeError(st, code, msg, true, 0)
		return
	}
	req.MessageID = strings.TrimSpace(req.MessageID)
	if req.MessageID == "" {
		rt.writeError(http.StatusBadRequest, "invalid_request", "message_id is required.", true, 0)
		return
	}
	if !s.checkSessionReadyForWrite(rt) {
		return
	}
	ctx, cancel := s.rpcContext(r.Context())
	defer cancel()
	if err := s.backend.MarkRead(ctx, convID, req.MessageID); err != nil {
		s.writeReadError(rt, err)
		return
	}
	rt.writeOK(http.StatusOK, ReadResult{
		ConversationID: convID,
		MessageID:      req.MessageID,
		MarkedRead:     true,
	})
}
