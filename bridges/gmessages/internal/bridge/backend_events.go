// Event handling, session completeness checks, and credential error classification for LiveBackend.
package bridge

import (
	"errors"
	"net/http"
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
	alert := evt.GetAlertType()
	switch {
	case alert == gmproto.AlertType_BROWSER_ACTIVE:
		b.mu.Lock()
		b.lastEventAt = now
		b.browserInactive = false
		if !b.tempDisconnected && b.lastErrorCode == "bridge_disconnected" {
			b.lastErrorCode = ""
		}
		b.mu.Unlock()
		b.logger.Event("browser_active", "")
	case alert == gmproto.AlertType_BROWSER_INACTIVE ||
		alert == gmproto.AlertType_BROWSER_INACTIVE_FROM_TIMEOUT ||
		alert == gmproto.AlertType_BROWSER_INACTIVE_FROM_INACTIVITY:
		b.mu.Lock()
		b.lastEventAt = now
		b.browserInactive = true
		b.lastErrorCode = "bridge_disconnected"
		b.mu.Unlock()
		b.logger.Event("browser_inactive", "bridge_disconnected")
	}
}

func (b *LiveBackend) handleEvent(rawEvt any) {
	now := time.Now().UTC()
	switch evt := rawEvt.(type) {
	case *events.AuthTokenRefreshed:
		b.mu.Lock()
		b.lastEventAt = now
		cli := b.cli
		b.mu.Unlock()
		b.cookiesDirty.Store(false)
		b.logger.Event("auth_token_refreshed", "")
		if cli != nil && cli.AuthData != nil {
			b.runAsync(func() {
				b.persistSessionIfChanged(cli.AuthData)
			})
		}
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
		b.flushDirtyCookies()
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
		b.flushDirtyCookies()
	case *gmproto.Conversation:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		b.CacheConversation(evt)
		b.flushDirtyCookies()
	case *libgm.WrappedMessage:
		b.mu.Lock()
		b.lastEventAt = now
		b.mu.Unlock()
		if evt != nil && evt.Message != nil {
			b.deliverEcho(evt.Message)
		}
		b.flushDirtyCookies()
	}
}
