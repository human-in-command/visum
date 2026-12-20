// The two writes of the known conversations (ported from `canal_poser` and `canal_reactif` of
// `assistant/services_canal.py`): `channel set` registers a conversation, `channel make-reactive` arms,
// extends or removes its temporary reactive window. Both run in one transaction and journal every column
// they change in `historique`, the way the reference does; the pure window computation is `core`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ChannelSetInput is `channel set`: the system, the type, the external id and the optional title.
type ChannelSetInput struct {
	System string
	Type   string
	Ref    string
	Title  *string //nolint:misspell // stored column name, shared with Python
	By     string
}

// ChannelSetResult is the answer of `channel set`: the channel id and whether it was created.
type ChannelSetResult struct {
	ID      int64
	Created bool
}

// ChannelSet is `channel set` (`canal_poser`): it creates the conversation when its (system, external ref)
// pair is unknown and answers the existing one otherwise, without touching its title or type. The insert is
// traced, one `historique` line per column.
func (d *DB) ChannelSet(ctx context.Context, in ChannelSetInput) (ChannelSetResult, error) {
	var out ChannelSetResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		existing, err := oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND ref_externe=? LIMIT 1",
			in.System, in.Ref)
		if err != nil {
			return err
		}
		if existing != nil {
			out.ID = mustInt(existing, "id")
			return nil
		}
		id, err := d.insertOnConn(ctx, c, "canal", in.By, 0, true,
			Field{Name: "systeme", Value: in.System}, //nolint:misspell // stored column name, shared with Python
			Field{Name: "type", Value: in.Type},
			Field{Name: "ref_externe", Value: in.Ref},           //nolint:misspell // stored column name, shared with Python
			Field{Name: "titre", Value: optionalText(in.Title)}, //nolint:misspell // stored column name, shared with Python
		)
		if err != nil {
			return err
		}
		out.ID = id
		out.Created = true
		return nil
	})
	return out, err
}

// ChannelReactiveOptions is `channel make-reactive`: the conversation reference, the removal flag and the
// requested duration (nil when the option never stood; the store then applies the reference default).
type ChannelReactiveOptions struct {
	Ref     string
	Remove  bool
	Minutes *int
	By      string
	NowISO  string
	Loc     *time.Location
	Tr      *core.Translator
}

// ChannelReactiveResult is the answer of `channel make-reactive` in stored terms; the command renders it.
type ChannelReactiveResult struct {
	ID            int64
	Title         *string
	Type          string
	ExternalRef   string
	Action        string
	ActiveBefore  bool
	Active        bool
	ReactiveUntil *string // local time of the new bound, null when inactive
	Minutes       *int    // effective duration, null on a removal
	RemainingMin  int
	Postponed     int64
}

// ChannelAmbiguousError refuses a channel reference matched by several channels, with their ids.
type ChannelAmbiguousError struct {
	IDs []int64
}

// Error implements the error interface; the command words the ids with the catalogue message.
func (e *ChannelAmbiguousError) Error() string { return "channel reference is ambiguous" }

// ChannelNotReactiveError refuses a conversation that cannot enter reactive mode, with its type.
type ChannelNotReactiveError struct {
	ID   int64
	Type string
}

// Error implements the error interface; the command words the type with the catalogue message.
func (e *ChannelNotReactiveError) Error() string {
	return "channel " + strconv.FormatInt(e.ID, 10) + " (" + e.Type + ") is not reactive"
}

// ChannelReactiveSet is `channel make-reactive` (`canal_reactif`): it resolves the conversation, refuses the
// types that cannot enter reactive mode, computes the new bound with `core.ReactiveEnd` (never shorter than
// the active window), writes `canal.reactif_jusqu_a` and journals the change. A removal writes NULL.
func (d *DB) ChannelReactiveSet(ctx context.Context, in ChannelReactiveOptions) (ChannelReactiveResult, error) {
	var out ChannelReactiveResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		canal, err := channelOnConn(ctx, c, in.Ref)
		if err != nil {
			return err
		}
		channelType := rowString(canal, "type")
		if !isReactiveType(channelType) {
			return &ChannelNotReactiveError{ID: mustInt(canal, "id"), Type: channelType}
		}
		stored := rowString(canal, "reactif_jusqu_a") //nolint:misspell // stored column name, shared with Python
		action, updated, effective, activeBefore, err := channelReactiveDecision(
			stored, in.Remove, in.Minutes, in.NowISO, in.Tr)
		if err != nil {
			return err
		}
		newValue := any(nil)
		if updated != nil {
			newValue = *updated
		}
		if !sameValue(canal["reactif_jusqu_a"], newValue) { //nolint:misspell // stored column name, shared with Python
			if _, err := d.updateOnConn(ctx, c, "canal", mustInt(canal, "id"), in.By, 0,
				Field{Name: "reactif_jusqu_a", Value: newValue}); err != nil { //nolint:misspell // stored column name, shared with Python
				return err
			}
		}
		bound := ""
		if updated != nil {
			bound = *updated
		}
		active, err := core.IsReactive(bound, in.NowISO)
		if err != nil {
			return err
		}
		remaining, err := channelRemainingMinutes(bound, active, in.NowISO)
		if err != nil {
			return err
		}
		postponed, err := postponedPending(ctx, c, mustInt(canal, "id"))
		if err != nil {
			return err
		}
		out = ChannelReactiveResult{
			ID:            mustInt(canal, "id"),
			Title:         textPtr(canal, "titre"), //nolint:misspell // stored column name, shared with Python
			Type:          channelType,
			ExternalRef:   truncateRunes(rowString(canal, "ref_externe"), 40), //nolint:misspell // stored column name, shared with Python
			Action:        action,
			ActiveBefore:  activeBefore,
			Active:        active,
			ReactiveUntil: localPtr(bound, in.Loc),
			Minutes:       effective,
			RemainingMin:  remaining,
			Postponed:     postponed,
		}
		return nil
	})
	return out, err
}

// channelReactiveDecision settles the new bound, the effective duration and the action for one conversation:
// the pure half of `canal_reactif`. A removal clears the bound, a new or expired window is armed, an active
// one is prolonged without ever being shortened, and an unchanged one keeps its stored string.
func channelReactiveDecision(stored string, remove bool, requested *int, now string, tr *core.Translator) (action string, updated *string, effective *int, activeBefore bool, err error) {
	activeBefore, err = core.IsReactive(stored, now)
	if err != nil {
		return "", nil, nil, false, err
	}
	effective = requested
	if remove {
		effective = nil
	} else if effective == nil {
		defaultMinutes := core.ReactiveDefaultMinutes
		effective = &defaultMinutes
	}
	if effective != nil {
		end, err := core.ReactiveEnd(stored, now, *effective, tr)
		if err != nil {
			return "", nil, effective, activeBefore, err
		}
		updated = &end
	}
	switch {
	case remove:
		action = "retire"
		updated = nil
	case !activeBefore:
		action = "active"
	case updated != nil && *updated == stored:
		action = "inchange"
	default:
		action = "prolonge"
	}
	return action, updated, effective, activeBefore, nil
}

// isReactiveType reports whether a conversation type may enter reactive mode.
func isReactiveType(channelType string) bool {
	for _, allowed := range ChannelReactiveTypes {
		if allowed == channelType {
			return true
		}
	}
	return false
}

// channelRemainingMinutes is the whole minutes left in an active window, 0 when it is not active.
func channelRemainingMinutes(bound string, active bool, now string) (int, error) {
	if !active {
		return 0, nil
	}
	until, err := core.ParseUTC(bound)
	if err != nil {
		return 0, err
	}
	current, err := core.ParseUTC(now)
	if err != nil {
		return 0, err
	}
	return int(until.Sub(current).Seconds() / 60), nil
}

// channelOnConn resolves a conversation reference the way `trouver_canal` does: an id when the reference is
// one, else an external reference, else an exact title; the first non-empty external-reference match wins,
// and a doubt is refused with the ids. The row is read on the open transaction.
func channelOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	r := strings.TrimSpace(ref)
	if isDigits(r) {
		row, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", parseInt(r))
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM canal WHERE ref_externe=? LIMIT 1000", r)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		rows, err = rowMap(ctx, c, "SELECT * FROM canal WHERE titre=? LIMIT 1000", r) //nolint:misspell // stored column name, shared with Python
		if err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrChannelNotFound, r)
	}
	if len(rows) > 1 {
		ids := make([]int64, len(rows))
		for i, row := range rows {
			ids[i] = mustInt(row, "id")
		}
		return nil, &ChannelAmbiguousError{IDs: ids}
	}
	return rows[0], nil
}

// parseInt parses an all-digit reference, already checked by isDigits.
func parseInt(text string) int64 {
	value, _ := strconv.ParseInt(text, 10, 64)
	return value
}
