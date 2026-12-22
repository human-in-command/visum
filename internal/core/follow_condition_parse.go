// Reading a follow-up rule written as JSON (visum#805): the shape refusals (unknown or duplicated key,
// unknown fact, wrong JSON type) are decided here, before any reference is resolved. Names of people,
// conversations and the like are resolved by the caller, through a function it hands in: no database
// here.

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
)

// FollowRuleRef is a reference to a row as written: a name, or an id when ID is not zero.
type FollowRuleRef struct {
	Name string
	ID   int64
}

// FollowRuleResolver turns the reference of a row-id fact into its id. It refuses an unknown or ambiguous
// name with its own error.
type FollowRuleResolver func(fact FollowFact, ref FollowRuleRef) (int64, error)

// followPublicSpellings are the public English spellings of the values stored in another one.
var followPublicSpellings = map[FollowFact]map[string]string{
	FactNature: {"human": "humain", "list": "liste"}, //nolint:misspell // stored natures shared with Python
	FactChannelType: {
		"one_on_one_chat": "chat_1a1", "group_chat": "chat_groupe", "team_channel": "canal_equipe", //nolint:misspell // stored types
	},
}

// followRuleExample is the rule a refusal of unreadable JSON shows.
const followRuleExample = `{"when":{"domain":"shop.example"},"level":"mute"}`

// followRuleError is a usage refusal of a rule, worded by the catalogue.
func followRuleError(tr *Translator, key string, params ...Param) error {
	return &AppError{Reason: tr.T("msg.follow_rule."+key, params...)}
}

// followJSON is a JSON value that keeps the order and the repetitions of object keys.
type followJSON struct {
	object  []followMember
	list    []followJSON
	scalar  any // string, json.Number, bool or nil
	isMap   bool
	isArray bool
}

type followMember struct {
	key   string
	value followJSON
}

// followMaxDepth bounds the nesting: rule, unless list, condition, value list.
const followMaxDepth = 6

func readFollowJSON(dec *json.Decoder, depth int) (followJSON, error) {
	token, err := dec.Token()
	if err != nil {
		return followJSON{}, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return followJSON{scalar: token}, nil
	}
	if depth >= followMaxDepth {
		return followJSON{}, errors.New("nested too deep")
	}
	out := followJSON{isMap: delim == '{', isArray: delim == '['}
	for dec.More() {
		member := followMember{}
		if out.isMap {
			key, err := dec.Token()
			if err != nil {
				return followJSON{}, err
			}
			member.key, _ = key.(string)
		}
		if member.value, err = readFollowJSON(dec, depth+1); err != nil {
			return followJSON{}, err
		}
		if out.isMap {
			out.object = append(out.object, member)
		} else {
			out.list = append(out.list, member.value)
		}
	}
	_, err = dec.Token()
	return out, err
}

// ParseFollowRule reads a rule written as JSON (`{"when":{…},"unless":[{…}],"level":"…","priority":N}`)
// and resolves its references. The result still has to pass ValidateFollowConditionRule.
func ParseFollowRule(text string, resolve FollowRuleResolver, tr *Translator) (FollowConditionRule, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	doc, err := readFollowJSON(dec, 0)
	if err == nil {
		if _, trailing := dec.Token(); !errors.Is(trailing, io.EOF) {
			err = errors.New("text after the rule")
		}
	}
	if err != nil || !doc.isMap {
		return FollowConditionRule{}, followRuleError(tr, "not_json", StringParam("example", followRuleExample))
	}
	rule := FollowConditionRule{}
	seen := map[string]bool{}
	for _, member := range doc.object {
		if seen[member.key] {
			return FollowConditionRule{}, followRuleError(tr, "duplicate_key", StringParam("key", member.key))
		}
		seen[member.key] = true
		if err := readFollowRuleKey(&rule, member, resolve, tr); err != nil {
			return FollowConditionRule{}, err
		}
	}
	return rule, nil
}

func readFollowRuleKey(rule *FollowConditionRule, member followMember, resolve FollowRuleResolver, tr *Translator) error {
	var err error
	switch member.key {
	case "when":
		rule.When, err = readFollowCondition("when", member.value, resolve, tr)
	case "unless":
		if !member.value.isArray {
			return followRuleError(tr, "bad_shape", StringParam("key", member.key))
		}
		for _, item := range member.value.list {
			clause, err := readFollowCondition("unless", item, resolve, tr)
			if err != nil {
				return err
			}
			rule.Unless = append(rule.Unless, clause)
		}
	case "level":
		level, ok := member.value.scalar.(string)
		if !ok {
			return followRuleError(tr, "bad_shape", StringParam("key", member.key))
		}
		rule.Level = level
	case "priority":
		number, ok := member.value.scalar.(json.Number)
		priority, convErr := number.Int64()
		if !ok || convErr != nil {
			return followRuleError(tr, "bad_shape", StringParam("key", member.key))
		}
		rule.Priority = &priority
	default:
		return followRuleError(tr, "unknown_key", StringParam("key", member.key))
	}
	return err
}

func readFollowCondition(key string, doc followJSON, resolve FollowRuleResolver, tr *Translator) (FollowCondition, error) {
	if !doc.isMap {
		return nil, followRuleError(tr, "bad_shape", StringParam("key", key))
	}
	condition := FollowCondition{}
	for _, member := range doc.object {
		fact := FollowFact(member.key)
		spec, _, ok := followSpecOf(fact)
		if !ok {
			return nil, followRuleError(tr, "unknown_fact", StringParam("fact", member.key))
		}
		if _, twice := condition[fact]; twice {
			return nil, followRuleError(tr, "duplicate_key", StringParam("key", member.key))
		}
		items := []followJSON{member.value}
		if member.value.isArray {
			items = member.value.list
		}
		values := []FollowValue{}
		for _, item := range items {
			value, err := readFollowValue(spec, item, resolve, tr)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		condition[fact] = values
	}
	return condition, nil
}

func readFollowValue(spec followFactSpec, item followJSON, resolve FollowRuleResolver, tr *Translator) (FollowValue, error) {
	wrong := func(key string) (FollowValue, error) {
		return FollowValue{}, followRuleError(tr, key, StringParam("fact", string(spec.fact)))
	}
	text, isText := item.scalar.(string)
	text = strings.TrimSpace(text)
	switch spec.kind {
	case FollowTypeBool:
		b, ok := item.scalar.(bool)
		if !ok {
			return wrong("not_bool")
		}
		return FollowBool(b), nil
	case FollowTypeID:
		ref := FollowRuleRef{Name: text}
		if number, ok := item.scalar.(json.Number); ok {
			id, err := number.Int64()
			if err != nil || id <= 0 || id > math.MaxInt32 {
				return wrong("bad_ref")
			}
			ref = FollowRuleRef{ID: id}
		} else if !isText || text == "" {
			return wrong("bad_ref")
		}
		id, err := resolve(spec.fact, ref)
		return FollowID(id), err
	case FollowTypeEnum, FollowTypeDomain, FollowTypeTeam, FollowTypeListID:
		if !isText {
			return wrong("not_text")
		}
	}
	if stored, ok := followPublicSpellings[spec.fact][text]; ok {
		text = stored
	}
	if spec.kind == FollowTypeDomain {
		text = normalizeFollowDomain(text)
	}
	if spec.kind == FollowTypeListID {
		text = normalizeFollowListID(text)
	}
	return FollowText(text), nil
}
