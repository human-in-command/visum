package core

import (
	"fmt"
	"strings"
)

func sendEnglish(send string) string {
	switch send {
	case SendNever:
		return "never"
	case SendProposal:
		return "proposal"
	case SendAuto:
		return "auto"
	default:
		return send
	}
}

func markEnglish(mark string) string {
	switch mark {
	case MarkMarquee:
		return "marked"
	case MarkNinja:
		return "ninja"
	default:
		return mark
	}
}

func channelTypeEnglish(channelType string) string {
	switch channelType {
	case "chat_1a1":
		return "one_on_one_chat"
	case "chat_groupe":
		return "group_chat"
	case "canal_equipe":
		return "team_channel"
	default:
		return channelType
	}
}

func describeRule(r SendRule) string {
	if r.Hidden {
		return fmt.Sprintf("a rule of the owner -> %s/%s", sendEnglish(r.Send), markEnglish(r.Mark))
	}
	pieces := []string{}
	if r.ChannelID != nil {
		pieces = append(pieces, fmt.Sprintf("channel %d", *r.ChannelID))
	} else if r.ChannelType != nil {
		pieces = append(pieces, fmt.Sprintf("type %s", channelTypeEnglish(*r.ChannelType)))
	} else {
		pieces = append(pieces, "any channel")
	}
	if r.PersonID != nil {
		pieces = append(pieces, fmt.Sprintf("person %d", *r.PersonID))
	} else if r.GroupID != nil {
		pieces = append(pieces, fmt.Sprintf("group %d", *r.GroupID))
	} else {
		pieces = append(pieces, "any contact")
	}
	if r.TopicID != nil {
		pieces = append(pieces, fmt.Sprintf("topic %d", *r.TopicID))
	} else {
		pieces = append(pieces, "any topic")
	}
	origin := "system default"
	if !r.SystemDefault && r.MandateID != nil {
		origin = fmt.Sprintf("mandate #%d", *r.MandateID)
		if r.MandateTitle != nil && *r.MandateTitle != "" {
			origin += fmt.Sprintf(" (%s)", *r.MandateTitle)
		}
	}
	return fmt.Sprintf("rule %d (%s) -> %s/%s [%s]", r.ID, strings.Join(pieces, ", "),
		sendEnglish(r.Send), markEnglish(r.Mark), origin)
}
