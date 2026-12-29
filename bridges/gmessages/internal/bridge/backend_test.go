package bridge

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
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

	noCookies := makeCompleteGaiaAuthData()
	noCookies.SetCookies(nil)
	if isSessionComplete(noCookies) {
		t.Error("Gaia session without cookies must not be complete")
	}
	if !CanReauthSession(noCookies) {
		t.Error("Gaia session without cookies but with pairing keys must be reauth-eligible")
	}

	noPairing := makeCompleteGaiaAuthData()
	noPairing.PairingID = [16]byte{}
	if isSessionComplete(noPairing) || CanReauthSession(noPairing) {
		t.Error("Gaia session without PairingID must fail both checks")
	}

	noToken := makeCompleteGaiaAuthData()
	noToken.TachyonAuthToken = nil
	if isSessionComplete(noToken) || CanReauthSession(noToken) {
		t.Error("session without TachyonAuthToken must fail both checks")
	}

	emptyMobileID := makeCompleteGaiaAuthData()
	emptyMobileID.Mobile = &gmproto.Device{SourceID: "   "}
	if CanReauthSession(emptyMobileID) {
		t.Error("Gaia session with empty Mobile.SourceID must not be reauth-eligible")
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

	// Persisted at once, 0600, with no lossy dirty flag.
	rotatedCookie := "CANARY_ROTATED_SID_VAL"
	b.cli.AuthData.SetCookies(map[string]string{
		"SID":     rotatedCookie,
		"HSID":    "hsid-v1",
		"OSID":    "osid-v1",
		"SSID":    "ssid-v1",
		"APISID":  "apisid-v1",
		"SAPISID": "sapisid-v1",
	})
	b.observeRPC(nil)
	b.bgWG.Wait()

	reloaded, err := LoadSession(sessPath)
	if err != nil {
		t.Fatalf("LoadSession after RPC cookie rotation: %v", err)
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

	rotatedCookie2 := "CANARY_ROTATED_SID_VAL_2"
	b.cli.AuthData.SetCookies(map[string]string{
		"SID":     rotatedCookie2,
		"HSID":    "hsid-v1",
		"OSID":    "osid-v1",
		"SSID":    "ssid-v1",
		"APISID":  "apisid-v1",
		"SAPISID": "sapisid-v1",
	})
	b.handleEvent(&events.ListenRecovered{})
	b.bgWG.Wait()

	reloaded, err = LoadSession(sessPath)
	if err != nil {
		t.Fatalf("LoadSession after ListenRecovered cookie rotation: %v", err)
	}
	if reloaded.Cookies["SID"] != rotatedCookie2 {
		t.Fatalf("second rotated cookie not persisted on disk: got %q", reloaded.Cookies["SID"])
	}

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

	b.handleEvent(&events.PingFailed{Error: errors.New("temporary"), ErrorCount: 1})
	if st := b.Status(); st.LastErrorCode != "" || st.SessionRevoked {
		t.Fatalf("first transient PingFailed changed status unexpectedly: %+v", st)
	}
	b.handleEvent(&events.PingFailed{Error: errors.New("temporary"), ErrorCount: 2})
	if st := b.Status(); st.LastErrorCode != "bridge_disconnected" || st.SessionRevoked {
		t.Fatalf("repeated PingFailed status = %+v, want bridge_disconnected", st)
	}
	b.handleEvent(&events.PhoneRespondingAgain{})
	if st := b.Status(); st.LastErrorCode != "" {
		t.Fatalf("PhoneRespondingAgain did not clear ping failure last_error_code: %+v", st)
	}
	b.handleEvent(&events.PingFailed{Error: events.ErrRequestedEntityNotFound, ErrorCount: 1})
	b.bgWG.Wait()
	if st := b.Status(); st.State != "revoked" || !st.SessionRevoked || st.LastErrorCode != "session_revoked" {
		t.Fatalf("credential PingFailed status = %+v, want revoked", st)
	}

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

	b.Close()
	b.handleEvent(&events.AuthTokenRefreshed{})
	b.observeRPC(nil)

	logText := logs.String()
	for _, secret := range []string{rotatedCookie, rotatedCookie2, rotatedTok, "owner@example.invalid"} {
		if strings.Contains(logText, secret) {
			t.Errorf("LiveBackend logs leaked sensitive value %q:\n%s", secret, logText)
		}
	}
}

func TestStatusPhoneRespondingFalseWhenNotConnected(t *testing.T) {
	b := &LiveBackend{paired: true, phoneResponding: true}
	got := b.Status()
	if got.Connected || got.PhoneResponding || got.PhoneState != "unknown" {
		t.Fatalf("connected = %v, phone_responding = %v, phone_state = %q; want false, false, unknown",
			got.Connected, got.PhoneResponding, got.PhoneState)
	}
}

func TestStatusPhoneRespondingFalseWhenDisconnectedState(t *testing.T) {
	cases := []struct {
		name     string
		temp     bool
		inactive bool
	}{
		{name: "temp_disconnected", temp: true},
		{name: "browser_inactive", inactive: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cli := libgm.NewClient(makeCompleteGaiaAuthData(), nil, zerolog.Nop(), NewLibGMHTTPSettings())
			b := &LiveBackend{
				paired:           true,
				cli:              cli,
				phoneResponding:  true,
				tempDisconnected: tc.temp,
				browserInactive:  tc.inactive,
			}
			got := b.Status()
			if got.State != "disconnected" || got.Connected || got.PhoneResponding || got.PhoneState != "unknown" {
				t.Fatalf("state = %q, connected = %v, phone_responding = %v, phone_state = %q; want disconnected, false, false, unknown",
					got.State, got.Connected, got.PhoneResponding, got.PhoneState)
			}
		})
	}
}

func TestNewLiveBackendConfiguresBothHTTPClientsAndRecovery(t *testing.T) {
	sessPath := filepath.Join(t.TempDir(), "session.json")
	if err := SaveSession(sessPath, makeCompleteGaiaAuthData()); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	b, err := NewLiveBackend(sessPath, false, NewSafeLogger(&bytes.Buffer{}))
	if err != nil {
		t.Fatalf("NewLiveBackend: %v", err)
	}
	defer b.Close()

	if len(b.httpTransports) != 2 {
		t.Fatalf("captured %d HTTP transports, want 2 (http + lphttp)", len(b.httpTransports))
	}
	for i, tr := range b.httpTransports {
		if tr == nil || tr.HTTP2 == nil {
			t.Fatalf("transport[%d] missing HTTP2 config", i)
		}
		if tr.HTTP2.SendPingTimeout != 30*time.Second || tr.HTTP2.PingTimeout != 15*time.Second {
			t.Fatalf("transport[%d] HTTP2 = %+v, want SendPingTimeout=30s PingTimeout=15s", i, tr.HTTP2)
		}
	}

	b.chats.readAt = time.Now().UTC()
	b.chats.readEpoch = b.chats.epoch
	if !b.chats.fresh(time.Now().UTC()) {
		t.Fatal("ChatMirror must be fresh before ListenTemporaryError")
	}
	b.handleEvent(&events.ListenTemporaryError{Error: errors.New("network changed")})
	if st := b.Status(); st.State != "disconnected" || st.PhoneState != "unknown" {
		t.Fatalf("after ListenTemporaryError status = %+v, want disconnected/unknown", st)
	}
	if b.chats.fresh(time.Now().UTC()) {
		t.Fatal("ChatMirror must be invalidated on ListenTemporaryError")
	}
	b.handleEvent(&events.ListenRecovered{})
	b.bgWG.Wait()
	if st := b.Status(); st.LastErrorCode != "" {
		t.Fatalf("after ListenRecovered last_error_code = %q, want empty", st.LastErrorCode)
	}
}
