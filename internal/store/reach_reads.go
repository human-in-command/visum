// The reads a client key's reach cuts beyond the TEMP views (#721): the owner's rule listings a reach-aware command
// would otherwise show, and the two reads of search that go around the `message` view (the FTS5 table and the stored
// vectors). Without a reach every helper here hands its input back unchanged.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// reachWelcome drops from `welcome` the owner's rule listings under a reach: mandates and their mode lines, but the
// ones that name the key itself (#797), rules
// and rules to sort, follow rules, wake-up paces, styles to validate and the learning review. Rules are the owner's
// memory, not partitioned by space (Q1a, #799), and a listing of them can name conversations and accounts out of
// the reach; the rules that apply to an object in reach still show where that object is read.
func (d *DB) reachWelcome(result WelcomeResult) WelcomeResult {
	if d.reach == nil {
		return result
	}
	result.Mandates = slices.DeleteFunc(slices.Clone(result.Mandates), func(m WelcomeMandate) bool { return !d.ownMandate(m.KeyID) })
	result.Rules = []RuleLine{}
	result.RulesToSort = 0
	result.FollowRules = []FollowLine{}
	result.Paces = []PaceLine{}
	result.StylesToValidate = 0
	result.Learning = reachLearningBlock(result.Learning)
	return result
}

// reachLearningBlock is a learning block with no signal: the review stays the owner's, outside any reach.
func reachLearningBlock(block core.LearningProactiveBlock) core.LearningProactiveBlock {
	return core.LearningProactiveBlock{
		LastMaintenanceLocal: block.LastMaintenanceLocal, IntervalDays: block.IntervalDays,
		ByFamily: map[string]int{}, Signals: []core.LearningSignal{}, See: block.See,
	}
}

// reachCheckpointExtras drops from a checkpoint of `to-handle` the proposed mandates, the wake-up paces and the
// weekly learning review under a reach, for the reason reachWelcome gives.
func (d *DB) reachCheckpointExtras(extras *CheckpointExtras) *CheckpointExtras {
	if d.reach == nil || extras == nil {
		return extras
	}
	extras.ProposedMandates = []ProposedMandate{}
	extras.Paces = []PaceLine{}
	extras.WeeklyReview = nil
	return extras
}

// ownMandate says a mandate names the key of the call: the only ones a reach still shows (#797).
func (d *DB) ownMandate(mandateKey *int64) bool {
	return mandateKey != nil && d.keyCaller.ID != 0 && *mandateKey == d.keyCaller.ID
}

// reachStateSnapshot drops from `state` under a reach the active mandates that do not name the key.
func (d *DB) reachStateSnapshot(snap StateSnapshot) StateSnapshot {
	if d.reach == nil {
		return snap
	}
	snap.ActiveMandates = slices.DeleteFunc(slices.Clone(snap.ActiveMandates), func(m StateMandate) bool { return !d.ownMandate(m.KeyID) })
	return snap
}

// messageFTS is what a lexical read of the messages selects from: the FTS5 table alone without a reach; under a
// reach, joined to `message` (the cut view) by rowid, so the candidates, the bm25 order and the word counts of a
// search see only the messages in reach. The FTS5 table is external-content and reads `main.message` itself.
func (d *DB) messageFTS() string {
	if d.reach == nil {
		return "message_fts"
	}
	return "message_fts JOIN message reach_m ON reach_m.id=message_fts.rowid"
}

// reachEmbeddingExclusionSQL is the condition appended to the vector reads of a search under a reach: the vectors
// of messages, events and proposals out of reach never take a place among the semantic candidates. "" without a
// reach, or when no asked table is cut. Pure SQL text over the cut views.
func (d *DB) reachEmbeddingExclusionSQL(tables []string) string {
	if d.reach == nil {
		return ""
	}
	return reachEmbeddingExclusion(tables)
}

// reachEmbeddingExclusion is the SQL of reachEmbeddingExclusionSQL for the asked tables. Pure.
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
