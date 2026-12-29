// The two reads of search go around the `message` view (FTS5 table, stored vectors) and are cut here (#721).
// Without a reach every helper hands its input back unchanged.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The owner's listings leave `welcome` under a reach, but the mandates naming the key (#797); the rules stay,
// read cut to the reach as `rule list` shows them (#940).
func (d *DB) reachWelcome(result WelcomeResult) WelcomeResult {
	if d.reach == nil {
		return result
	}
	result.Mandates = slices.DeleteFunc(slices.Clone(result.Mandates), func(m WelcomeMandate) bool { return !d.ownMandate(m.KeyID) })
	result.RulesToSort = 0
	result.FollowRules = []FollowLine{}
	result.NoFollowRule = false
	result.Paces = []PaceLine{}
	result.StylesToValidate = 0
	result.Learning = reachLearningBlock(result.Learning)
	return result
}

// The review stays the owner's, outside any reach: no signal.
func reachLearningBlock(block core.LearningProactiveBlock) core.LearningProactiveBlock {
	return core.LearningProactiveBlock{
		LastMaintenanceLocal: block.LastMaintenanceLocal, IntervalDays: block.IntervalDays,
		ByFamily: map[string]int{}, Signals: []core.LearningSignal{}, See: block.See,
	}
}

// The owner's listings stay out of a reached checkpoint, as in reachWelcome.
func (d *DB) reachCheckpointExtras(extras *CheckpointExtras) *CheckpointExtras {
	if d.reach == nil || extras == nil {
		return extras
	}
	extras.ProposedMandates = []ProposedMandate{}
	extras.Paces = []PaceLine{}
	extras.WeeklyReview = nil
	return extras
}

// Its own mandates are the only ones a reach still shows (#797).
func (d *DB) ownMandate(mandateKey *int64) bool {
	return mandateKey != nil && d.keyCaller.ID != 0 && *mandateKey == d.keyCaller.ID
}

func (d *DB) reachStateSnapshot(snap StateSnapshot) StateSnapshot {
	if d.reach == nil {
		return snap
	}
	snap.ActiveMandates = slices.DeleteFunc(slices.Clone(snap.ActiveMandates), func(m StateMandate) bool { return !d.ownMandate(m.KeyID) })
	return snap
}

// Under a reach the external-content FTS5 table, which reads `main.message` itself, is joined to the cut view, so
// that candidates, bm25 order and word counts see only what is in reach.
func (d *DB) messageFTS() string {
	if d.reach == nil {
		return "message_fts"
	}
	return "message_fts JOIN message reach_m ON reach_m.id=message_fts.rowid"
}

func (d *DB) messageCJKFTS() string {
	if d.reach == nil {
		return "message_cjk_fts"
	}
	return "message_cjk_fts JOIN message reach_m ON reach_m.id=message_cjk_fts.rowid"
}

// Vectors out of reach never take a place among the semantic candidates. "" without a reach or when no asked
// table is cut.
func (d *DB) reachEmbeddingExclusionSQL(tables []string) string {
	if d.reach == nil {
		return ""
	}
	return reachEmbeddingExclusion(tables)
}

func reachEmbeddingExclusion(tables []string) string {
	branches := []string{}
	for _, table := range tables {
		switch table {
		case "message", "evenement", "proposition":
			branches = append(branches, "(objet_table='"+table+"' AND objet_id NOT IN (SELECT id FROM "+table+"))")
		}
	}
	if len(branches) == 0 {
		return ""
	}
	return " AND NOT (" + strings.Join(branches, " OR ") + ")"
}
