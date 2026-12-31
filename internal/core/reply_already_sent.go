package core

import "time"

type LaterReply struct {
	At         string `json:"at"`
	ProposalID *int64 `json:"proposal_id"`
	Owner      bool   `json:"-"`
	Group      bool   `json:"group,omitempty"`
}

func ReplyAlreadySentAlert(reply LaterReply, loc *time.Location, tr *Translator) PreflightAlert {
	at := reply.At
	if parsed, err := ParseUTC(reply.At); err == nil {
		at = LocalISO(parsed, loc)
	}
	key, params := "msg.services_preflight.reply_already_sent", []Param{StringParam("at", at)}
	switch {
	case reply.ProposalID != nil:
		key, params = key+"_proposal", append(params, IntParam("id", *reply.ProposalID))
	case reply.Group:
		key += "_group"
	case reply.Owner:
		key += "_owner"
	}
	text := tr.T(key, params...)
	return PreflightAlert{Code: alertCodeReponseDejaPartie, Severity: AlertAttention, Text: text}
}
