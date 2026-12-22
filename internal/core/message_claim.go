// The claim an agent takes on a message before acting on it (#798), so that two agents woken by the same message do
// not both answer it: who holds it, until when, and what a take or a release does. Pure: the current claim and the
// clock arrive with the call. A claim that expired, or whose key was revoked, holds nothing.

package core

import "time"

// CodeMessageClaimed refuses a call on a message another caller holds.
const CodeMessageClaimed = "message_claimed"

// The length of a claim, in minutes: the one taken when none is asked, and the longest a single take may ask.
const (
	ClaimDefaultMinutes = 30
	ClaimMaxMinutes     = 240
)

// ClaimCaller is who takes or releases: the client key that authenticated the call (0 without one), whether that key
// is an `admin` one (#795), and whether the call is the owner's console (no key, not through the agent socket).
type ClaimCaller struct {
	KeyID   int64
	Admin   bool
	Console bool
}

// MessageClaim is the claim standing on one message. KeyID 0 is a claim taken without a key, and Label its key's.
type MessageClaim struct {
	KeyID     int64
	Label     string
	ExpiresAt time.Time
	Revoked   bool // the holder's key has been revoked since
}

// Active says the claim still holds its message at now.
func (c *MessageClaim) Active(now time.Time) bool {
	return c != nil && !c.Revoked && now.Before(c.ExpiresAt)
}

// ClaimOutcome is what a take did.
type ClaimOutcome int

// The outcomes of a take.
const (
	ClaimTaken    ClaimOutcome = iota // the message was free
	ClaimExtended                     // the caller already held it
	ClaimHeld                         // another caller holds it: nothing changes
)

// ReleaseOutcome is what a release did.
type ReleaseOutcome int

// The outcomes of a release.
const (
	ClaimReleased         ReleaseOutcome = iota
	ClaimNothingToRelease                // no claim holds the message
	ClaimReleaseRefused                  // another caller holds it, and this one is neither the console nor an admin
)

// ClaimMinutes is the length of a take: the default when none is asked, false outside 1..ClaimMaxMinutes.
func ClaimMinutes(asked *int) (int, bool) {
	if asked == nil {
		return ClaimDefaultMinutes, true
	}
	return *asked, *asked >= 1 && *asked <= ClaimMaxMinutes
}

// TakeMessageClaim answers the claim standing after a take of minutes at now. The same caller taking again extends
// its claim and never shortens it; against another's active claim, the current one is answered unchanged.
func TakeMessageClaim(current *MessageClaim, by ClaimCaller, now time.Time, minutes int) (MessageClaim, ClaimOutcome) {
	next := MessageClaim{KeyID: by.KeyID, ExpiresAt: now.Add(time.Duration(minutes) * time.Minute)}
	if !current.Active(now) {
		return next, ClaimTaken
	}
	if current.KeyID != by.KeyID {
		return *current, ClaimHeld
	}
	next.Label = current.Label
	if current.ExpiresAt.After(next.ExpiresAt) {
		next.ExpiresAt = current.ExpiresAt
	}
	return next, ClaimExtended
}

// ReleaseMessageClaim says what a release does: a caller releases its own claim, the console and an `admin` key
// release any.
func ReleaseMessageClaim(current *MessageClaim, by ClaimCaller, now time.Time) ReleaseOutcome {
	switch {
	case !current.Active(now):
		return ClaimNothingToRelease
	case by.Console || by.Admin || current.KeyID == by.KeyID:
		return ClaimReleased
	default:
		return ClaimReleaseRefused
	}
}

// ClaimOn is the claim standing on one message.
type ClaimOn struct {
	MessageID int64
	Claim     MessageClaim
}

// BlockingClaim is the first claim another caller holds among those on the messages a write answers, if any. The
// console is another caller like any: it releases the claim first.
func BlockingClaim(claims []ClaimOn, by ClaimCaller, now time.Time) (ClaimOn, bool) {
	for _, on := range claims {
		if on.Claim.Active(now) && on.Claim.KeyID != by.KeyID {
			return on, true
		}
	}
	return ClaimOn{}, false
}
