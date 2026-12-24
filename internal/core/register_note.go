// Rows in, values out; nothing is read or written here.

package core

import "strings"

// An automatic mode only answers somebody still waiting. In the notes chat the mark is always the marked one,
// whatever the matrix says: the application signs everything there with the owner's name.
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

// nil when the text is blank.
func RegisterNoteText(text string) *string {
	stripped := pythonStrip(text)
	if stripped == "" {
		return nil
	}
	return &stripped
}

// nil for no option.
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

func RegisterRecipients(names []string, authorName string) string {
	if joined := strings.Join(names, ", "); joined != "" {
		return joined
	}
	return authorName
}
