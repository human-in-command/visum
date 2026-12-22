// Pure tests of the claim state machine (#798): take, take again by the same key (extends), conflict with another
// key, release, expiry, release from the console. The clock arrives with each call; no database is opened.

package core

import (
	"testing"
	"time"
)

var (
	claimNow     = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	claimAgentA  = ClaimCaller{KeyID: 1}
	claimAgentB  = ClaimCaller{KeyID: 2}
	claimConsole = ClaimCaller{Console: true}
	claimAdmin   = ClaimCaller{KeyID: 3, Admin: true} // an `admin` key (#795)
	claimKeyless = ClaimCaller{}                      // no key, through the socket: not the owner's console
)

func heldByA(minutes int) *MessageClaim {
	return &MessageClaim{KeyID: 1, Label: "agent-a", ExpiresAt: claimNow.Add(time.Duration(minutes) * time.Minute)}
}

func TestClaimMinutes(t *testing.T) {
	if got, ok := ClaimMinutes(nil); !ok || got != 30 {
		t.Errorf("default: %d %v", got, ok)
	}
	for _, tc := range []struct {
		asked int
		ok    bool
	}{{1, true}, {240, true}, {0, false}, {-5, false}, {241, false}} {
		if got, ok := ClaimMinutes(&tc.asked); ok != tc.ok || (ok && got != tc.asked) {
			t.Errorf("%d: got %d %v, want ok=%v", tc.asked, got, ok, tc.ok)
		}
	}
}

func TestTakeAFreeMessage(t *testing.T) {
	next, outcome := TakeMessageClaim(nil, claimAgentA, claimNow, 30)
	if outcome != ClaimTaken || next.KeyID != 1 || !next.ExpiresAt.Equal(claimNow.Add(30*time.Minute)) {
		t.Errorf("take: %v %+v", outcome, next)
	}
}

func TestTakeAgainBySameKeyExtends(t *testing.T) {
	next, outcome := TakeMessageClaim(heldByA(10), claimAgentA, claimNow, 30)
	if outcome != ClaimExtended || !next.ExpiresAt.Equal(claimNow.Add(30*time.Minute)) {
		t.Errorf("extend: %v %+v", outcome, next)
	}
}

func TestTakeAgainNeverShortens(t *testing.T) {
	next, outcome := TakeMessageClaim(heldByA(120), claimAgentA, claimNow, 5)
	if outcome != ClaimExtended || !next.ExpiresAt.Equal(claimNow.Add(120*time.Minute)) {
		t.Errorf("shorter take: %v %+v", outcome, next)
	}
}

func TestTakeByAnotherKeyConflicts(t *testing.T) {
	for name, caller := range map[string]ClaimCaller{"other key": claimAgentB, "console": claimConsole, "keyless": claimKeyless} {
		next, outcome := TakeMessageClaim(heldByA(10), caller, claimNow, 30)
		if outcome != ClaimHeld || next != *heldByA(10) {
			t.Errorf("%s: %v %+v", name, outcome, next)
		}
	}
}

func TestReleaseByItsHolder(t *testing.T) {
	if got := ReleaseMessageClaim(heldByA(10), claimAgentA, claimNow); got != ClaimReleased {
		t.Errorf("holder: %v", got)
	}
	if got := ReleaseMessageClaim(nil, claimAgentA, claimNow); got != ClaimNothingToRelease {
		t.Errorf("no claim: %v", got)
	}
}

func TestReleaseByAnotherKeyIsRefused(t *testing.T) {
	for name, caller := range map[string]ClaimCaller{"other key": claimAgentB, "keyless": claimKeyless} {
		if got := ReleaseMessageClaim(heldByA(10), caller, claimNow); got != ClaimReleaseRefused {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestConsoleReleasesAnyClaim(t *testing.T) {
	if got := ReleaseMessageClaim(heldByA(10), claimConsole, claimNow); got != ClaimReleased {
		t.Errorf("console: %v", got)
	}
}

func TestAnAdminKeyReleasesAnyClaim(t *testing.T) {
	if got := ReleaseMessageClaim(heldByA(10), claimAdmin, claimNow); got != ClaimReleased {
		t.Errorf("admin: %v", got)
	}
	// releasing is all it gains: a take still conflicts
	if _, outcome := TakeMessageClaim(heldByA(10), claimAdmin, claimNow, 30); outcome != ClaimHeld {
		t.Errorf("admin take: %v", outcome)
	}
}

func TestExpiredAndRevokedClaimsBlockNobody(t *testing.T) {
	revoked := heldByA(10)
	revoked.Revoked = true
	for name, cur := range map[string]*MessageClaim{"expired": heldByA(-1), "expiring now": heldByA(0), "revoked key": revoked} {
		if cur.Active(claimNow) {
			t.Errorf("%s: still active", name)
		}
		next, outcome := TakeMessageClaim(cur, claimAgentB, claimNow, 30)
		if outcome != ClaimTaken || next.KeyID != 2 {
			t.Errorf("%s: take %v %+v", name, outcome, next)
		}
		if got := ReleaseMessageClaim(cur, claimAgentB, claimNow); got != ClaimNothingToRelease {
			t.Errorf("%s: release %v", name, got)
		}
	}
	if (*MessageClaim)(nil).Active(claimNow) {
		t.Error("no claim is not active")
	}
}

// What a write on a claimed message meets (preflight open and confirm, propose).
func TestBlockingClaimIsAnothersActiveOne(t *testing.T) {
	held := ClaimOn{MessageID: 7, Claim: *heldByA(10)}
	for name, caller := range map[string]ClaimCaller{"other key": claimAgentB, "console": claimConsole, "keyless": claimKeyless} {
		got, blocked := BlockingClaim([]ClaimOn{held}, caller, claimNow)
		if !blocked || got != held {
			t.Errorf("%s: %v %+v", name, blocked, got)
		}
	}
	if _, blocked := BlockingClaim([]ClaimOn{held}, claimAgentA, claimNow); blocked {
		t.Error("the holder is not blocked by its own claim")
	}
}

func TestNoClaimExpiredOrRevokedBlocksNothing(t *testing.T) {
	revoked := *heldByA(10)
	revoked.Revoked = true
	for name, claims := range map[string][]ClaimOn{
		"none":    nil,
		"expired": {{MessageID: 7, Claim: *heldByA(0)}},
		"revoked": {{MessageID: 7, Claim: revoked}},
	} {
		if _, blocked := BlockingClaim(claims, claimAgentB, claimNow); blocked {
			t.Errorf("%s: blocked", name)
		}
	}
}

// A reply that closes several messages is blocked by a claim of another on any of them.
func TestBlockingClaimLooksAtEveryMessage(t *testing.T) {
	mine := ClaimOn{MessageID: 7, Claim: MessageClaim{KeyID: 2, ExpiresAt: claimNow.Add(time.Minute)}}
	theirs := ClaimOn{MessageID: 8, Claim: *heldByA(10)}
	got, blocked := BlockingClaim([]ClaimOn{mine, theirs}, claimAgentB, claimNow)
	if !blocked || got.MessageID != 8 {
		t.Errorf("%v %+v", blocked, got)
	}
}
