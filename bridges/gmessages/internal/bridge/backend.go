// Bridge backend interface and live libgm client manager.
//
// LiveBackend isolates all mautrix/gmessages libgm interactions, enforces zerolog.Nop() so upstream library
// logs can never emit message content, contacts, cookies, or keys, persists refreshed sessions in 0600 mode,
// and maintains bounded in-memory caches for conversation metadata, SIM settings, attachment keys, and send echoes.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
	"go.mau.fi/util/exhttp"
)

const (
	maxCachedConversations = 1024
	maxCachedMedia         = 4096
)

// ErrNotPaired indicates that no paired Google Messages session is loaded.
var ErrNotPaired = errors.New("google messages session is not paired")

// ErrSessionRevoked indicates that the Google Messages session was unpaired, logged out, or rejected.
var ErrSessionRevoked = errors.New("google messages session revoked")

// ErrUpstreamServerError is returned by the no-retry write transport on HTTP 5xx so libgm never retries POST /send.
var ErrUpstreamServerError = errors.New("upstream google messages returned server error on write")

type noRetryOnSendContextKey struct{}

type noRetryWriteTransport struct {
	base http.RoundTripper
}

func (t *noRetryWriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err != nil {
		return res, err
	}
	if req.Context().Value(noRetryOnSendContextKey{}) != nil && res != nil && res.StatusCode >= http.StatusInternalServerError {
		if res.Body != nil {
			_ = res.Body.Close()
		}
		return nil, ErrUpstreamServerError
	}
	return res, nil
}

// NewLibGMHTTPSettings returns bounded HTTP settings for libgm with a transport that aborts HTTP 5xx
// immediately on outbound send contexts so libgm's internal 3x retry loop can never replay a send.
func NewLibGMHTTPSettings() exhttp.ClientSettings {
	settings := exhttp.SensibleClientSettings.WithGlobalTimeout(60 * time.Second)
	settings.TransportOverride = func(cs exhttp.ClientSettings) http.RoundTripper {
		return &noRetryWriteTransport{base: cs.Configure(&http.Transport{})}
	}
	return settings
}

// Backend abstracts libgm operations so the HTTP server can be tested completely offline.
type Backend interface {
	Status() StatusResult
	ListConversations(ctx context.Context, folder gmproto.ListConversationsRequest_Folder, limit int64, cursor *gmproto.Cursor) (*gmproto.ListConversationsResponse, error)
	GetConversation(ctx context.Context, conversationID string) (*gmproto.Conversation, error)
	GetOrCreateConversation(ctx context.Context, phone string) (*gmproto.Conversation, error)
	FetchMessages(ctx context.Context, conversationID string, limit int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error)
	SendMessage(ctx context.Context, req *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error)
	MarkRead(ctx context.Context, conversationID, messageID string) error
	DownloadMedia(ctx context.Context, mediaID string, key []byte) (io.ReadCloser, error)
	GetFullSizeImage(ctx context.Context, messageID, actionMessageID string) (*gmproto.Message, error)
	ResolveSIMPayload(conv *gmproto.Conversation) *gmproto.SIMPayload
	CachedConversation(conversationID string) *gmproto.Conversation
	CacheConversation(conv *gmproto.Conversation)
	RememberMedia(descriptors []MediaDescriptor)
	LookupMedia(key MediaKey) (MediaDescriptor, bool)
	RegisterEchoWaiter(tmpID string) (<-chan *gmproto.Message, func())
}

var _ Backend = (*LiveBackend)(nil)

// LoadSession reads a 0600 libgm.AuthData JSON session file.
func LoadSession(path string) (*libgm.AuthData, error) {
	if err := CheckPrivateFileMode(path); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ad libgm.AuthData
	if err := json.Unmarshal(raw, &ad); err != nil {
		return nil, errors.New("session JSON is malformed")
	}
	return &ad, nil
}

// SaveSession atomically writes a libgm.AuthData JSON file with 0600 permissions inside a 0700 directory.
func SaveSession(path string, ad *libgm.AuthData) error {
	if ad == nil {
		return errors.New("cannot save nil session")
	}
	raw, err := json.Marshal(ad)
	if err != nil {
		return err
	}
	return WritePrivateFile(path, raw)
}

// LiveBackend manages one paired libgm.Client lifecycle and its thread-safe caches.
type LiveBackend struct {
	sessionPath string
	readOnly    bool
	logger      *SafeLogger
	startedAt   time.Time

	mu               sync.RWMutex
	cli              *libgm.Client
	paired           bool
	revoked          bool
	tempDisconnected bool
	phoneResponding  bool
	lastErrorCode    string
	lastEventAt      time.Time
	sims             []SIMInfo
	simCards         []*gmproto.SIMCard
	isDefaultSMSApp  *bool

	saveMu sync.Mutex

	convMu    sync.RWMutex
	convCache map[string]*gmproto.Conversation
	convOrder []string

	mediaMu    sync.RWMutex
	mediaCache map[MediaKey]MediaDescriptor
	mediaOrder []MediaKey

	echoMu      sync.Mutex
	echoWaiters map[string]chan *gmproto.Message
}

// NewLiveBackend initializes a LiveBackend. When sessionPath does not exist, the bridge starts in
// unpaired mode (GET /status reports paired=false; all data routes refuse with 401 session_unpaired).
func NewLiveBackend(sessionPath string, readOnly bool, logger *SafeLogger) (*LiveBackend, error) {
	b := &LiveBackend{
		sessionPath:     sessionPath,
		readOnly:        readOnly,
		logger:          logger,
		startedAt:       time.Now().UTC(),
		phoneResponding: true,
		sims:            []SIMInfo{},
		convCache:       make(map[string]*gmproto.Conversation),
		mediaCache:      make(map[MediaKey]MediaDescriptor),
		echoWaiters:     make(map[string]chan *gmproto.Message),
	}
	if sessionPath == "" {
		return b, nil
	}
	if _, err := os.Stat(sessionPath); errors.Is(err, os.ErrNotExist) {
		logger.Event("session_missing", "session_unpaired")
		return b, nil
	} else if err != nil {
		return nil, err
	}
	ad, err := LoadSession(sessionPath)
	if err != nil {
		return nil, err
	}
	// zerolog.Nop() guarantees libgm never logs message content, phone numbers, cookies, or keys.
	cli := libgm.NewClient(ad, nil, zerolog.Nop(), NewLibGMHTTPSettings())
	cli.SetEventHandler(b.handleEvent)
	b.cli = cli
	b.paired = true
	logger.Event("session_loaded", "")
	return b, nil
}

// Start opens the long-poll connection when a paired session is loaded.
func (b *LiveBackend) Start(ctx context.Context) error {
	b.mu.RLock()
	cli := b.cli
	b.mu.RUnlock()
	if cli == nil {
		return nil
	}
	if err := cli.Connect(ctx); err != nil {
		b.mu.Lock()
		b.revoked = true
		b.lastErrorCode = "session_revoked"
		b.mu.Unlock()
		b.logger.Event("session_connect_failed", "session_revoked")
		return ErrSessionRevoked
	}
	b.logger.Event("bridge_connected", "")
	return nil
}

// Close disconnects the live client and persists refreshed auth tokens in 0600 mode.
func (b *LiveBackend) Close() {
	b.mu.RLock()
	cli := b.cli
	revoked := b.revoked
	path := b.sessionPath
	b.mu.RUnlock()

	if cli != nil {
		cli.Disconnect()
		if !revoked && path != "" && cli.AuthData != nil {
			b.persistSession(cli.AuthData)
		}
	}
	b.echoMu.Lock()
	for k, ch := range b.echoWaiters {
		delete(b.echoWaiters, k)
		close(ch)
	}
	b.echoMu.Unlock()
}

func (b *LiveBackend) persistSession(ad *libgm.AuthData) {
	if b.sessionPath == "" || ad == nil {
		return
	}
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	if err := SaveSession(b.sessionPath, ad); err != nil {
		b.logger.Event("session_save_failed", "io_error")
		return
	}
	b.logger.Event("session_saved", "")
}

func isLibGMCredentialError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, events.ErrInvalidCredentials) ||
		errors.Is(err, events.ErrRequestedEntityNotFound) ||
		errors.Is(err, libgm.ErrPairingPermissionDenied) ||
		errors.Is(err, libgm.ErrPairingKeysRejected) {
		return true
	}
	var httpErr events.HTTPError
	return errors.As(err, &httpErr) && httpErr.Resp != nil && httpErr.Resp.StatusCode == http.StatusUnauthorized
}

func (b *LiveBackend) handleEvent(rawEvt any) {
	now := time.Now().UTC()
	switch evt := rawEvt.(type) {
	case *events.AuthTokenRefreshed:
		b.mu.Lock()
		b.lastEventAt = now
		cli := b.cli
		b.mu.Unlock()
		b.logger.Event("auth_token_refreshed", "")
		if cli != nil && cli.AuthData != nil {
			go b.persistSession(cli.AuthData)
		}
	case *events.ListenFatalError:
		b.mu.Lock()
		b.lastEventAt = now
		if isLibGMCredentialError(evt.Error) {
			b.revoked = true
			b.lastErrorCode = "session_revoked"
		} else {
			b.tempDisconnected = true
			b.lastErrorCode = "bridge_disconnected"
		}
		code := b.lastErrorCode
		b.mu.Unlock()
		b.logger.Event("listen_fatal_error", code)
	case *events.ListenTemporaryError:
		b.mu.Lock()
		b.lastEventAt = now
		b.tempDisconnected = true
		b.lastErrorCode = "bridge_disconnected"
		b.mu.Unlock()
		b.logger.Event("listen_temporary_error", "bridge_disconnected")
	case *events.ListenRecovered:
		b.mu.Lock()
		b.lastEventAt = now
		b.tempDisconnected = false
		if b.lastErrorCode == "bridge_disconnected" {
			b.lastErrorCode = ""
		}
		b.mu.Unlock()
		b.logger.Event("listen_recovered", "")
	case *events.PhoneNotResponding:
		b.mu.Lock()
		b.lastEventAt = now
		b.phoneResponding = false
		b.lastErrorCode = "phone_unreachable"
		b.mu.Unlock()
		b.logger.Event("phone_not_responding", "phone_unreachable")
	case *events.PhoneRespondingAgain:
		b.mu.Lock()
		b.lastEventAt = now
		b.phoneResponding = true
		if b.lastErrorCode == "phone_unreachable" {
			b.lastErrorCode = ""
		}
		b.mu.Unlock()
		b.logger.Event("phone_responding", "")
	case *events.GaiaLoggedOut, *gmproto.RevokePairData:
		b.mu.Lock()
		b.lastEventAt = now
		b.revoked = true
		b.lastErrorCode = "session_revoked"
		b.mu.Unlock()
		b.logger.Event("session_revoked", "session_revoked")
	case *events.AccountChange:
		b.mu.Lock()
		b.lastEventAt = now
		b.lastErrorCode = "account_switch_required"
		b.mu.Unlock()
		b.logger.Event("account_change", "account_switch_required")
	case *gmproto.Settings:
		sims, isDefault := MapSettings(evt)
		b.mu.Lock()
		b.lastEventAt = now
		b.sims = sims
		b.simCards = append([]*gmproto.SIMCard(nil), evt.GetSIMCards()...)
		if isDefault != nil {
			v := *isDefault
			b.isDefaultSMSApp = &v
		}
		b.mu.Unlock()
		b.logger.Event("settings_updated", "")
	case *gmproto.Conversation:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		b.CacheConversation(evt)
	case *libgm.WrappedMessage:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		if evt != nil && evt.Message != nil {
			b.deliverEcho(evt.Message)
		}
	}
}

func (b *LiveBackend) deliverEcho(msg *gmproto.Message) {
	tmpID := msg.GetTmpID()
	msgID := msg.GetMessageID()
	if tmpID == "" || msgID == "" {
		return
	}
	b.echoMu.Lock()
	ch, ok := b.echoWaiters[tmpID]
	if ok {
		delete(b.echoWaiters, tmpID)
	}
	b.echoMu.Unlock()
	if ok {
		select {
		case ch <- msg:
		default:
		}
		close(ch)
	}
}

// RegisterEchoWaiter registers a one-shot waiter channel for the remote echo matching tmpID.
func (b *LiveBackend) RegisterEchoWaiter(tmpID string) (<-chan *gmproto.Message, func()) {
	ch := make(chan *gmproto.Message, 1)
	b.echoMu.Lock()
	b.echoWaiters[tmpID] = ch
	b.echoMu.Unlock()
	cancel := func() {
		b.echoMu.Lock()
		if cur, ok := b.echoWaiters[tmpID]; ok && cur == ch {
			delete(b.echoWaiters, tmpID)
		}
		b.echoMu.Unlock()
	}
	return ch, cancel
}

func (b *LiveBackend) activeClient() (*libgm.Client, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if !b.paired || b.cli == nil {
		return nil, ErrNotPaired
	}
	if b.revoked {
		return nil, ErrSessionRevoked
	}
	return b.cli, nil
}

// Status returns a snapshot of pairing, connection, and SIM state with no upstream RPC.
func (b *LiveBackend) Status() StatusResult {
	b.mu.RLock()
	defer b.mu.RUnlock()

	loggedIn := b.cli != nil && !b.revoked && b.cli.IsLoggedIn()
	connected := loggedIn && !b.tempDisconnected && b.cli.IsConnected()
	isGoogle := b.cli != nil && b.cli.AuthData != nil && b.cli.AuthData.IsGoogleAccount()

	state := "connected"
	switch {
	case !b.paired || b.cli == nil:
		state = "unpaired"
	case b.revoked:
		state = "revoked"
	case !loggedIn:
		state = "unpaired"
	case b.tempDisconnected:
		state = "disconnected"
	case !connected:
		state = "connecting"
	case !b.phoneResponding:
		state = "phone_unreachable"
	}

	sims := make([]SIMInfo, len(b.sims))
	copy(sims, b.sims)
	var isDefault *bool
	if b.isDefaultSMSApp != nil {
		v := *b.isDefaultSMSApp
		isDefault = &v
	}
	var lastEvt string
	if !b.lastEventAt.IsZero() {
		lastEvt = b.lastEventAt.UTC().Format(time.RFC3339)
	}
	return StatusResult{
		Paired:          b.paired,
		LoggedIn:        loggedIn,
		Connected:       connected,
		PhoneResponding: b.phoneResponding,
		State:           state,
		IsGoogleAccount: isGoogle,
		SessionRevoked:  b.revoked,
		ReadOnlyMode:    b.readOnly,
		LastErrorCode:   b.lastErrorCode,
		SIMs:            sims,
		IsDefaultSMSApp: isDefault,
		StartedAt:       b.startedAt.Format(time.RFC3339),
		LastEventAt:     lastEvt,
	}
}
