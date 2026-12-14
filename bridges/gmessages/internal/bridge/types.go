// REST API wire types for the loopback Google Messages bridge (see bridges/gmessages/API.md).
package bridge

// Version is the bridge binary and REST contract release version.
const Version = "0.1.0"

// ServiceName identifies this daemon in health responses.
const ServiceName = "visum-gmessages-bridge"

// MaxAttachmentBytes is the hard ceiling for decrypted attachment downloads (25 MiB, matching Visum's rest.PIECE_MAX).
const MaxAttachmentBytes = 25 * 1024 * 1024

// MaxRequestBodyBytes bounds JSON POST request payloads (64 KiB).
const MaxRequestBodyBytes = 64 * 1024

// MaxTextRunes caps outgoing plain-text message length (matching Visum's messaging connectors).
const MaxTextRunes = 4096

// Envelope wraps every 2xx JSON response.
type Envelope struct {
	OK      bool `json:"ok"`
	Results any  `json:"results"`
}

// ErrorEnvelope wraps every non-2xx JSON response.
type ErrorEnvelope struct {
	OK    bool      `json:"ok"`
	Error ErrorBody `json:"error"`
}

// ErrorBody describes a machine-readable bridge error without leaking secrets or user content.
type ErrorBody struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Certain    bool   `json:"certain"`
	RetryAfter int    `json:"retry_after,omitempty"`
}

// HealthResult is returned by GET /health.
type HealthResult struct {
	Service string `json:"service"`
	Version string `json:"version"`
	Status  string `json:"status"`
}

// SIMInfo describes one SIM card reported by Google Messages settings.
type SIMInfo struct {
	ParticipantID   string `json:"participant_id"`
	PhoneNumber     string `json:"phone_number,omitempty"`
	FormattedNumber string `json:"formatted_number,omitempty"`
	RCSEnabled      bool   `json:"rcs_enabled"`
	IsDefault       bool   `json:"is_default"`
	SIMNumber       int32  `json:"sim_number,omitempty"`
}

// StatusResult is returned by GET /status (never carries cookies, keys, or tokens).
type StatusResult struct {
	Paired          bool      `json:"paired"`
	LoggedIn        bool      `json:"logged_in"`
	Connected       bool      `json:"connected"`
	PhoneResponding bool      `json:"phone_responding"`
	State           string    `json:"state"`
	IsGoogleAccount bool      `json:"is_google_account"`
	SessionRevoked  bool      `json:"session_revoked"`
	ReadOnlyMode    bool      `json:"read_only_mode"`
	LastErrorCode   string    `json:"last_error_code"`
	SIMs            []SIMInfo `json:"sims"`
	IsDefaultSMSApp *bool     `json:"is_default_sms_app,omitempty"`
	StartedAt       string    `json:"started_at"`
	LastEventAt     string    `json:"last_event_at,omitempty"`
}

// Pagination carries opaque cursor metadata on list endpoints.
type Pagination struct {
	Limit      int    `json:"limit"`
	Count      int    `json:"count"`
	Total      *int64 `json:"total,omitempty"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
}

// ChatsListResult is the results payload of GET /chats.
type ChatsListResult struct {
	Data       []Chat     `json:"data"`
	Pagination Pagination `json:"pagination"`
}

// ParticipantsResult is the results payload of GET /chats/{conversation_id}/participants.
type ParticipantsResult struct {
	ConversationID string        `json:"conversation_id"`
	Data           []Participant `json:"data"`
}

// MessagesListResult is the results payload of GET /chats/{conversation_id}/messages.
type MessagesListResult struct {
	ConversationID string     `json:"conversation_id"`
	Data           []Message  `json:"data"`
	Pagination     Pagination `json:"pagination"`
}

// Chat represents one SMS, MMS, or RCS conversation.
type Chat struct {
	ID                    string        `json:"id"`
	Name                  string        `json:"name"`
	IsGroup               bool          `json:"is_group"`
	Protocol              string        `json:"protocol"`
	Status                string        `json:"status"`
	ReadOnly              bool          `json:"read_only"`
	Unread                bool          `json:"unread"`
	Pinned                bool          `json:"pinned"`
	LastMessageID         string        `json:"last_message_id"`
	LastMessageTimestamp  string        `json:"last_message_timestamp"`
	LastMessageTimestampU int64         `json:"last_message_timestamp_us"`
	MarkedUnreadTimestamp string        `json:"marked_unread_timestamp"`
	DefaultOutgoingID     string        `json:"default_outgoing_id"`
	Participants          []Participant `json:"participants"`
}

// Participant represents one conversation member reported by Google Messages.
type Participant struct {
	ID              string `json:"id"`
	Number          string `json:"number"`
	FormattedNumber string `json:"formatted_number"`
	IdentifierType  string `json:"identifier_type"`
	Name            string `json:"name"`
	FirstName       string `json:"first_name"`
	IsMe            bool   `json:"is_me"`
	IsVisible       bool   `json:"is_visible"`
	ContactID       string `json:"contact_id"`
	SIMNumber       int32  `json:"sim_number,omitempty"`
}

// Attachment describes one downloadable or pending media part of a message.
type Attachment struct {
	ID              string `json:"id"`
	Filename        string `json:"filename"`
	MimeType        string `json:"mime_type"`
	Size            int64  `json:"size"`
	Width           int64  `json:"width,omitempty"`
	Height          int64  `json:"height,omitempty"`
	Available       bool   `json:"available"`
	IsThumbnailOnly bool   `json:"is_thumbnail_only"`
	DownloadPath    string `json:"download_path"`
}

// Reaction records one reaction entry attached to a message.
type Reaction struct {
	Emoji          string   `json:"emoji"`
	ParticipantIDs []string `json:"participant_ids"`
}

// LinkPreview carries optional URL preview metadata attached to a message.
type LinkPreview struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Domain      string `json:"domain"`
}

// Message represents one SMS, MMS, RCS, or system tombstone message.
type Message struct {
	ID                    string       `json:"id"`
	ConversationID        string       `json:"conversation_id"`
	TmpID                 string       `json:"tmp_id"`
	Timestamp             string       `json:"timestamp"`
	TimestampUS           int64        `json:"timestamp_us"`
	Protocol              string       `json:"protocol"`
	Direction             string       `json:"direction"`
	IsFromMe              bool         `json:"is_from_me"`
	IsTombstone           bool         `json:"is_tombstone"`
	IsDeleted             bool         `json:"is_deleted"`
	Status                string       `json:"status"`
	SenderParticipantID   string       `json:"sender_participant_id"`
	SenderNumber          string       `json:"sender_number"`
	SenderFormattedNumber string       `json:"sender_formatted_number"`
	SenderIdentifierType  string       `json:"sender_identifier_type"`
	SenderName            string       `json:"sender_name"`
	Subject               string       `json:"subject"`
	Text                  string       `json:"text"`
	ReplyToID             string       `json:"reply_to_id"`
	Attachments           []Attachment `json:"attachments"`
	Reactions             []Reaction   `json:"reactions"`
	LinkPreview           *LinkPreview `json:"link_preview"`
}

// SendRequest is the JSON request body of POST /send.
type SendRequest struct {
	ConversationID string `json:"conversation_id"`
	Phone          string `json:"phone"`
	Text           string `json:"text"`
	ReplyToID      string `json:"reply_to_id"`
}

// SendResult is the results payload of POST /send (200 or 202).
type SendResult struct {
	ConversationID   string  `json:"conversation_id"`
	MessageID        *string `json:"message_id"`
	TmpID            string  `json:"tmp_id"`
	Status           string  `json:"status"`
	MessageStatus    string  `json:"message_status"`
	Timestamp        string  `json:"timestamp"`
	Pending          bool    `json:"pending"`
	IdempotentReplay bool    `json:"idempotent_replay"`
}

// ReadRequest is the JSON request body of POST /chats/{conversation_id}/read.
type ReadRequest struct {
	MessageID string `json:"message_id"`
}

// ReadResult is the results payload of POST /chats/{conversation_id}/read.
type ReadResult struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	MarkedRead     bool   `json:"marked_read"`
}
