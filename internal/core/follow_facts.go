// The stored values the follow facts are built from (visum#807). Every place that resolves a follow rule
// on a message or a conversation hands them over the same way, so that collection, triage and the
// wake-up side decide the same message alike.

package core

// FollowStoredFacts are the values read from the store beside the features of a message or of a
// conversation. A nil or empty one is a fact nobody knows: it satisfies no clause.
type FollowStoredFacts struct {
	GroupIDs     []int64 // the author's current groups
	SpaceID      *int64  // the conversation's space
	AuthorNature string  // the author's declared nature, as stored
	Known        *bool   // the owner or the agent wrote to the author

	Recipients     []MessageRecipient // of a mail
	OwnerAddresses []string

	LastOwnerWriteISO string // the owner's last writing in the conversation, at ReceivedAt
	ReceivedAt        string // the moment the conversation is judged at
	GroupActiveDays   int    // 0 is the default window

	RepliesToOwner *bool // nil without a stored reply link
	HasAttachments *bool
	MentionsOwner  *bool // nil when the source does not tell

	Mail *SourceMailFacts // nil outside mail, and for a mail stored without its typed fields
}

// WithStoredFacts is m with the facts built from stored values. What depends on the kind of channel is
// left out elsewhere: the owner's role on mails, their participation on group conversations.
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
