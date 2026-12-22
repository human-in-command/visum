// The presentation, style and member decisions of the contact inventory, pure (ported from
// `services_inventaire._presentation`, `services_inventaire._meilleur_style` and
// `services_canal_membres`): which style validation applies to a contact, how the proofs that
// the owner was approached read, and how many unattached members a one-to-one chat holds.

//nolint:misspell // the stored style values of the schema shared with Python are French, byte for byte
package core

import (
	"sort"
	"strings"
)

// InventoryStyleRow is one current, not refused, owner style row as the inventory reads it: its
// target (a Has flag false when the column is NULL), its status and the fields that tell whether
// it carries anything.
type InventoryStyleRow struct {
	PersonID       int64
	HasPerson      bool
	GroupID        int64
	HasGroup       bool
	ChannelType    string
	HasChannelType bool
	ChannelID      int64
	HasChannel     bool
	TopicID        int64
	HasTopic       bool
	Status         string
	Enumerations   []string // tutoiement, registre, longueur, emojis ("" when NULL)
	Texts          []string // ouverture, cloture, langue, notes ("" when NULL)
	Examples       string   // exemples ("" when NULL)
}

// Informative says whether a style row carries any field worth taking: an enumeration past
// « inconnu », a text field, or examples.
func (r InventoryStyleRow) Informative() bool {
	for _, value := range r.Enumerations {
		if value != "" && value != "inconnu" {
			return true
		}
	}
	for _, value := range r.Texts {
		if strings.TrimSpace(value) != "" {
			return true
		}
	}
	return strings.TrimSpace(r.Examples) != "" && r.Examples != "[]"
}

// inventoryStyleValidation is the best style validation of a contact
// (`services_inventaire._meilleur_style`): the applicable validation for the person alone,
// then for each channel type they appear in; own when a contributing validated row targets
// this person or one of their groups. The Python original resolves the full style through
// `services_style.resoudre_pour`; the inventory needs only the validation, so the matching
// rule is applied here without merging fields — a row counts as contributing when it carries
// an informative field.
func inventoryStyleValidation(rows []InventoryStyleRow, personID int64, groupIDs map[int64]bool, channelTypes []string) (string, bool) {
	order := map[string]int{"aucun": 0, "non_validee": 1, "valide": 2}
	best := "aucun"
	own := false
	contexts := append([]string{""}, channelTypes...)
	for _, ctxType := range contexts {
		validation := "aucun"
		for _, row := range rows {
			if !row.appliesTo(personID, groupIDs, ctxType) {
				continue
			}
			if row.Status == "valide" {
				validation = "valide"
				if (row.HasPerson || row.HasGroup) && row.Informative() {
					own = true
				}
			} else if row.Status == "propose" && validation != "valide" {
				validation = "non_validee"
			}
		}
		if order[validation] > order[best] {
			best = validation
		}
	}
	return best, own
}

// appliesTo says whether a style row applies to the person in one channel-type context ("" for
// the person alone): not refused, its person and group targets matching, no channel or topic
// target, and its channel type, when set, the context's.
func (r InventoryStyleRow) appliesTo(personID int64, groupIDs map[int64]bool, ctxType string) bool {
	switch {
	case r.Status == "refuse":
		return false
	case r.HasPerson && r.PersonID != personID:
		return false
	case r.HasGroup && !groupIDs[r.GroupID]:
		return false
	case r.HasChannel || r.HasTopic:
		return false
	case r.HasChannelType && r.ChannelType != ctxType:
		return false
	default:
		return true
	}
}

// NormalizePresentationReasons deduplicates and sorts the reasons of each person, in place
// (`services_inventaire._presentation`), and answers the same map.
func NormalizePresentationReasons(reasons map[int64][]string) map[int64][]string {
	for pid := range reasons {
		seen := map[string]bool{}
		unique := []string{}
		for _, reason := range reasons[pid] {
			if !seen[reason] {
				seen[reason] = true
				unique = append(unique, reason)
			}
		}
		sort.Strings(unique)
		reasons[pid] = unique
	}
	return reasons
}

// UnattachedMember is one current member of a one-to-one chat attached to no person: its channel
// and its address ("" when unknown).
type UnattachedMember struct {
	ChannelID int64
	Mail      string
}

// CountFreeMembers counts, per one-to-one channel, the unattached members besides the owner
// (`services_canal_membres.membres_libres_par_canal`): a member whose address, case ignored, is
// one of the owner's is not counted. ownerAddresses holds lower-cased addresses.
func CountFreeMembers(members []UnattachedMember, ownerAddresses map[string]bool) map[int64]int {
	out := map[int64]int{}
	for _, member := range members {
		if !ownerAddresses[strings.ToLower(member.Mail)] {
			out[member.ChannelID]++
		}
	}
	return out
}
