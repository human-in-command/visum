package core

import "testing"

func TestCheckpointNoteSentence(t *testing.T) {
	for note, want := range map[CheckpointNote]string{
		CheckpointNoteDone:       "msg.services_etat.read_only_checkpoint",
		CheckpointNoteFailed:     "msg.services_etat.read_only_checkpoint_not_noted",
		CheckpointNoteNotAllowed: "msg.services_etat.read_only_checkpoint_not_allowed",
	} {
		if got := note.Sentence(); got != want {
			t.Errorf("%d: %s, want %s", note, got, want)
		}
	}
}
