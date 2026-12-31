// It holds facts only: no score, no grade, no verdict (#743).

package core

const (
	TrustFlagUnmarked         = "unmarked"
	TrustFlagAllowsCommitment = "allows_commitment"
	TrustFlagUnsupervised     = "unsupervised"
	TrustFlagNoExpiry         = "no_expiry"
)

type TrustRule struct {
	Send string
	Mark string
}

type TrustMandateFacts struct {
	ID          int64
	Commitment  bool
	Supervision string
	HasExpiry   bool
	Rules       []TrustRule
}

type TrustMandate struct {
	ID    int64
	Flags []string
}

// ok is false for a mandate that never sends without the owner's word.
// Unmarked means the send shows no sign of the agent.
func TrustMandateOf(m TrustMandateFacts) (mandate TrustMandate, ok bool) {
	automatic, unmarked := false, false
	for _, rule := range m.Rules {
		if rule.Send != SendAuto {
			continue
		}
		automatic = true
		if rule.Mark == MarkNinja {
			unmarked = true
		}
	}
	if !automatic {
		return TrustMandate{}, false
	}
	flags := []string{}
	if unmarked {
		flags = append(flags, TrustFlagUnmarked)
	}
	if m.Commitment {
		flags = append(flags, TrustFlagAllowsCommitment)
	}
	if m.Supervision == SupervisionNone {
		flags = append(flags, TrustFlagUnsupervised)
	}
	if !m.HasExpiry {
		flags = append(flags, TrustFlagNoExpiry)
	}
	return TrustMandate{ID: m.ID, Flags: flags}, true
}

// No space and no account means a key that reads everything (#721).
type TrustKeyReach struct {
	Spaces   []string
	Accounts []string
}

// Restricted says the call is cut to a reach: false with no key, or with a key that has none.
func (r *TrustKeyReach) Restricted() bool {
	return r != nil && len(r.Spaces)+len(r.Accounts) > 0
}

// DatabaseReadable is nil when the answer cannot tell (a call served through the socket runs as another user).
// KeyReach is nil when the call presented no key.
type TrustInput struct {
	ApprovalVerify       string
	AccessMode           string
	ServedBySocket       bool
	DatabaseReadable     *bool
	AutoBlockAttachments bool
	AutoMandates         []TrustMandate
	AutoInForce          bool
	KeyReach             *TrustKeyReach
}

type TrustPosture struct {
	ApprovalVerify       string
	AccessMode           string
	ServedBySocket       bool
	DatabaseReadable     *bool
	AutoBlockAttachments bool
	AutoMandates         []TrustMandate
	KeyReach             *TrustKeyReach
	// True for a key with a reach: the owner's mandates are not listed, and the block says so.
	MandatesWithheld bool
	// True when an automatic mandate is in force while its approvals are only declared (`[approval] verify = none`).
	DeclaredAutoWarning bool
}

// Under a reach the mandates are withheld, and the warning with them: it would tell of them.
func TrustPostureOf(in TrustInput) TrustPosture {
	posture := TrustPosture{
		ApprovalVerify:       in.ApprovalVerify,
		AccessMode:           in.AccessMode,
		ServedBySocket:       in.ServedBySocket,
		DatabaseReadable:     in.DatabaseReadable,
		AutoBlockAttachments: in.AutoBlockAttachments,
		AutoMandates:         in.AutoMandates,
		KeyReach:             in.KeyReach,
	}
	if in.KeyReach.Restricted() {
		posture.AutoMandates, posture.MandatesWithheld = nil, true
		return posture
	}
	posture.DeclaredAutoWarning = in.ApprovalVerify == ApprovalVerifyNone && in.AutoInForce
	return posture
}
