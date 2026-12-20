// The decisions of `attachment list` and `attachment read` (ported from the way choice of `piece_lire`, the one retry
// of `lire_mail_avec_rattrapage` and `chemin_pieces` in `assistant/services_etat.py` and `assistant/services_mail.py`).
// Pure: reading at the source, downloading and storing the file belong to the caller.

package core

import (
	"errors"
	"path"
	"strings"
)

// The ways a file is read at its source (`voie_piece`): a mail attachment by its message, every other channel by its
// chat way — a pasted image included, the adapter tells it from the id of the file.
const (
	AttachmentWayMail = "mail"
	AttachmentWayChat = "chat"
)

// AttachmentReadWay is how a file of one channel type is read. The stale-reference retry of a read belongs to the mail
// way alone: a chat message is found again by its conversation, never by a moved id.
func AttachmentReadWay(channelType string) string {
	if channelType == ChannelMail {
		return AttachmentWayMail
	}
	return AttachmentWayChat
}

// StaleRetry says whether a failed read is tried once more after the moved mail was found again: only a stale remote
// id, and never a second time (`lire_mail_avec_rattrapage`: one retry, any other error goes up as it is).
func StaleRetry(err error, retried bool) bool {
	var failure *ConnectorError
	return !retried && errors.As(err, &failure) && failure.StaleReference
}

// ToSummariseAfterRead is `a_resumer` for the one attachment just read (`lue=True`): the agent is asked what the file
// holds unless a summary already stands — an image counts once read, which it now is.
func ToSummariseAfterRead(hasAgentSummary bool) bool { return !hasAgentSummary }

// AttachmentFilePath is where a downloaded file is stored: under the pieces directory, on a name that never leaves it
// (a separator only names a file name; a leading dot-dots is a name like any other once the slashes are gone).
func AttachmentFilePath(dir, name string) string {
	clean := strings.ReplaceAll(name, "\\", "/")
	return path.Join(dir, path.Base(strings.TrimSpace(clean)))
}

// PiecesPath is the default directory of the downloaded attachments of a system (`dossier_pieces`): the state
// directory with "pieces". The environment override is read by the platform layer, which owns the machine.
func PiecesPath(system System, env map[string]string, home string) string {
	return joinPath(system, Dirs(system, env, home).Etat, "pieces")
}
