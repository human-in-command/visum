// Pure rules of the sender backfill and the channel-member attachment (ported from the loops of
// `emetteur_reprendre` in `assistant/services_emetteur.py` and `membres_rattacher` in
// `assistant/services_canal_membres.py`): which stored messages get a sender value, and by which
// way a free chat member links to a person. No database, no filesystem, no clock.

package core

// Ways a free chat member links to a person, shared with Python (`membres_rattacher`).
const (
	AttachWayOwner  = "titulaire"  //nolint:misspell // internal way name, translated at the boundary
	AttachWayTeam   = "par_compte" //nolint:misspell // internal way name, translated at the boundary
	AttachWayMail   = "par_mail"   //nolint:misspell // internal way name, translated at the boundary
	AttachWayAuthor = "par_repli"  //nolint:misspell // internal way name, translated at the boundary
)

// SenderBackfillLine is one stored message row as the backfill reads it: Sender is the stored
// `emetteur` ("" when NULL), ChannelTitle the title of its channel, FromOwner the owner-side flag
// (the notes chat counts every post as owner-side: the provider signs with the owner's account).
type SenderBackfillLine struct {
	ID           int64
	Ref          string
	Sender       string
	SenderSet    bool
	Body         string
	ReceivedAt   string
	ChannelTitle string
	FromOwner    bool
}

// SenderBackfillChange is one planned sender update: the message id and the value it takes.
type SenderBackfillChange struct {
	ID     int64
	Sender string
}

// SenderValues is the closed list of `emetteur` values (`emetteur.VALEURS`).
var SenderValues = []string{SenderOwner, SenderAgent, SenderPresumedAgent, SenderOther}

// SenderBackfillPlan is the update plan of the backfill (`emetteur_reprendre`): every message whose
// decided sender differs from the stored one, skipping the ones already settled by the collection
// or by hand — unless their Graph id names a send, which is the assistant's own writing. Changes
// counts each planned value, every value present even at zero.
func SenderBackfillPlan(lines []SenderBackfillLine, sentRefs map[string]bool,
	writes []WriteLogEntry, mark string) ([]SenderBackfillChange, map[string]int64) {
	plan := []SenderBackfillChange{}
	changes := make(map[string]int64, len(SenderValues))
	for _, v := range SenderValues {
		changes[v] = 0
	}
	for _, m := range lines {
		if m.Sender == SenderAgent {
			continue // the assistant's writing, never touched again
		}
		if m.SenderSet && !sentRefs[m.Ref] {
			continue // a value already set (collection or manual correction): never overwritten
		}
		v := DecideMessageSender(SourceMessage{
			Ref: m.Ref, FromOwner: m.FromOwner, Body: m.Body, ReceivedAt: m.ReceivedAt,
		}, sentRefs, mark, writes, m.ChannelTitle)
		if v == m.Sender {
			continue
		}
		plan = append(plan, SenderBackfillChange{ID: m.ID, Sender: v})
		changes[v]++
	}
	return plan, changes
}

// MemberAttachWay decides how one free chat member can link to a person (`membres_rattacher`): the
// noted account ref alone is certain; a known owner address links to the owner; any other address
// links by identity. Never a display name. Returns "" when no identity can decide.
func MemberAttachWay(accountRef, mail string, ownerAddresses map[string]bool, hasOwner bool) string {
	if accountRef != "" {
		return AttachWayTeam
	}
	if mail == "" {
		return ""
	}
	if ownerAddresses[mail] && hasOwner {
		return AttachWayOwner
	}
	return AttachWayMail
}

// MemberFallbackReasons maps each refusal of the one-to-one fallback to its catalogue message key
// (`membres.RAISONS`); the codes are stable and shared with Python.
var MemberFallbackReasons = map[string]string{
	"aucun_auteur_autrui":      "msg.membres.no_other_author",       //nolint:misspell // refusal code shared with Python
	"plusieurs_auteurs":        "msg.membres.several_authors",       //nolint:misspell // refusal code shared with Python
	"aucun_membre_libre":       "msg.membres.no_free_member",        //nolint:misspell // refusal code shared with Python
	"plusieurs_membres_libres": "msg.membres.several_free_members",  //nolint:misspell // refusal code shared with Python
	"aucun_membre_enregistre":  "msg.membres.no_registered_member",  //nolint:misspell // refusal code shared with Python
	"auteur_deja_membre":       "msg.membres.author_already_member", //nolint:misspell // refusal code shared with Python
}
