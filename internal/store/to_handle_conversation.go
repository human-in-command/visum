// One conversation of the `to-handle` screen.
package store

// ToHandleConversation is one conversation of the grouped view (`_conversation_publique`),
// before its public rendering.
type ToHandleConversation struct {
	Conversation *int64
	Title        *string
	ChannelType  string
	State        string
	Cause        string
	Messages     int
	IDs          []int64
	LastReceived *string
	Urgency      string
	FirstContact bool
	ToValidate   []int64
	CoveredBy    *int64
	ToConfirm    []int64
	SourceUnread *bool
	Notes        []string
	TakenBy      []string // the agents that count it at their own checkpoint (visum#928)
}
