// Reading the styles to validate (ported from `style_a_valider` of `assistant/services_style.py`):
// `style to-validate`, one entry per contact and topic, grouped, with the text ready to put to the
// owner. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// StyleToValidateEntry is one contact/topic group of `style to-validate`.
type StyleToValidateEntry struct {
	Person *string `json:"person"`
	Topic  *string `json:"topic"`
	IDs    []int64 `json:"ids"`
	Text   string  `json:"text"`
}

// StyleToValidateResult is the answer of `style to-validate`.
type StyleToValidateResult struct {
	Count      int                    `json:"count"`
	ToValidate []StyleToValidateEntry `json:"to_validate"`
}

// styleToValidateKey is the grouping key of a proposed line: person, group, topic.
func styleToValidateKey(row map[string]any) string {
	value := func(key string) string {
		if id, ok := mapInt(row, key); ok {
			return fmt.Sprintf("%d", id)
		}
		return ""
	}
	return value("personne_id") + "/" + value("groupe_id") + "/" + value("sujet_id")
}

// styleToValidateSQL reads the proposed style rows, sealed scopes excluded (#695).
func styleToValidateSQL() string {
	return styleJoinedQuery +
		" WHERE st.statut='propose' AND st.valide_au IS NULL AND " + unsealedStyleCondition("st") + " ORDER BY st.id"
}

// StyleToValidate is `style to-validate` (style_a_valider). A nil or non-positive limit groups all.
func (d *DB) StyleToValidate(ctx context.Context, limit *int, tr *core.Translator) (StyleToValidateResult, error) {
	translator := ruleTranslator(tr)
	result := StyleToValidateResult{ToValidate: []StyleToValidateEntry{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, styleToValidateSQL())
		if err != nil {
			return err
		}
		type group struct {
			entry StyleToValidateEntry
			lines []core.StyleToValidateLine
			name  string
			topic string
		}
		order := []string{}
		groups := map[string]*group{}
		for _, row := range rows {
			noms := styleNomsOf(row, translator)
			channelScope := noms.ChannelTitle
			if channelScope == nil {
				channelScope = noms.ChannelType
			}
			if channelScope == nil {
				text := translator.T("msg.style.scope_all_channels")
				channelScope = &text
			}
			key := styleToValidateKey(row)
			entry, ok := groups[key]
			if !ok {
				name := ""
				if noms.PersonName != nil && *noms.PersonName != "" {
					name = *noms.PersonName
				} else if noms.GroupSlug != nil {
					name = *noms.GroupSlug
				} else {
					name = translator.T("msg.services_style.everyone")
				}
				topic := ""
				if noms.TopicSlug != nil {
					topic = *noms.TopicSlug
				} else {
					topic = translator.T("msg.style.scope_all_topics")
				}
				person := noms.PersonSlug
				if person == nil {
					person = noms.GroupSlug
				}
				topicField := noms.TopicSlug
				if topicField == nil {
					text := translator.T("msg.services_style.all")
					topicField = &text
				}
				entry = &group{
					entry: StyleToValidateEntry{Person: person, Topic: topicField, IDs: []int64{}},
					name:  name, topic: topic,
				}
				groups[key] = entry
				order = append(order, key)
			}
			entry.entry.IDs = append(entry.entry.IDs, mustInt(row, "id"))
			entry.lines = append(entry.lines, core.StyleToValidateLine{
				ID: mustInt(row, "id"), ChannelScope: *channelScope,
				AddressForm: rowString(row, "tutoiement"), Register: rowString(row, "registre"),
				Length: rowString(row, "longueur"), Emojis: rowString(row, "emojis"),
				Opening: textPtr(row, "ouverture"), Closing: textPtr(row, "cloture"), Notes: textPtr(row, "notes"),
				Examples: core.ParseStyleExamples(rowString(row, "exemples")), Trust: rowString(row, "confiance"),
			})
		}
		out := []StyleToValidateEntry{}
		for _, key := range order {
			entry := groups[key]
			entry.entry.Text = core.StyleValidationText(entry.name, entry.topic, entry.lines, translator)
			out = append(out, entry.entry)
		}
		if limit != nil && *limit > 0 && len(out) > *limit {
			out = out[:*limit]
		}
		result.ToValidate = out
		result.Count = len(out)
		return nil
	})
	if err != nil {
		return StyleToValidateResult{}, err
	}
	return result, nil
}
