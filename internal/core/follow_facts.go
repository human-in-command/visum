// Shared by every place that resolves a follow rule, so collection, triage and wake-up decide alike (visum#807).

package core

// A nil or empty value is a fact nobody knows: it satisfies no clause.
type FollowStoredFacts struct {
	GroupIDs     []int64
	SpaceID      *int64
	AuthorNature string
	Known        *bool

	Recipients     []MessageRecipient
	OwnerAddresses []string

	LastOwnerWriteISO string
	ReceivedAt        string
	GroupActiveDays   int // 0 is the default window

	RepliesToOwner *bool // nil without a stored reply link
	HasAttachments *bool
	MentionsOwner  *bool // nil when the source does not tell

	Mail *SourceMailFacts // nil outside mail, and for a mail stored without its typed fields
}

// Channel-dependent facts (the owner's role on mails, participation on groups) are set elsewhere.
func (m FollowMessageFeatures) WithStoredFacts(s FollowStoredFacts) FollowMessageFeatures {
	m.GroupIDs, m.SpaceID, m.AuthorNature, m.Known = s.GroupIDs, s.SpaceID, s.AuthorNature, s.Known
	m.RepliesToOwner, m.HasAttachments, m.MentionsOwner = s.RepliesToOwner, s.HasAttachments, s.MentionsOwner
	m.OwnerRole, m.OwnerParticipates = "", nil
	m.Mail = nil
	if m.ChannelType == ChannelMail {
		m.Mail = s.Mail
		m.OwnerRole = RecipientRole(s.Recipients, s.OwnerAddresses)
	}
	if containsString(GroupChannelTypes, m.ChannelType) && s.ReceivedAt != "" {
		days := s.GroupActiveDays
		if days <= 0 {
			days = DefaultFollowParticipationDays
		}
		participates := FollowOwnerParticipates(s.LastOwnerWriteISO, s.ReceivedAt, days)
		m.OwnerParticipates = &participates
	}
	return m
}
