// The shape of a stored row as the pure processing state reads it.

package store

import "github.com/human-in-command/visum/internal/core"

// triageMessageOf maps a row to the shape the pure processing state reads.
func triageMessageOf(row TriageRow, ownerRole string) core.TriageMessage {
	msg := core.TriageMessage{
		ID: row.ID, Status: row.Status, ReceivedAt: textValue(row.ReceivedAt),
		FromOwner: row.FromOwner, AuthorPersonID: row.AuthorPersonID,
		AuthorName: textValue(row.AuthorName), AuthorMail: textValue(row.AuthorMail),
		AuthorNature: textValue(row.AuthorNature), Urgency: row.Urgency,
		CaseID: row.CaseID, CaseState: textValue(row.CaseState), OwnerRole: ownerRole,
		ChannelType: textValue(row.ChannelType), MeetingResponse: textValue(row.MeetingResponse),
		Subject: textValue(row.Subject), Body: textValue(row.Body),
		FollowRuleID: row.FollowRuleID, UrgencyRuleID: row.UrgencyRuleID,
	}
	if row.Sender != nil {
		msg.Sender = *row.Sender
		msg.HasSender = true
	}
	if row.StatusBy != nil {
		msg.StatusBy = row.StatusBy
	}
	if row.StatusReason != nil {
		msg.StatusReason = *row.StatusReason
	}
	if row.StatusAt != nil {
		msg.StatusAt = *row.StatusAt
	}
	return msg
}
