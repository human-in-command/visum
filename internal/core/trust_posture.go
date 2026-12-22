// The trust posture of a setup (#743): the facts an owner needs to see what Visum guarantees where they run it —
// the approval mode, the access mode, whether the call came through the socket, the automatic-send guards and the
// automatic mandates that rest on them — and the one warning a declared approval under an automatic mandate raises.
// Pure: the settings and the mandates come in as values, the block and the warning go out. It holds facts only:
// no score, no grade, no verdict.

package core

// The flags an automatic mandate can carry in the posture, in the order they are reported.
const (
	TrustFlagUnmarked         = "unmarked"
	TrustFlagAllowsCommitment = "allows_commitment"
	TrustFlagUnsupervised     = "unsupervised"
	TrustFlagNoExpiry         = "no_expiry"
)

// TrustRule is one row of a mandate's policy as the posture reads it: its send mode and its mark.
type TrustRule struct {
	Send string
	Mark string
}

// TrustMandateFacts is one active mandate as the posture reads it.
type TrustMandateFacts struct {
	ID          int64
	Commitment  bool
	Supervision string
	HasExpiry   bool
	Rules       []TrustRule
}

// TrustMandate is one automatic mandate with the flags that apply to it.
type TrustMandate struct {
	ID    int64
	Flags []string
}

// TrustMandateOf answers the automatic mandate a mandate is: one of its rules sends without the owner's word
// (`auto`). ok is false for a mandate that only proposes or never sends. Unmarked means an automatic rule sends
// with the ninja mark, that is with no sign of the agent.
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

// TrustKeyReach is the reach of the client key a call presented (#721), by slug. No space and no account is a key that
// reads everything.
type TrustKeyReach struct {
	Spaces   []string
	Accounts []string
}

// Restricted says the call is cut to a reach: false with no key, or with a key that has none.
func (r *TrustKeyReach) Restricted() bool {
	return r != nil && len(r.Spaces)+len(r.Accounts) > 0
}

// TrustInput is what the posture is built from. ApprovalVerify is the mode as configured (`none`, `notes` or
// `bridge`), AccessMode the effective access mode. DatabaseReadable is nil when the answer cannot tell (a call
// served through the socket runs as another user than the caller). KeyReach is nil when the call presented no key.
type TrustInput struct {
	ApprovalVerify       string
	AccessMode           string
	ServedBySocket       bool
	DatabaseReadable     *bool
	AutoBlockAttachments bool
	AutoMandates         []TrustMandate
	KeyReach             *TrustKeyReach
}

// TrustPosture is the block of `welcome` and `state`, with the warning it raises.
type TrustPosture struct {
	ApprovalVerify       string
	AccessMode           string
	ServedBySocket       bool
	DatabaseReadable     *bool
	AutoBlockAttachments bool
	AutoMandates         []TrustMandate
	KeyReach             *TrustKeyReach
	// MandatesWithheld is true for a key with a reach: the owner's mandates are not listed to it, and the block says
	// so instead of showing none.
	MandatesWithheld bool
	// DeclaredAutoWarning is true when an automatic mandate is active while the approvals it rests on are only
	// declared (`[approval] verify = none`): the one line both commands then add to their warnings.
	DeclaredAutoWarning bool
}

// TrustPostureOf builds the posture from its inputs and decides the warning. Under a reach the mandates are withheld,
// and with them the warning that would tell of them. Pure.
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
	posture.DeclaredAutoWarning = in.ApprovalVerify == ApprovalVerifyNone && len(in.AutoMandates) > 0
	return posture
}
