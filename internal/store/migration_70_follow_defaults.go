// Migration 70 (visum#960): the four silences that were written in the code become follow rules anybody can see,
// confirm or remove. They carry an origin, which ranks them after every rule somebody set, so that no message of
// the base changes state or level. A base that never collected anything gets none.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(70, migrate70FollowDefaults) }

const sqlFollowOrigin = "ALTER TABLE follow_rule ADD COLUMN origine TEXT " +
	"CHECK (origine IS NULL OR origine IN ('defaut','defaut_confirme'))"

// followDefaultRules are the silences of the versions before, as rules. Pure.
func followDefaultRules() []core.FollowConditionRule {
	unknown := []core.FollowValue{core.FollowBool(false)}
	mute := func(when core.FollowCondition) core.FollowConditionRule {
		return core.FollowConditionRule{When: when, Level: "mute"}
	}
	return []core.FollowConditionRule{
		mute(core.FollowCondition{core.FactNature: {
			core.FollowText(core.AutomatedPersonNatures[0]), core.FollowText(core.AutomatedPersonNatures[1]),
		}}),
		mute(core.FollowCondition{core.FactKnown: unknown,
			core.FactSourceClass: {core.FollowText(core.SourceClassOther)}}),
		mute(core.FollowCondition{core.FactKnown: unknown, core.FactOwnerRole: {core.FollowText("cc")}}),
		mute(core.FollowCondition{core.FactKnown: unknown, core.FactOwnerParticipates: unknown}),
	}
}

func migrate70FollowDefaults(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := addColumn("follow_rule", "origine", sqlFollowOrigin)(ctx, c, env); err != nil {
		return err
	}
	collected, err := countWhere(ctx, c, "SELECT (SELECT COUNT(*) FROM compte) + (SELECT COUNT(*) FROM passe) + "+
		"(SELECT COUNT(*) FROM canal) + (SELECT COUNT(*) FROM message)")
	if err != nil || collected == 0 {
		return err
	}
	for _, rule := range followDefaultRules() {
		columns := core.FollowRuleColumns(rule)
		result, err := c.ExecContext(ctx,
			"INSERT INTO follow_rule (axe, niveau, valide_du, origine) VALUES (?,?,?,?)",
			columns.Axis, rule.Level, env.now, core.FollowOriginDefault)
		if err != nil {
			return fmt.Errorf("insert a default follow rule: %w", err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			return fmt.Errorf("read the id of a default follow rule: %w", err)
		}
		if err := insertFollowConditions(ctx, c, id, core.FollowConditionRows(rule)); err != nil {
			return err
		}
	}
	return nil
}
