package core

const (
	AttachWayOwner  = "titulaire"  //nolint:misspell // internal way name, translated at the boundary
	AttachWayTeam   = "par_compte" //nolint:misspell // internal way name, translated at the boundary
	AttachWayMail   = "par_mail"   //nolint:misspell // internal way name, translated at the boundary
	AttachWayAuthor = "par_repli"  //nolint:misspell // internal way name, translated at the boundary
)

// Sender is "" when the stored emetteur is NULL. In the notes chat every post counts as owner-side:
// the provider signs with the owner's account.
type SenderBackfillLine struct {
	ID           int64
	Ref          string
	Sender       string
	SenderSet    bool
	Body         string
	ReceivedAt   string
	ChannelTitle string
	FromOwner    bool
	SentCopy     bool
}

type SenderBackfillChange struct {
	ID     int64
	Sender string
}

var SenderValues = []string{SenderOwner, SenderAgent, SenderPresumedAgent, SenderOther}

// Skips the messages settled by the collection or by hand, unless their Graph id names a send of the assistant.
// Changes has every value present, even at zero.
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
		if m.SenderSet && !sentRefs[m.Ref] && !m.SentCopy {
			continue // a value already set (collection or manual correction): never overwritten
		}
		v := DecideMessageSender(SourceMessage{
			Ref: m.Ref, FromOwner: m.FromOwner, Body: m.Body, ReceivedAt: m.ReceivedAt,
		}, sentRefs, mark, writes, m.ChannelTitle)
		if m.SentCopy {
			v = SenderAgent
		}
		if v == m.Sender {
			continue
		}
		plan = append(plan, SenderBackfillChange{ID: m.ID, Sender: v})
		changes[v]++
	}
	return plan, changes
}

// Never by display name: a name is no identity. "" when no identity can decide.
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

// Codes are stable and shared with Python: renaming one breaks the refusal.
var MemberFallbackReasons = map[string]string{
	"aucun_auteur_autrui":      "msg.membres.no_other_author",       //nolint:misspell // refusal code shared with Python
	"plusieurs_auteurs":        "msg.membres.several_authors",       //nolint:misspell // refusal code shared with Python
	"aucun_membre_libre":       "msg.membres.no_free_member",        //nolint:misspell // refusal code shared with Python
	"plusieurs_membres_libres": "msg.membres.several_free_members",  //nolint:misspell // refusal code shared with Python
	"aucun_membre_enregistre":  "msg.membres.no_registered_member",  //nolint:misspell // refusal code shared with Python
	"auteur_deja_membre":       "msg.membres.author_already_member", //nolint:misspell // refusal code shared with Python
}
