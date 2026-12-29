package bridge

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func isZeroBytes(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func isSessionComplete(ad *libgm.AuthData) bool {
	if ad == nil || ad.Browser == nil || len(ad.TachyonAuthToken) == 0 {
		return false
	}
	if ad.IsGoogleAccount() && (!ad.HasCookies() || isZeroBytes(ad.PairingID[:])) {
		return false
	}
	return true
}

// CanReauthSession reports whether ad represents an existing Google-account pairing that can be
// refreshed with new cookies without repeating emoji pairing on the phone.
func CanReauthSession(ad *libgm.AuthData) bool {
	if ad == nil || ad.Browser == nil || ad.Mobile == nil || len(ad.TachyonAuthToken) == 0 {
		return false
	}
	if strings.TrimSpace(ad.Mobile.GetSourceID()) == "" {
		return false
	}
	return ad.IsGoogleAccount() && !isZeroBytes(ad.PairingID[:])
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
	if errors.As(err, &httpErr) && httpErr.Resp != nil {
		if httpErr.Resp.StatusCode == http.StatusUnauthorized {
			return true
		}
		if httpErr.Resp.StatusCode == http.StatusForbidden && httpErr.Action == "polling" {
			return true
		}
	}
	return false
}

func isFatalListenCredentialError(err error) bool {
	if isLibGMCredentialError(err) {
		return true
	}
	var httpErr events.HTTPError
	if errors.As(err, &httpErr) && httpErr.Resp != nil {
		switch httpErr.Resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return true
		}
	}
	return false
}

func (b *LiveBackend) handleUserAlert(evt *gmproto.UserAlertEvent, now time.Time) {
	switch evt.GetAlertType() {
	case gmproto.AlertType_BROWSER_ACTIVE:
		b.mu.Lock()
		b.lastEventAt = now
		b.browserInactive = false
		if !b.tempDisconnected && b.lastErrorCode == "bridge_disconnected" {
			b.lastErrorCode = ""
		}
		b.mu.Unlock()
		b.logger.Event("browser_active", "")
	case gmproto.AlertType_BROWSER_INACTIVE,
		gmproto.AlertType_BROWSER_INACTIVE_FROM_TIMEOUT,
		gmproto.AlertType_BROWSER_INACTIVE_FROM_INACTIVITY:
		b.mu.Lock()
		b.lastEventAt = now
		b.browserInactive = true
		b.lastErrorCode = "bridge_disconnected"
		b.mu.Unlock()
		b.logger.Event("browser_inactive", "bridge_disconnected")
	case gmproto.AlertType_ALERT_TYPE_UNKNOWN,
		gmproto.AlertType_MOBILE_DATA_CONNECTION,
		gmproto.AlertType_MOBILE_WIFI_CONNECTION,
		gmproto.AlertType_MOBILE_BATTERY_LOW,
		gmproto.AlertType_MOBILE_BATTERY_RESTORED,
		gmproto.AlertType_RCS_CONNECTION,
		gmproto.AlertType_OBSERVER_REGISTERED,
		gmproto.AlertType_MOBILE_DATABASE_SYNCING,
		gmproto.AlertType_MOBILE_DATABASE_SYNC_COMPLETE,
		gmproto.AlertType_MOBILE_DATABASE_SYNC_STARTED,
		gmproto.AlertType_MOBILE_DATABASE_PARTIAL_SYNC_COMPLETED,
		gmproto.AlertType_MOBILE_DATABASE_PARTIAL_SYNC_STARTED,
		gmproto.AlertType_CONTACTS_REFRESH_STARTED,
		gmproto.AlertType_CONTACTS_REFRESH_COMPLETED,
		gmproto.AlertType_DISCONNECTED_FROM_SATELLITE,
		gmproto.AlertType_BR_MESSAGE_RESTORING,
		gmproto.AlertType_BR_MESSAGE_RESTORE_COMPLETED,
		gmproto.AlertType_BR_MESSAGE_RESTORE_STARTED,
		gmproto.AlertType_PUSH_THROTTLING,
		gmproto.AlertType_PUSH_THROTTLE_STARTED,
		gmproto.AlertType_PUSH_THROTTLE_ENDED,
		gmproto.AlertType_PUSH_THROTTLE_STARTED_IN_DARK_LAUNCH,
		gmproto.AlertType_PUSH_THROTTLE_ENDED_IN_DARK_LAUNCH,
		gmproto.AlertType_PUSH_THROTTLING_IN_DARK_LAUNCH:
	}
}

var alertsAfterGap = []gmproto.AlertType{
	gmproto.AlertType_BROWSER_ACTIVE,
	gmproto.AlertType_BROWSER_INACTIVE,
	gmproto.AlertType_BROWSER_INACTIVE_FROM_TIMEOUT,
	gmproto.AlertType_BROWSER_INACTIVE_FROM_INACTIVITY,
	gmproto.AlertType_MOBILE_DATABASE_SYNC_COMPLETE,
	gmproto.AlertType_MOBILE_DATABASE_PARTIAL_SYNC_COMPLETED,
	gmproto.AlertType_BR_MESSAGE_RESTORE_COMPLETED,
}

func leavesGap(rawEvt any) bool {
	switch evt := rawEvt.(type) {
	case *events.ListenFatalError, *events.ListenTemporaryError, *events.ListenRecovered,
		*events.PhoneNotResponding, *events.PhoneRespondingAgain, *events.NoDataReceived,
		*events.HackySetActiveMayFail, *events.PingFailed, *events.AccountChange:
		return true
	case *gmproto.UserAlertEvent:
		return slices.Contains(alertsAfterGap, evt.GetAlertType())
	default:
		return false
	}
}

func provesReachable(rawEvt any) bool {
	switch evt := rawEvt.(type) {
	case *events.ListenRecovered, *events.PhoneRespondingAgain:
		return true
	case *gmproto.UserAlertEvent:
		return evt.GetAlertType() == gmproto.AlertType_BROWSER_ACTIVE
	default:
		return false
	}
}

func (b *LiveBackend) handleEvent(rawEvt any) {
	now := time.Now().UTC()
	if leavesGap(rawEvt) {
		b.chats.Invalidate()
	}
	if provesReachable(rawEvt) {
		b.chats.Reachable()
	}
	switch evt := rawEvt.(type) {
	case *events.AuthTokenRefreshed:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		b.logger.Event("auth_token_refreshed", "")
		b.persistSessionAsync()
	case *events.ListenFatalError:
		var fatalErr error
		if evt != nil {
			fatalErr = evt.Error
		}
		if isFatalListenCredentialError(fatalErr) {
			b.markRevoked("listen_fatal_error")
			return
		}
		b.mu.Lock()
		b.lastEventAt = now
		b.tempDisconnected = true
		b.lastErrorCode = "bridge_disconnected"
		b.mu.Unlock()
		b.closeIdleHTTPConnections()
		b.logger.Event("listen_fatal_error", "bridge_disconnected")
	case *events.PingFailed:
		if evt == nil {
			return
		}
		if isLibGMCredentialError(evt.Error) {
			b.markRevoked("ping_failed_revoked")
			return
		}
		if evt.ErrorCount > 1 {
			b.mu.Lock()
			b.lastEventAt = now
			b.lastErrorCode = "bridge_disconnected"
			b.mu.Unlock()
			b.logger.Event("ping_failed", "bridge_disconnected")
		}
	case *events.ListenTemporaryError:
		b.mu.Lock()
		b.lastEventAt = now
		b.tempDisconnected = true
		b.lastErrorCode = "bridge_disconnected"
		b.mu.Unlock()
		b.closeIdleHTTPConnections()
		b.logger.Event("listen_temporary_error", "bridge_disconnected")
	case *events.ListenRecovered:
		b.mu.Lock()
		b.lastEventAt = now
		b.tempDisconnected = false
		if !b.browserInactive && b.lastErrorCode == "bridge_disconnected" {
			b.lastErrorCode = ""
		}
		b.mu.Unlock()
		b.logger.Event("listen_recovered", "")
		b.persistSessionAsync()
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
		if b.lastErrorCode == "phone_unreachable" || (!b.tempDisconnected && !b.browserInactive && b.lastErrorCode == "bridge_disconnected") {
			b.lastErrorCode = ""
		}
		b.mu.Unlock()
		b.logger.Event("phone_responding", "")
	case *events.GaiaLoggedOut, *gmproto.RevokePairData:
		b.markRevoked("session_revoked")
	case *gmproto.UserAlertEvent:
		b.handleUserAlert(evt, now)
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
		b.persistSessionAsync()
	case *gmproto.Conversation:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		b.chats.ApplyConversation(evt, now)
		b.CacheConversation(evt)
	case *libgm.WrappedMessage:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		if evt != nil && evt.Message != nil {
			b.chats.ApplyMessage(evt.GetConversationID(), evt.GetMessageID(), evt.GetTimestamp())
			b.deliverEcho(evt.Message)
		}
	}
}
