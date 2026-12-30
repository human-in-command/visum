// Strictly read-only: a candidate list merges nothing. The key order of a stored merge record is part
// of the answer.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var ErrMergeIDNotNumeric = errors.New("numeric merge id expected")

var ErrMergeNotFound = errors.New("merge not found")

type MergePreviewResult struct {
	FusionID   int64
	At         *string
	By         string
	DryRun     bool
	Garde      *MergeBrief
	Absorbe    *MergeBrief
	AliasAdded []string
	Actions    core.OrderedObject
	Before     core.Value
	After      core.Value
}

func (d *DB) MergePreview(ctx context.Context, ref string, withIDs bool, loc *time.Location) (MergePreviewResult, error) {
	ident := strings.TrimSpace(ref)
	if !isDigits(ident) {
		return MergePreviewResult{}, ErrMergeIDNotNumeric
	}
	var out MergePreviewResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		mergeID, convErr := strconv.ParseInt(ident, 10, 64)
		if convErr != nil {
			return convErr
		}
		row, err := oneRow(ctx, c, "SELECT * FROM fusion_personne WHERE id=?", mergeID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: %s", ErrMergeNotFound, ident)
		}
		stored, err := decodeOrderedJSON(rowString(row, "deplacements"))
		if err != nil {
			return fmt.Errorf("read the stored merge %s: %w", ident, err)
		}
		out.FusionID = mustInt(row, "id")
		out.At = localPtr(rowString(row, "cree_le"), loc)
		by, _ := mapText(row, "par")
		out.By = by
		out.DryRun = mustInt(row, "a_sec") != 0
		briefs, err := mergePreviewBriefs(ctx, c, row)
		if err != nil {
			return err
		}
		if brief, ok := briefs[mustInt(row, "garde_id")]; ok {
			found := brief
			out.Garde = &found
		}
		if brief, ok := briefs[mustInt(row, "absorbe_id")]; ok {
			found := brief
			out.Absorbe = &found
		}
		out.Actions = mergePreviewActions(stored, withIDs)
		out.AliasAdded = mergePreviewAliases(stored)
		out.Before = mergePreviewSection(stored, "comptes_avant")
		out.After = mergePreviewSection(stored, "comptes_apres")
		return nil
	})
	return out, err
}

func mergePreviewBriefs(ctx context.Context, c *sql.Conn, row map[string]any) (map[int64]MergeBrief, error) {
	people, err := rowMap(ctx, c, "SELECT * FROM personne WHERE id IN (?,?)",
		mustInt(row, "garde_id"), mustInt(row, "absorbe_id"))
	if err != nil {
		return nil, err
	}
	briefs := map[int64]MergeBrief{}
	for _, person := range people {
		briefs[mustInt(person, "id")] = fusionBriefOf(person)
	}
	return briefs, nil
}

func mergePreviewActions(stored core.OrderedObject, withIDs bool) core.OrderedObject {
	actions := core.NewOrderedObject()
	if actionsValue, ok := stored.Get("actions"); ok && actionsValue.Kind == core.ValueObject {
		for _, field := range actionsValue.Object.Fields() {
			actions.Set(field.Key, mergePreviewGroup(field.Value, withIDs))
		}
	}
	return actions
}

func mergePreviewGroup(value core.Value, withIDs bool) core.Value {
	if value.Kind != core.ValueObject {
		return core.ObjectValue(core.NewOrderedObject())
	}
	inner := core.NewOrderedObject()
	for _, action := range value.Object.Fields() {
		inner.Set(action.Key, mergePreviewActionValue(action, withIDs))
	}
	return core.ObjectValue(inner)
}

func mergePreviewActionValue(action core.Field, withIDs bool) core.Value {
	value := action.Value
	if action.Key == "reporter" && !withIDs && value.Kind == core.ValueList {
		value = core.IntValue(int64(len(value.List)))
	}
	return value
}

func mergePreviewAliases(stored core.OrderedObject) []string {
	var aliases []string
	if list, ok := stored.Get("alias_ajoutes"); ok && list.Kind == core.ValueList {
		for _, alias := range list.List {
			if alias.Kind != core.ValueObject {
				continue
			}
			if text, ok := alias.Object.Get("alias"); ok && text.Kind == core.ValueString {
				aliases = append(aliases, text.Text)
			}
		}
	}
	return aliases
}

func mergePreviewSection(stored core.OrderedObject, key string) core.Value {
	if value, ok := stored.Get(key); ok {
		return value
	}
	return core.NullValue()
}

// Keeps the object key order (a Go map would lose it): the record's byte order is part of the answer.
func decodeOrderedJSON(data string) (core.OrderedObject, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(data)))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil {
		return core.OrderedObject{}, err
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '{' {
		return core.OrderedObject{}, fmt.Errorf("the stored merge is not an object")
	}
	obj := core.NewOrderedObject()
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return core.OrderedObject{}, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return core.OrderedObject{}, fmt.Errorf("the stored merge has a non-string key")
		}
		value, err := decodeOrderedValue(dec)
		if err != nil {
			return core.OrderedObject{}, err
		}
		obj.Set(key, value)
	}
	if _, err := dec.Token(); err != nil {
		return core.OrderedObject{}, err
	}
	return obj, nil
}

func decodeOrderedValue(dec *json.Decoder) (core.Value, error) {
	token, err := dec.Token()
	if err != nil {
		return core.Value{}, err
	}
	switch typed := token.(type) {
	case json.Delim:
		switch typed {
		case '{':
			return decodeOrderedObject(dec)
		case '[':
			return decodeOrderedList(dec)
		default:
			return core.Value{}, fmt.Errorf("unexpected delimiter %v", typed)
		}
	case string:
		return core.StringValue(typed), nil
	case bool:
		return core.BoolValue(typed), nil
	case json.Number:
		return decodeOrderedNumber(typed)
	case nil:
		return core.NullValue(), nil
	default:
		return core.Value{}, fmt.Errorf("unexpected token %v", token)
	}
}

func decodeOrderedObject(dec *json.Decoder) (core.Value, error) {
	obj := core.NewOrderedObject()
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return core.Value{}, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return core.Value{}, fmt.Errorf("a non-string key")
		}
		value, err := decodeOrderedValue(dec)
		if err != nil {
			return core.Value{}, err
		}
		obj.Set(key, value)
	}
	if _, err := dec.Token(); err != nil {
		return core.Value{}, err
	}
	return core.ObjectValue(obj), nil
}

func decodeOrderedList(dec *json.Decoder) (core.Value, error) {
	items := []core.Value{}
	for dec.More() {
		value, err := decodeOrderedValue(dec)
		if err != nil {
			return core.Value{}, err
		}
		items = append(items, value)
	}
	if _, err := dec.Token(); err != nil {
		return core.Value{}, err
	}
	return core.ListValue(items), nil
}

func decodeOrderedNumber(number json.Number) (core.Value, error) {
	if value, err := number.Int64(); err == nil {
		return core.IntValue(value), nil
	}
	value, err := number.Float64()
	if err != nil {
		return core.Value{}, err
	}
	return core.FloatValue(value), nil
}

type DuplicatesCandidate struct {
	A           MergeBrief
	B           MergeBrief
	Reasons     []string
	SameNature  bool
	MergeCmd    string
	DistinctCmd string
}

type DuplicatesResult struct {
	Total      int
	Shown      int
	Candidates []DuplicatesCandidate
	Note       string
}

func (d *DB) PersonDuplicates(ctx context.Context, limit int, tr *core.Translator) (DuplicatesResult, error) {
	var out DuplicatesResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		active, trust, err := d.duplicatesPeople(ctx, c)
		if err != nil {
			return err
		}
		aliases, err := d.duplicatesAliases(ctx, c)
		if err != nil {
			return err
		}
		identities, err := d.duplicatesIdentities(ctx, c)
		if err != nil {
			return err
		}
		members, err := duplicatesMembers(ctx, c)
		if err != nil {
			return err
		}
		dismissed, fusions, err := duplicatesDismissed(ctx, c)
		if err != nil {
			return err
		}
		candidates := core.FusionCandidates(active, aliases, identities,
			core.FusionFinalPairs(dismissed, fusions), core.FusionCommonMembers(members, identities))
		sort.SliceStable(candidates, func(i, j int) bool {
			return len(core.FusionSuggestionReasons(candidates[i])) > 0 &&
				len(core.FusionSuggestionReasons(candidates[j])) == 0
		})
		byID := map[int64]core.FusionPerson{}
		for _, person := range active {
			byID[person.ID] = person
		}
		list := make([]DuplicatesCandidate, 0, len(candidates))
		for _, candidate := range candidates {
			list = append(list, duplicatesCandidateOf(candidate, byID[candidate.A.ID], byID[candidate.B.ID], trust, tr))
		}
		if limit == 0 {
			limit = 30
		}
		out.Total = len(list)
		out.Shown = min(limit, len(list))
		out.Candidates = list[:duplicatesEndOf(limit, len(list))]
		out.Note = tr.T("msg.services_fusion.duplicates_note") //nolint:misspell // internal message key
		return nil
	})
	return out, err
}

func (d *DB) duplicatesPeople(ctx context.Context, c *sql.Conn) ([]core.FusionPerson, map[int64]*string, error) {
	people, err := rowMap(ctx, c, "SELECT p.id, p.slug, p.nom, "+d.shownColumn("p.nature", "p.id", "'humain'")+` AS nature, p.est_titulaire,
		(SELECT c.niveau FROM confiance c WHERE c.personne_id=p.id AND c.valide_au IS NULL
		 ORDER BY c.id DESC LIMIT 1) AS confiance
		FROM personne p WHERE p.archive_le IS NULL AND p.fusionnee_dans_id IS NULL`)
	if err != nil {
		return nil, nil, err
	}
	active := make([]core.FusionPerson, 0, len(people))
	trust := map[int64]*string{}
	for _, row := range people {
		id := mustInt(row, "id")
		active = append(active, core.FusionPerson{
			ID: id, Slug: rowString(row, "slug"), Name: personNameOf(row),
			Nature: rowString(row, "nature"), IsOwner: mustInt(row, "est_titulaire") != 0,
		})
		if level, ok := mapText(row, "confiance"); ok {
			trust[id] = &level
		}
	}
	return active, trust, nil
}

func (d *DB) duplicatesAliases(ctx context.Context, c *sql.Conn) ([]core.FusionAlias, error) {
	aliasRows, err := rowMap(ctx, c, "SELECT personne_id, alias_normalise FROM personne_alias WHERE "+
		d.shownElement(elementAlias, "id"))
	if err != nil {
		return nil, err
	}
	aliases := make([]core.FusionAlias, 0, len(aliasRows))
	for _, row := range aliasRows {
		aliases = append(aliases, core.FusionAlias{
			PersonID: mustInt(row, "personne_id"), Normalized: rowString(row, "alias_normalise"),
		})
	}
	return aliases, nil
}

func (d *DB) duplicatesIdentities(ctx context.Context, c *sql.Conn) ([]core.FusionIdentity, error) {
	identityRows, err := rowMap(ctx, c, "SELECT personne_id, type, valeur FROM identite WHERE valide_au IS NULL AND "+
		d.shownElement(elementIdentity, "id"))
	if err != nil {
		return nil, err
	}
	identities := []core.FusionIdentity{}
	for _, row := range identityRows {
		identities = append(identities, core.FusionIdentity{
			PersonID: mustInt(row, "personne_id"), Type: rowString(row, "type"), Value: rowString(row, "valeur"),
		})
	}
	return identities, nil
}

func duplicatesMembers(ctx context.Context, c *sql.Conn) ([]core.FusionMember, error) {
	memberRows, err := rowMap(ctx, c,
		"SELECT DISTINCT mail, ref_compte FROM canal_membre WHERE mail IS NOT NULL "+
			"AND ref_compte IS NOT NULL AND parti_le IS NULL")
	if err != nil {
		return nil, err
	}
	members := make([]core.FusionMember, 0, len(memberRows))
	for _, row := range memberRows {
		members = append(members, core.FusionMember{Mail: rowString(row, "mail"), Ref: rowString(row, "ref_compte")})
	}
	return members, nil
}

func duplicatesDismissed(ctx context.Context, c *sql.Conn) ([][2]int64, map[int64]int64, error) {
	dismissedRows, err := rowMap(ctx, c, "SELECT personne_a_id, personne_b_id FROM personne_distincte")
	if err != nil {
		return nil, nil, err
	}
	dismissed := make([][2]int64, 0, len(dismissedRows))
	for _, row := range dismissedRows {
		dismissed = append(dismissed, [2]int64{mustInt(row, "personne_a_id"), mustInt(row, "personne_b_id")})
	}
	fusionRows, err := rowMap(ctx, c,
		"SELECT id, fusionnee_dans_id AS dans FROM personne WHERE fusionnee_dans_id IS NOT NULL")
	if err != nil {
		return nil, nil, err
	}
	fusions := map[int64]int64{}
	for _, row := range fusionRows {
		fusions[mustInt(row, "id")] = mustInt(row, "dans")
	}
	return dismissed, fusions, nil
}

func duplicatesCandidateOf(candidate core.FusionCandidate, a, b core.FusionPerson,
	trust map[int64]*string, tr *core.Translator) DuplicatesCandidate {
	keep, absorbed := core.FusionOrder(
		core.FusionOrderPerson{ID: a.ID, Trust: trust[a.ID]},
		core.FusionOrderPerson{ID: b.ID, Trust: trust[b.ID]})
	return DuplicatesCandidate{
		A:          MergeBrief{ID: a.ID, Slug: a.Slug, Name: a.Name, Nature: a.Nature},
		B:          MergeBrief{ID: b.ID, Slug: b.Slug, Name: b.Name, Nature: b.Nature},
		Reasons:    candidate.Reasons,
		SameNature: candidate.SameNature,
		MergeCmd: tr.T("msg.fusion.merge_command", //nolint:misspell // internal message key
			core.IntParam("garde", keep.ID), core.IntParam("absorbe", absorbed.ID)),
		DistinctCmd: tr.T("msg.fusion.distinct_command", //nolint:misspell // internal message key
			core.IntParam("a", a.ID), core.IntParam("b", b.ID)),
	}
}

// A negative limit counts back from the end of the list.
func duplicatesEndOf(limit, total int) int {
	end := limit
	if end < 0 {
		end = max(0, total+limit)
	}
	if end > total {
		end = total
	}
	return end
}
