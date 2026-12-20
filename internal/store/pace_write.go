// Writing wake-up paces (ported from `cmd_poser`, `_cible` and `cmd_arreter` of
// `assistant/services_rythme.py`): `wakeup pace set` and `wakeup pace stop`. Each command runs in
// one BEGIN IMMEDIATE transaction and journals every change to `historique`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrPaceNotAGroup refuses a conversation target that is not a group or team channel.
	ErrPaceNotAGroup = errors.New("pace target is not a group or channel")
	// ErrPaceNotFound refuses stopping an unknown or inactive pace id.
	ErrPaceNotFound = errors.New("wake-up pace not found")
)

// PaceSetOptions are the validated parameters of `wakeup pace set`.
type PaceSetOptions struct {
	Axis        string
	TargetValue string
	Minutes     int
	Reason      string
	EndsAt      string
	By          string
	NowISO      string
	Loc         *time.Location
}

// PaceSetResult is the store answer of `wakeup pace set`.
type PaceSetResult struct {
	Pace        PaceLine
	Groups      int
	BlindGroups int
	Replaced    []int64
}

type paceTarget struct {
	axis      string
	target    *string
	channelID *int64
	topicID   *int64
	accountID *int64
}

// findPaceAccount resolves an account reference (`_trouver_compte`): numeric id, else unique
// slug or identifier.
func findPaceAccount(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && isDigits(ref) {
		row, err := oneRow(ctx, c, "SELECT * FROM compte WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM compte WHERE slug=? OR identifiant=?", ref, ref)
	if err != nil {
		return nil, err
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{
			ID:   mustInt(row, "id"),
			Name: entityName(row, "nom", "titre", "slug", "libelle"),
		})
	}
	picked, err := uniqueGovernanceEntity("compte", candidates, ref) //nolint:misspell // internal kind name, shared with Python
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: account %q not found", ErrGovernanceEntityNotFound, ref)
}

func resolvePaceTargetOnConn(ctx context.Context, c *sql.Conn, axis, value string) (paceTarget, error) {
	out := paceTarget{axis: axis}
	switch axis {
	case "conversation":
		channel, err := findGovernanceChannel(ctx, c, &value)
		if err != nil {
			return paceTarget{}, err
		}
		if !slices.Contains(core.GroupChannelTypes, rowString(channel, "type")) {
			return paceTarget{}, ErrPaceNotAGroup
		}
		id := mustInt(channel, "id")
		out.channelID = &id
	case "team":
		v := value
		out.target = &v
	case "topic":
		topic, err := findGovernanceTopic(ctx, c, &value)
		if err != nil {
			return paceTarget{}, err
		}
		id := mustInt(topic, "id")
		out.topicID = &id
	case "account":
		account, err := findPaceAccount(ctx, c, value)
		if err != nil {
			return paceTarget{}, err
		}
		id := mustInt(account, "id")
		out.accountID = &id
	default:
		return paceTarget{}, fmt.Errorf("unknown pace axis %q", axis)
	}
	return out, nil
}

func sameNullableString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameNullableInt64(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func paceRowMatchesTarget(row map[string]any, t paceTarget) bool {
	if rowString(row, "axe") != t.axis {
		return false
	}
	if !sameNullableString(textPtr(row, "cible"), t.target) {
		return false
	}
	cID, _ := mapIntPtr(row, "canal_id")
	tID, _ := mapIntPtr(row, "sujet_id")
	aID, _ := mapIntPtr(row, "compte_id")
	return sameNullableInt64(cID, t.channelID) &&
		sameNullableInt64(tID, t.topicID) &&
		sameNullableInt64(aID, t.accountID)
}

func mapIntPtr(row map[string]any, key string) (*int64, bool) {
	v, ok := mapInt(row, key)
	if !ok {
		return nil, false
	}
	return &v, true
}

func nullableStringArg(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullableInt64Arg(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func countTouchedGroupsOnConn(ctx context.Context, c *sql.Conn, pace core.WakePace) (int, int, error) {
	rows, err := rowMap(ctx, c,
		"SELECT c.id AS canal_id, c.type AS canal_type, c.ref_externe, c.compte_id, c.systeme, "+
			"(SELECT s.sujet_id FROM message s WHERE s.canal_id=c.id AND (s.sujet_id IS NOT NULL OR s.dossier_id IS NOT NULL) "+
			"ORDER BY s.recu_le DESC, s.id DESC LIMIT 1) AS sujet_id "+
			"FROM canal c WHERE c.type IN ('chat_groupe','canal_equipe')")
	if err != nil {
		return 0, 0, err
	}
	rule := pace.FollowRule()
	var systems []string
	for _, row := range rows {
		chID, _ := mapIntPtr(row, "canal_id")
		topID, _ := mapIntPtr(row, "sujet_id")
		accID, _ := mapIntPtr(row, "compte_id")
		feat := core.FollowMessageFeatures{
			ChannelID:   chID,
			ChannelType: rowString(row, "canal_type"),
			ExternalRef: rowString(row, "ref_externe"),
			TopicID:     topID,
			AccountID:   accID,
		}
		if core.FollowRuleTouches(rule, feat) {
			systems = append(systems, rowString(row, "systeme"))
		}
	}
	return len(systems), core.CountBlindGroups(systems), nil
}

// PaceSet writes a wake-up pace (`cmd_poser`), stopping any active pace on the same target.
func (d *DB) PaceSet(ctx context.Context, opts PaceSetOptions) (PaceSetResult, error) {
	var result PaceSetResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		target, err := resolvePaceTargetOnConn(ctx, c, opts.Axis, opts.TargetValue)
		if err != nil {
			return err
		}
		active, err := rowMap(ctx, c, "SELECT * FROM wake_pace WHERE arrete_le IS NULL AND fin_le>? ORDER BY id", opts.NowISO)
		if err != nil {
			return err
		}
		for _, row := range active {
			if !paceRowMatchesTarget(row, target) {
				continue
			}
			id := mustInt(row, "id")
			if _, err := d.updateOnConn(ctx, c, "wake_pace", id, opts.By, 0, Field{Name: "arrete_le", Value: opts.NowISO}); err != nil {
				return err
			}
			result.Replaced = append(result.Replaced, id)
		}
		rid, err := d.insertOnConn(ctx, c, "wake_pace", opts.By, 0, true,
			Field{Name: "axe", Value: target.axis},
			Field{Name: "cible", Value: nullableStringArg(target.target)},
			Field{Name: "canal_id", Value: nullableInt64Arg(target.channelID)},
			Field{Name: "sujet_id", Value: nullableInt64Arg(target.topicID)},
			Field{Name: "compte_id", Value: nullableInt64Arg(target.accountID)},
			Field{Name: "minutes", Value: opts.Minutes},
			Field{Name: "raison", Value: opts.Reason},
			Field{Name: "fin_le", Value: opts.EndsAt},
			Field{Name: "par", Value: opts.By},
		)
		if err != nil {
			return err
		}
		row, err := oneRow(ctx, c,
			"SELECT w.*, c.titre AS canal, s.slug AS sujet, k.slug AS compte FROM wake_pace w "+
				"LEFT JOIN canal c ON c.id=w.canal_id LEFT JOIN sujet s ON s.id=w.sujet_id LEFT JOIN compte k ON k.id=w.compte_id "+
				"WHERE w.id=?", rid)
		if err != nil {
			return err
		}
		result.Pace = PaceLine{
			ID: mustInt(row, "id"), Axis: rowString(row, "axe"), Target: paceTargetOf(row),
			EveryMinutes: int(mustInt(row, "minutes")), Reason: rowString(row, "raison"),
			EndsAt: localPtr(rowString(row, "fin_le"), opts.Loc),
		}
		pace := core.WakePace{
			ID: rid, Axis: target.axis, Target: ptrStrVal(target.target),
			ChannelID: target.channelID, TopicID: target.topicID, AccountID: target.accountID,
		}
		result.Groups, result.BlindGroups, err = countTouchedGroupsOnConn(ctx, c, pace)
		return err
	})
	if err != nil {
		return PaceSetResult{}, err
	}
	return result, nil
}

func ptrStrVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PaceStopOptions are the parameters of `wakeup pace stop`.
type PaceStopOptions struct {
	ID     *int64
	All    bool
	By     string
	NowISO string
}

// PaceStop stops one active wake-up pace or all active paces (`cmd_arreter`).
func (d *DB) PaceStop(ctx context.Context, opts PaceStopOptions) ([]int64, error) {
	stopped := []int64{}
	err := d.tx(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT id FROM wake_pace WHERE arrete_le IS NULL AND fin_le>? ORDER BY id", opts.NowISO)
		if err != nil {
			return err
		}
		var ids []int64
		for _, row := range rows {
			id := mustInt(row, "id")
			if opts.ID == nil || id == *opts.ID {
				ids = append(ids, id)
			}
		}
		if opts.ID != nil && len(ids) == 0 {
			return fmt.Errorf("%w: #%d", ErrPaceNotFound, *opts.ID)
		}
		for _, id := range ids {
			if _, err := d.updateOnConn(ctx, c, "wake_pace", id, opts.By, 0, Field{Name: "arrete_le", Value: opts.NowISO}); err != nil {
				return err
			}
			stopped = append(stopped, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stopped, nil
}
