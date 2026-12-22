// The two header readings that decide what can be trusted or which forge wrote (visum#811): the DMARC
// verdict of the owner's provider, and the notification reason of a forge, each forge a reviewed entry.

package wire

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// stripComments removes the comments and the quoted strings of a header: a sender can put `;` and
// `dmarc=pass` inside either.
func stripComments(value string) string {
	var out strings.Builder
	depth, quoted := 0, false
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c == '\\' && (quoted || depth > 0):
			i++
		case c == '"' && depth == 0:
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
			out.WriteByte(' ')
		case depth == 0:
			out.WriteByte(c)
		}
	}
	return out.String()
}

// dmarcVerdict reads the verdict in the `Authentication-Results` of the owner's provider: the topmost
// header, or the first one of the named authserv-id. A provider that names no server (Microsoft 365)
// starts with its first result.
func dmarcVerdict(results []string, authServID string) string {
	for _, result := range results {
		segments := strings.Split(strings.ToLower(stripComments(result)), ";")
		if authServID != "" {
			server := strings.Fields(segments[0])
			if len(server) == 0 || server[0] != strings.ToLower(authServID) {
				continue
			}
		}
		return segmentsVerdict(segments)
	}
	return core.MailAbsent
}

// segmentsVerdict is the `dmarc=` result of one header; verdicts that disagree count for nothing.
func segmentsVerdict(segments []string) string {
	verdict := ""
	for _, segment := range segments {
		words := strings.Fields(segment)
		if len(words) == 0 {
			continue
		}
		method, result, found := strings.Cut(words[0], "=")
		if !found || method != "dmarc" {
			continue
		}
		if !slices.Contains([]string{core.MailDMARCPass, core.MailDMARCFail}, result) {
			result = core.MailDMARCNone
		}
		if verdict != "" && verdict != result {
			return core.MailAbsent
		}
		verdict = result
	}
	if verdict == "" {
		return core.MailAbsent
	}
	return verdict
}

// githubReasons are the reasons GitHub documents, each sent as the cc address
// `<reason>@noreply.github.com`.
var githubReasons = map[string]string{
	"assign": core.MailReasonAssigned, "author": core.MailReasonAuthor, "ci_activity": core.MailReasonCIActivity,
	"comment": core.MailReasonComment, "manual": core.MailReasonManual, "mention": core.MailReasonMentioned,
	"push": core.MailReasonPush, "review_requested": core.MailReasonReviewRequested,
	"security_alert": core.MailReasonSecurityAlert, "state_change": core.MailReasonStateChange,
	"subscribed": core.MailReasonSubscribed, "team_mention": core.MailReasonTeamMention,
	"your_activity": core.MailReasonOwnActivity,
}

// gitlabReasons are the values GitLab documents for `X-GitLab-NotificationReason`.
var gitlabReasons = map[string]string{
	"own_activity": core.MailReasonOwnActivity, "assigned": core.MailReasonAssigned,
	"review_requested": core.MailReasonReviewRequested, "mentioned": core.MailReasonMentioned,
	"subscribed": core.MailReasonSubscribed, "alert_triggered": core.MailReasonAlertTriggered,
	"alert_acknowledged": core.MailReasonAlertAcknowledged, "alert_resolved": core.MailReasonAlertResolved,
	"alert_ignored": core.MailReasonAlertIgnored, "incident_triggered": core.MailReasonIncidentTriggered,
	"incident_acknowledged": core.MailReasonIncidentAcknowledged,
	"incident_resolved":     core.MailReasonIncidentResolved, "incident_ignored": core.MailReasonIncidentIgnored,
}

func notificationReason(h mailHeaders) string {
	if value := h.token("x-gitlab-notificationreason"); value != "" {
		if reason, ok := gitlabReasons[value]; ok {
			return reason
		}
		return core.MailOther
	}
	return githubReason(h)
}

// githubReason reads the reason address of a mail sent from github.com: without that condition any
// authenticated sender could forge one by copying the address. The other cc on the same domain is the
// repository's, so a known reason wins over it.
func githubReason(h mailHeaders) string {
	from := h.addresses("from")
	if len(from) != 1 || !strings.HasSuffix(from[0].Mail, "@github.com") {
		return core.MailAbsent
	}
	out := core.MailAbsent
	for _, cc := range h.addresses("cc") {
		local, domain, _ := strings.Cut(cc.Mail, "@")
		if domain != "noreply.github.com" {
			continue
		}
		if reason, ok := githubReasons[local]; ok {
			return reason
		}
		out = core.MailOther
	}
	return out
}
