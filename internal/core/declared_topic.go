// The topic a pre-flight declares is not always the topic a send obeys: `send` reads the topic recorded on the message,
// and only one set with `message qualify --topic` drives the matrix. This file tells when the two differ and what to
// run so they agree. Pure.

package core

import "strconv"

// The stored source of a topic set on purpose, by `message qualify --topic`.
const topicSourceExplicit = "explicite"

// UndrivenTopic is a declared topic that the send of a message will not obey: Slug is the topic declared, MessageID the
// message to qualify.
type UndrivenTopic struct {
	MessageID int64
	Slug      string
}

// DeclaredTopicDrives reports whether the send of a message obeys the declared topic: the message carries that very
// topic, set explicitly. A topic inherited, of unknown origin, other or absent does not.
func DeclaredTopicDrives(declaredID int64, messageTopicID *int64, messageTopicSource string) bool {
	return messageTopicID != nil && *messageTopicID == declaredID && messageTopicSource == topicSourceExplicit
}

// QualifyTopicCommand is the ready command that makes a message carry a topic for the send; the placeholder stands in
// when the topic is not known.
func QualifyTopicCommand(tr *Translator, messageID int64, slug string) string {
	if slug == "" {
		slug = "SLUG"
	}
	return tr.T("preflight.qualify_topic_command", StringParam("id", strconv.FormatInt(messageID, 10)),
		StringParam("sujet", slug))
}

// QualifyTopicFix is the fix of a `proposal_missing` refusal of a message whose topic the send ignores.
func QualifyTopicFix(tr *Translator, messageID int64, slug string) string {
	return tr.T("regles.proposition_absente_fix_sujet", StringParam("commande", QualifyTopicCommand(tr, messageID, slug)))
}

// AnnouncedMode is the mode a pre-flight of an answer says, from the one read with the topic of the message, which the
// send obeys, and the one read with the topic declared: the stricter of the two, so that a "never" on either is told.
// The mark stays the one of the send, and a commitment needs a mandate on both sides. declared reports that the
// declared topic decided, its explanation with it.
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
