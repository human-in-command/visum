package connectors_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const keptConnector = "sample"

// storedToken is a synthetic token that ends after life.
func storedToken(name string, life time.Duration) core.ConnectorToken {
	return core.ConnectorToken{Access: "synthetic-access-" + name, Refresh: "synthetic-refresh-" + name,
		Scope: "Mail.Read", ExpiresAt: contracttest.Now.Add(life)}
}

// renewals is a provider that counts what it is asked.
type renewals struct {
	tokens *contracttest.Tokens
	calls  int
	asked  []string // the refresh tokens received
	answer core.ConnectorToken
	err    error
	locked bool // the lock was held at each call
}

func (r *renewals) renew(_ context.Context, current core.ConnectorToken) (core.ConnectorToken, error) {
	r.locked = r.tokens.Held() && (r.calls == 0 || r.locked)
	r.calls++
	r.asked = append(r.asked, current.Refresh)
	return r.answer, r.err
}

func keeper(t *testing.T, tokens *contracttest.Tokens, answer core.ConnectorToken, err error) (*connectors.TokenKeeper, *renewals) {
	t.Helper()
	provider := &renewals{tokens: tokens, answer: answer, err: err}
	kept, openErr := connectors.Environment{Tokens: tokens, Clock: contracttest.Clock{}}.
		NewTokenKeeper(keptConnector, "not connected", provider.renew)
	if openErr != nil {
		t.Fatal(openErr)
	}
	return kept, provider
}

func current(t *testing.T, tokens *contracttest.Tokens) core.ConnectorToken {
	t.Helper()
	token, found, err := tokens.ReadToken(context.Background(), keptConnector)
	if err != nil || !found {
		t.Fatalf("no token is stored: found=%t err=%v", found, err)
	}
	return token
}

func TestKeeperUsesAValidTokenAsItIs(t *testing.T) {
	valid := storedToken("first", time.Hour)
	tokens := contracttest.NewTokens(keptConnector, valid)
	tokens.OnLock = func(*contracttest.Tokens) { t.Error("a valid token takes the lock") }
	kept, provider := keeper(t, tokens, core.ConnectorToken{}, nil)
	credential, err := kept.Credential(context.Background())
	if err != nil || credential != connectors.BearerCredential(valid.Access) || provider.calls != 0 {
		t.Errorf("err=%v, %d renewals", err, provider.calls)
	}
}

func TestKeeperRenewsATokenCloseToItsEnd(t *testing.T) {
	worn := storedToken("first", time.Minute)
	worn.RefusedAt = "2026-01-14T08:00:00Z" // a refusal does not stop a new attempt, and a new token ends it
	next := storedToken("second", time.Hour)
	tokens := contracttest.NewTokens(keptConnector, worn)
	kept, provider := keeper(t, tokens, next, nil)
	credential, err := kept.Credential(context.Background())
	if err != nil || credential != connectors.BearerCredential(next.Access) {
		t.Fatalf("err=%v", err)
	}
	if provider.calls != 1 || !provider.locked || provider.asked[0] != worn.Refresh {
		t.Errorf("%d renewals, locked=%t", provider.calls, provider.locked)
	}
	if current(t, tokens) != next || tokens.Held() {
		t.Errorf("the new token is not the one stored, or the lock is kept (held=%t)", tokens.Held())
	}
	if _, err := kept.Credential(context.Background()); err != nil || provider.calls != 1 {
		t.Errorf("the new token is renewed again: %d renewals, err=%v", provider.calls, err)
	}
}

// TestKeeperReadsAgainUnderTheLock: another process renewed the token while this one waited. Renewing it again would
// end the token the other one has just received.
func TestKeeperReadsAgainUnderTheLock(t *testing.T) {
	elsewhere := storedToken("elsewhere", time.Hour)
	for name, first := range map[string]core.ConnectorToken{
		"an expired token": storedToken("first", -time.Hour),
		"a refused token":  storedToken("first", time.Hour),
	} {
		tokens := contracttest.NewTokens(keptConnector, first)
		tokens.OnLock = func(s *contracttest.Tokens) {
			_ = s.WriteToken(context.Background(), keptConnector, elsewhere)
		}
		kept, provider := keeper(t, tokens, storedToken("second", time.Hour), nil)
		credential, err := kept.Replace(context.Background(), connectors.BearerCredential(first.Access))
		if err != nil || credential != connectors.BearerCredential(elsewhere.Access) || provider.calls != 0 {
			t.Errorf("%s: err=%v, %d renewals", name, err, provider.calls)
		}
		if tokens.Held() {
			t.Errorf("%s: the lock is kept", name)
		}
	}
}

func TestKeeperRenewsAValidTokenTheProviderRefused(t *testing.T) {
	first, next := storedToken("first", time.Hour), storedToken("second", time.Hour)
	kept, provider := keeper(t, contracttest.NewTokens(keptConnector, first), next, nil)
	credential, err := kept.Replace(context.Background(), connectors.BearerCredential(first.Access))
	if err != nil || credential != connectors.BearerCredential(next.Access) || provider.calls != 1 {
		t.Errorf("err=%v, %d renewals", err, provider.calls)
	}
}

func TestKeeperRecordsOnlyAFinalRefusal(t *testing.T) {
	worn := storedToken("first", -time.Hour)
	for code, recorded := range map[string]bool{"invalid_grant": true, "interaction_required": true,
		"temporarily_unavailable": false, "": false} {
		tokens := contracttest.NewTokens(keptConnector, worn)
		refusal := &core.ConnectorError{Code: core.CodeAuthRequired, Reason: "refused", RemoteCode: code}
		kept, _ := keeper(t, tokens, core.ConnectorToken{}, refusal)
		if _, err := kept.Credential(context.Background()); !errors.Is(err, refusal) {
			t.Errorf("%q: the refusal is lost: %v", code, err)
		}
		stored := current(t, tokens)
		if (stored.RefusedAt != "") != recorded {
			t.Errorf("%q: recorded=%t", code, !recorded)
		}
		if stored.Access != worn.Access || stored.Refresh != worn.Refresh || tokens.Writes() != 0 || tokens.Held() {
			t.Errorf("%q: a failed renewal changes the token, or keeps the lock", code)
		}
	}
}

func TestKeeperWithoutAToken(t *testing.T) {
	kept, provider := keeper(t, &contracttest.Tokens{}, core.ConnectorToken{}, nil)
	_, err := kept.Credential(context.Background())
	var failure *core.ConnectorError
	if !errors.As(err, &failure) || failure.Code != core.CodeAuthRequired || failure.Reason != "not connected" || provider.calls != 0 {
		t.Errorf("got %v, %d renewals", err, provider.calls)
	}
	if _, err := (connectors.Environment{Clock: contracttest.Clock{}}).NewTokenKeeper(keptConnector, "", provider.renew); err == nil {
		t.Error("a keeper opens without a store")
	}
}

// brokenStore fails with an error that quotes what it holds.
type brokenStore struct {
	*contracttest.Tokens
	secret                     string
	breaksRead, breaksTheWrite bool
}

func (s brokenStore) ReadToken(ctx context.Context, connector string) (core.ConnectorToken, bool, error) {
	if s.breaksRead {
		return core.ConnectorToken{}, false, errors.New("cannot read " + s.secret)
	}
	return s.Tokens.ReadToken(ctx, connector)
}

func (s brokenStore) WriteToken(ctx context.Context, connector string, token core.ConnectorToken) error {
	if s.breaksTheWrite {
		return errors.New("cannot write " + s.secret)
	}
	return s.Tokens.WriteToken(ctx, connector, token)
}

func TestKeeperNeverQuotesTheStore(t *testing.T) {
	worn, next := storedToken("first", -time.Hour), storedToken("second", time.Hour)
	for name, store := range map[string]brokenStore{
		"a read that fails":  {secret: worn.Refresh, breaksRead: true},
		"a write that fails": {secret: next.Refresh, breaksTheWrite: true},
	} {
		store.Tokens = contracttest.NewTokens(keptConnector, worn)
		renew := func(context.Context, core.ConnectorToken) (core.ConnectorToken, error) { return next, nil }
		kept, err := connectors.Environment{Tokens: store, Clock: contracttest.Clock{}}.NewTokenKeeper(keptConnector, "", renew)
		if err != nil {
			t.Fatal(err)
		}
		_, err = kept.Credential(context.Background())
		var failure *core.ConnectorError
		if !errors.As(err, &failure) || failure.Code != core.CodeExternal {
			t.Errorf("%s: got %v", name, err)
		}
		shown := fmt.Sprintf("%v %+v %#v %v %+v %#v", err, err, err, kept, kept, kept)
		if strings.Contains(shown, "synthetic-") {
			t.Errorf("%s: a secret shows", name)
		}
	}
}

// TestKeeperStoresANewConnection: it replaces whatever a renewal of the old one stored while the lock was awaited.
func TestKeeperStoresANewConnection(t *testing.T) {
	signedIn := storedToken("signed-in", time.Hour)
	tokens := contracttest.NewTokens(keptConnector, storedToken("first", -time.Hour))
	tokens.OnLock = func(s *contracttest.Tokens) {
		_ = s.WriteToken(context.Background(), keptConnector, storedToken("renewed", time.Hour))
	}
	kept, provider := keeper(t, tokens, core.ConnectorToken{}, nil)
	given := signedIn
	given.RefusedAt = "2026-01-14T08:00:00Z"
	if err := kept.Store(context.Background(), given); err != nil || provider.calls != 0 {
		t.Fatalf("err=%v, %d renewals", err, provider.calls)
	}
	if current(t, tokens) != signedIn || tokens.Held() {
		t.Errorf("the new connection is not the one stored, or the lock is kept (held=%t)", tokens.Held())
	}
}
