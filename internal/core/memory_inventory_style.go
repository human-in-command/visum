// Presentation, style and member decisions of the contact inventory. Pure.

//nolint:misspell // the stored style values of the schema shared with Python are French, byte for byte
package core

import (
	"sort"
	"strings"
)

// A Has flag is false when its column is NULL.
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
	Enumerations   []string // "" when NULL
	Texts          []string // "" when NULL
	Examples       string   // "" when NULL
}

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

// Only the validation is needed, so no fields are merged: a contributing row carries an informative field.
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

// ctxType "" means the person alone.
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

// Address is "" when unknown.
type UnattachedMember struct {
	ChannelID int64
	Mail      string
}

// ownerAddresses holds lower-cased addresses; a member on one of them is the owner, not counted.
func CountFreeMembers(members []UnattachedMember, ownerAddresses map[string]bool) map[int64]int {
	out := map[int64]int{}
	for _, member := range members {
		if !ownerAddresses[strings.ToLower(member.Mail)] {
			out[member.ChannelID]++
		}
	}
	return out
}
