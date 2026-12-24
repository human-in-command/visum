// A send obeys the topic recorded on the message, and only one set with `message qualify --topic` drives the matrix.

package core

import "strconv"

const topicSourceExplicit = "explicite"

type UndrivenTopic struct {
	MessageID int64
	Slug      string
}

// Only a topic set explicitly on the message counts: an inherited or unknown-origin topic does not.
func DeclaredTopicDrives(declaredID int64, messageTopicID *int64, messageTopicSource string) bool {
	return messageTopicID != nil && *messageTopicID == declaredID && messageTopicSource == topicSourceExplicit
}

func QualifyTopicCommand(tr *Translator, messageID int64, slug string) string {
	if slug == "" {
		slug = "SLUG"
	}
	return tr.T("preflight.qualify_topic_command", StringParam("id", strconv.FormatInt(messageID, 10)),
		StringParam("sujet", slug))
}

func QualifyTopicFix(tr *Translator, messageID int64, slug string) string {
	return tr.T("regles.proposition_absente_fix_sujet", StringParam("commande", QualifyTopicCommand(tr, messageID, slug)))
}

// The stricter of the two modes, so that a "never" on either is told. A commitment needs a mandate on both sides; the mark stays the send's.
func AnnouncedMode(obeyed, asked SendMode) (out SendMode, declared bool) {
	out = obeyed
	if declared = sendRank(asked.Send) < sendRank(obeyed.Send); declared {
		out = asked
		out.Mark, out.MarkedText = obeyed.Mark, obeyed.MarkedText
	}
	if obeyed.CommitmentMandateID == nil || asked.CommitmentMandateID == nil {
		out.CommitmentMandateID = nil
	}
	return out, declared
}
