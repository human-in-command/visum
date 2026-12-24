// Claim on a message, so two agents woken by the same message never both answer it (#798).
// A claim that expired, or whose key was revoked, holds nothing.

package core

import "time"

const CodeMessageClaimed = "message_claimed"

// Claim lengths, in minutes.
const (
	ClaimDefaultMinutes = 30
	ClaimMaxMinutes     = 240
)

// KeyID 0 means no key. Admin (#795) and the owner's console (no key, not through the agent socket)
// may release another caller's claim.
type ClaimCaller struct {
	KeyID   int64
	Admin   bool
	Console bool
}

// KeyID 0 is a claim taken without a key.
type MessageClaim struct {
	KeyID     int64
	Label     string
	ExpiresAt time.Time
	Revoked   bool
}

func (c *MessageClaim) Active(now time.Time) bool {
	return c != nil && !c.Revoked && now.Before(c.ExpiresAt)
}

type ClaimOutcome int

const (
	ClaimTaken ClaimOutcome = iota
	ClaimExtended
	ClaimHeld
)

type ReleaseOutcome int

const (
	ClaimReleased ReleaseOutcome = iota
	ClaimNothingToRelease
	ClaimReleaseRefused // refused on another's claim unless the caller is the console or an admin
)

// The default when none is asked; false outside 1..ClaimMaxMinutes.
func ClaimMinutes(asked *int) (int, bool) {
	if asked == nil {
		return ClaimDefaultMinutes, true
	}
	return *asked, *asked >= 1 && *asked <= ClaimMaxMinutes
}

// The same caller taking again extends its claim, never shortens it; against another's active claim
// the current one is kept.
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

// A caller releases its own claim; the console and an admin key release any.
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

type ClaimOn struct {
	MessageID int64
	Claim     MessageClaim
}

// The console is another caller like any: it must release a claim before a write on that message.
func BlockingClaim(claims []ClaimOn, by ClaimCaller, now time.Time) (ClaimOn, bool) {
	for _, on := range claims {
		if on.Claim.Active(now) && on.Claim.KeyID != by.KeyID {
			return on, true
		}
	}
	return ClaimOn{}, false
}
