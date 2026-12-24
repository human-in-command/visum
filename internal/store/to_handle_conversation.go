package store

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
	TakenBy      []string
}
