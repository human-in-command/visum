// The pure rules of `register note` (ported from `cmd_registre_noter` and `_mode` of `assistant/services_envoi.py`):
// the send mode a decision-log entry locks for a message (an automatic mode only answers somebody still waiting, and
// the notes chat always carries the mark), the options as Python stores them, and the recipients line. Rows in,
// values out; nothing is read or written here.

package core

import "strings"

// RegisterMessageMode is the mode a message gets once the matrix is resolved (`_mode` for a message): an automatic
// mode only answers somebody still waiting, and in the notes chat the mark is always the marked one,
// whatever the matrix says, because the application signs everything there with the owner's name.
func RegisterMessageMode(mode SendMode, channelType string, msg MessageForAuto, answeredAfter bool) SendMode {
	if obstacle := AutoObstacle(mode, channelType, &msg, answeredAfter, nil); obstacle != "" {
		mode = OnOwnerAgreement(mode, obstacle, &msg.ID)
	}
	if channelType == ChannelNotes && mode.Mark != MarkMarquee {
		mode.Mark = MarkMarquee
		mode.MarkedText = nil
	}
	return mode
}

// RegisterNoteText is the reply a note holds: the text stripped the way Python does, nothing when it is blank.
func RegisterNoteText(text string) *string {
	stripped := pythonStrip(text)
	if stripped == "" {
		return nil
	}
	return &stripped
}

// RegisterNoteOptions is the options stored with the note, as `json.dumps` writes the list; nothing for no option.
func RegisterNoteOptions(options []string) (*string, error) {
	if len(options) == 0 {
		return nil, nil
	}
	items := make([]Value, len(options))
	for i, option := range options {
		items[i] = StringValue(option)
	}
	text, err := PythonJSON(ListValue(items))
	if err != nil {
		return nil, err
	}
	return &text, nil
}

// RegisterRecipients is the recipients line of an entry: the names of the interlocutors, or the author of the message.
func RegisterRecipients(names []string, authorName string) string {
	if joined := strings.Join(names, ", "); joined != "" {
		return joined
	}
	return authorName
}
