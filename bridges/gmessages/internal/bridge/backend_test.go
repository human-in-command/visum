package bridge

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func makeCompleteGaiaAuthData() *libgm.AuthData {
	ad := libgm.NewAuthData()
	ad.Browser = &gmproto.Device{SourceID: "browser-dev"}
	ad.Mobile = &gmproto.Device{SourceID: "owner@example.invalid"}
	ad.TachyonAuthToken = []byte("initial-tachyon-token")
	ad.DestRegID = [16]byte{1, 2, 3, 4}
	ad.PairingID = [16]byte{5, 6, 7, 8}
	ad.SetCookies(map[string]string{
		"SID":     "sid-v1",
		"HSID":    "hsid-v1",
		"OSID":    "osid-v1",
		"SSID":    "ssid-v1",
		"APISID":  "apisid-v1",
		"SAPISID": "sapisid-v1",
	})
	return ad
}

func TestSessionCompletenessAndCanReauth(t *testing.T) {
	if isSessionComplete(nil) || CanReauthSession(nil) {
		t.Fatal("nil AuthData must not be complete or reauth-eligible")
	}

	gaia := makeCompleteGaiaAuthData()
	if !isSessionComplete(gaia) || !CanReauthSession(gaia) {
		t.Fatal("complete Gaia session must be both complete and reauth-eligible")
	}

	// Missing cookies: cannot connect directly, CAN reauth with fresh cookies.
	noCookies := makeCompleteGaiaAuthData()
	noCookies.SetCookies(nil)
	if isSessionComplete(noCookies) {
		t.Error("Gaia session without cookies must not be complete")
	}
	if !CanReauthSession(noCookies) {
		t.Error("Gaia session without cookies but with pairing keys must be reauth-eligible")
	}

	// Missing PairingID: neither complete nor reauth-eligible.
	noPairing := makeCompleteGaiaAuthData()
	noPairing.PairingID = [16]byte{}
	if isSessionComplete(noPairing) || CanReauthSession(noPairing) {
		t.Error("Gaia session without PairingID must fail both checks")
	}

	// Missing TachyonAuthToken: neither complete nor reauth-eligible.
	noToken := makeCompleteGaiaAuthData()
	noToken.TachyonAuthToken = nil
	if isSessionComplete(noToken) || CanReauthSession(noToken) {
		t.Error("session without TachyonAuthToken must fail both checks")
	}

	// Non-Gaia session (zero DestRegID): complete without cookies, not Gaia-reauth-eligible.
	qr := libgm.NewAuthData()
	qr.Browser = &gmproto.Device{SourceID: "browser-qr"}
	qr.TachyonAuthToken = []byte("qr-token")
	if !isSessionComplete(qr) {
		t.Error("complete non-Gaia session should be complete")
	}
	if CanReauthSession(qr) {
		t.Error("non-Gaia session must not be Gaia-reauth-eligible")
	}
}

func TestCredentialErrorClassification(t *testing.T) {
	unauthHTTP := events.HTTPError{Action: "rpc", Resp: &http.Response{StatusCode: http.StatusUnauthorized}}
	reqUnauth := events.RequestError{HTTP: &unauthHTTP, Data: &gmproto.ErrorResponse{Type: 16, Message: "unauth"}}
	poll403 := events.HTTPError{Action: "polling", Resp: &http.Response{StatusCode: http.StatusForbidden}}
	rpc403 := events.HTTPError{Action: "rpc", Resp: &http.Response{StatusCode: http.StatusForbidden}}
	rpc404 := events.HTTPError{Action: "rpc", Resp: &http.Response{StatusCode: http.StatusNotFound}}
	rpc500 := events.HTTPError{Action: "rpc", Resp: &http.Response{StatusCode: http.StatusInternalServerError}}

	for _, err := range []error{
		events.ErrInvalidCredentials,
		events.ErrRequestedEntityNotFound,
		libgm.ErrPairingPermissionDenied,
		libgm.ErrPairingKeysRejected,
		unauthHTTP,
		reqUnauth,
		poll403,
	} {
		if !isLibGMCredentialError(err) {
			t.Errorf("isLibGMCredentialError(%v) = false, want true", err)
		}
		if !isFatalListenCredentialError(err) {
			t.Errorf("isFatalListenCredentialError(%v) = false, want true", err)
		}
	}

	// Regular RPC 403/404 are not credential errors on data routes, but 403/404 on ListenFatalError/Connect are fatal.
	for _, err := range []error{rpc403, rpc404} {
		if isLibGMCredentialError(err) {
			t.Errorf("isLibGMCredentialError(%v) = true, want false", err)
		}
		if !isFatalListenCredentialError(err) {
			t.Errorf("isFatalListenCredentialError(%v) = false, want true", err)
		}
	}
	if isLibGMCredentialError(rpc500) || isFatalListenCredentialError(rpc500) {
		t.Error("HTTP 500 must never be classified as a credential error")
	}
}

func TestNoRetryWriteTransportDetectsSetCookieHeader(t *testing.T) {
	var hits atomic.Int32
	tr := &noRetryWriteTransport{
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			hdr := make(http.Header)
			if strings.HasSuffix(req.URL.Path, "/with-cookie") {
				hdr.Add("Set-Cookie", "SID=CANARY_COOKIE_ROTATED; Path=/; HttpOnly")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     hdr,
				Body:       &trackingBody{Reader: strings.NewReader("ok")},
			}, nil
		}),
		onSetCookie: func() {
			hits.Add(1)
		},
	}

	reqNo, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.invalid/no-cookie", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resNo, err := tr.RoundTrip(reqNo)
	if resNo != nil && resNo.Body != nil {
		defer func() { _ = resNo.Body.Close() }()
	}
	if err != nil || hits.Load() != 0 {
		t.Fatalf("without Set-Cookie: err=%v hits=%d, want 0", err, hits.Load())
	}

	reqYes, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.invalid/with-cookie", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resYes, err := tr.RoundTrip(reqYes)
	if resYes != nil && resYes.Body != nil {
		defer func() { _ = resYes.Body.Close() }()
	}
	if err != nil || hits.Load() != 1 {
		t.Fatalf("with Set-Cookie: err=%v hits=%d, want 1", err, hits.Load())
	}
}

func TestLiveBackendRotationPersistenceEventsAndRPCRevocation(t *testing.T) {
	var logs bytes.Buffer
	logger := NewSafeLogger(&logs)
	sessPath := filepath.Join(t.TempDir(), "state", "session.json")
	if err := SaveSession(sessPath, makeCompleteGaiaAuthData()); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	b, err := NewLiveBackend(sessPath, false, logger)
	if err != nil {
		t.Fatalf("NewLiveBackend: %v", err)
	}
	defer b.Close()

	st := b.Status()
	if !st.Paired || st.SessionRevoked || !st.IsGoogleAccount {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// Cookie rotation marked by transport hook is persisted in 0600 on next event.
	rotatedCookie := "CANARY_ROTATED_SID_VAL"
	b.cli.AuthData.SetCookies(map[string]string{
		"SID":     rotatedCookie,
		"HSID":    "hsid-v1",
		"OSID":    "osid-v1",
		"SSID":    "ssid-v1",
		"APISID":  "apisid-v1",
		"SAPISID": "sapisid-v1",
	})
	b.cookiesDirty.Store(true)
	b.handleEvent(&events.ListenRecovered{})
	b.bgWG.Wait()

	reloaded, err := LoadSession(sessPath)
	if err != nil {
		t.Fatalf("LoadSession after cookie rotation: %v", err)
	}
	if reloaded.Cookies["SID"] != rotatedCookie {
		t.Fatalf("rotated cookie not persisted on disk: got %q", reloaded.Cookies["SID"])
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(sessPath)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("session file mode after rotation = %v (%v), want 0600", fi, err)
		}
	}

	// AuthTokenRefreshed persists rotated Tachyon token.
	rotatedTok := "CANARY_ROTATED_TACHYON_TOKEN"
	b.cli.AuthData.TachyonAuthToken = []byte(rotatedTok)
	b.handleEvent(&events.AuthTokenRefreshed{})
	b.bgWG.Wait()

	reloaded, err = LoadSession(sessPath)
	if err != nil {
		t.Fatalf("LoadSession after token refresh: %v", err)
	}
	if string(reloaded.TachyonAuthToken) != rotatedTok {
		t.Fatalf("rotated tachyon token not persisted on disk")
	}

	// UserAlertEvent BROWSER_INACTIVE surfaces as disconnected, then BROWSER_ACTIVE clears it.
	b.handleEvent(&gmproto.UserAlertEvent{AlertType: gmproto.AlertType_BROWSER_INACTIVE})
	st = b.Status()
	if st.State != "disconnected" || st.LastErrorCode != "bridge_disconnected" {
		t.Fatalf("BROWSER_INACTIVE status = %+v, want disconnected", st)
	}
	b.handleEvent(&gmproto.UserAlertEvent{AlertType: gmproto.AlertType_BROWSER_ACTIVE})
	st = b.Status()
	if st.LastErrorCode != "" {
		t.Fatalf("BROWSER_ACTIVE did not clear last_error_code: %+v", st)
	}

	// First transient PingFailed is ignored; repeated sets bridge_disconnected; credential error revokes.
	b.handleEvent(&events.PingFailed{Error: errors.New("temporary"), ErrorCount: 1})
	if st := b.Status(); st.LastErrorCode != "" || st.SessionRevoked {
		t.Fatalf("first transient PingFailed changed status unexpectedly: %+v", st)
	}
	b.handleEvent(&events.PingFailed{Error: errors.New("temporary"), ErrorCount: 2})
	if st := b.Status(); st.LastErrorCode != "bridge_disconnected" || st.SessionRevoked {
		t.Fatalf("repeated PingFailed status = %+v, want bridge_disconnected", st)
	}
	b.handleEvent(&events.PingFailed{Error: events.ErrRequestedEntityNotFound, ErrorCount: 1})
	b.bgWG.Wait()
	if st := b.Status(); st.State != "revoked" || !st.SessionRevoked || st.LastErrorCode != "session_revoked" {
		t.Fatalf("credential PingFailed status = %+v, want revoked", st)
	}

	// RPC credential error (e.g., 401 invalid credentials) immediately updates /status to revoked.
	sessPath2 := filepath.Join(t.TempDir(), "session2.json")
	if err := SaveSession(sessPath2, makeCompleteGaiaAuthData()); err != nil {
		t.Fatalf("SaveSession 2: %v", err)
	}
	b2, err := NewLiveBackend(sessPath2, false, logger)
	if err != nil {
		t.Fatalf("NewLiveBackend 2: %v", err)
	}
	defer b2.Close()
	b2.observeRPC(events.ErrInvalidCredentials)
	b2.bgWG.Wait()
	if st := b2.Status(); st.State != "revoked" || !st.SessionRevoked || st.LastErrorCode != "session_revoked" {
		t.Fatalf("RPC 401 status = %+v, want revoked", st)
	}

	// ListenFatalError with HTTP 403 on polling also transitions to revoked.
	sessPath3 := filepath.Join(t.TempDir(), "session3.json")
	if err := SaveSession(sessPath3, makeCompleteGaiaAuthData()); err != nil {
		t.Fatalf("SaveSession 3: %v", err)
	}
	b3, err := NewLiveBackend(sessPath3, false, logger)
	if err != nil {
		t.Fatalf("NewLiveBackend 3: %v", err)
	}
	defer b3.Close()
	b3.handleEvent(&events.ListenFatalError{
		Error: events.HTTPError{Action: "polling", Resp: &http.Response{StatusCode: http.StatusForbidden}},
	})
	b3.bgWG.Wait()
	if st := b3.Status(); st.State != "revoked" || !st.SessionRevoked {
		t.Fatalf("ListenFatalError 403 status = %+v, want revoked", st)
	}

	// Incomplete session file on disk loads safely as unpaired (not error, not paired).
	incompletePath := filepath.Join(t.TempDir(), "incomplete.json")
	if err := SaveSession(incompletePath, libgm.NewAuthData()); err != nil {
		t.Fatalf("SaveSession incomplete: %v", err)
	}
	bInc, err := NewLiveBackend(incompletePath, false, logger)
	if err != nil {
		t.Fatalf("NewLiveBackend incomplete: %v", err)
	}
	defer bInc.Close()
	if st := bInc.Status(); st.State != "unpaired" || st.Paired {
		t.Fatalf("incomplete session status = %+v, want unpaired", st)
	}

	// Logs must never contain rotated cookie or token values.
	logText := logs.String()
	for _, secret := range []string{rotatedCookie, rotatedTok, "owner@example.invalid"} {
		if strings.Contains(logText, secret) {
			t.Errorf("LiveBackend logs leaked sensitive value %q:\n%s", secret, logText)
		}
	}
}
