// Nothing is merged here: welcome only counts the undecided suggestions.
//
//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"sort"
	"strings"
)

type FusionPerson struct {
	ID      int64
	Slug    string
	Name    string
	Nature  string
	IsOwner bool
}

type FusionAlias struct {
	PersonID   int64
	Normalized string
}

type FusionIdentity struct {
	PersonID int64
	Type     string
	Value    string
}

type FusionMember struct {
	Mail string
	Ref  string
}

type FusionCandidate struct {
	A          FusionPerson
	B          FusionPerson
	Reasons    []string
	SameNature bool
}

var FusionSuggestionCodes = []string{"nom_identique", "alias_partage", "identite_partagee", "membre_commun"} //nolint:misspell // stored reason codes, shared with Python

// Two different natures never suggest a merge.
func FusionSuggestionReasons(candidate FusionCandidate) []string {
	if !candidate.SameNature {
		return []string{}
	}
	out := []string{}
	for _, code := range FusionSuggestionCodes {
		for _, reason := range candidate.Reasons {
			if strings.SplitN(reason, ":", 2)[0] == code {
				out = append(out, code)
				break
			}
		}
	}
	return out
}

func FusionFinalPerson(id int64, fusions map[int64]int64) int64 {
	seen := map[int64]bool{}
	current := id
	for {
		next, ok := fusions[current]
		if !ok || seen[current] {
			return current
		}
		seen[current] = true
		current = next
	}
}

func FusionFinalPairs(pairs [][2]int64, fusions map[int64]int64) [][2]int64 {
	seen := map[[2]int64]bool{}
	out := [][2]int64{}
	for _, pair := range pairs {
		a := FusionFinalPerson(pair[0], fusions)
		b := FusionFinalPerson(pair[1], fusions)
		if a == b {
			continue
		}
		key := [2]int64{min(a, b), max(a, b)}
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

func FusionCommonMembers(members []FusionMember, identities []FusionIdentity) [][2]int64 {
	bearers := map[[2]string]map[int64]bool{}
	for _, identity := range identities {
		key := [2]string{identity.Type, strings.ToLower(strings.TrimSpace(identity.Value))}
		if bearers[key] == nil {
			bearers[key] = map[int64]bool{}
		}
		bearers[key][identity.PersonID] = true
	}
	pairs := map[[2]int64]bool{}
	for _, member := range members {
		addresses := bearers[[2]string{"mail", strings.ToLower(strings.TrimSpace(member.Mail))}]
		accounts := bearers[[2]string{"compte_id", strings.ToLower(strings.TrimSpace(member.Ref))}]
		for a := range addresses {
			for b := range accounts {
				if a == b {
					continue
				}
				pairs[[2]int64{min(a, b), max(a, b)}] = true
			}
		}
	}
	out := make([][2]int64, 0, len(pairs))
	for pair := range pairs {
		out = append(out, pair)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}

type fusionCollector struct {
	byID      map[int64]FusionPerson
	dismissed map[[2]int64]bool
	reasons   map[[2]int64][]string
}

func newFusionCollector(people []FusionPerson, distincts [][2]int64) *fusionCollector {
	byID := map[int64]FusionPerson{}
	for _, person := range people {
		if !person.IsOwner {
			byID[person.ID] = person
		}
	}
	dismissed := map[[2]int64]bool{}
	for _, pair := range distincts {
		dismissed[[2]int64{min(pair[0], pair[1]), max(pair[0], pair[1])}] = true
	}
	return &fusionCollector{
		byID:      byID,
		dismissed: dismissed,
		reasons:   map[[2]int64][]string{},
	}
}

func (c *fusionCollector) note(i, j int64, reason string) {
	if i == j {
		return
	}
	if _, ok := c.byID[i]; !ok {
		return
	}
	if _, ok := c.byID[j]; !ok {
		return
	}
	key := [2]int64{min(i, j), max(i, j)}
	if c.dismissed[key] {
		return
	}
	if !containsString(c.reasons[key], reason) {
		c.reasons[key] = append(c.reasons[key], reason)
	}
}

func (c *fusionCollector) notePair(ids []int64, label func(a, b int64) string) {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for x := 0; x < len(ids); x++ {
		for y := x + 1; y < len(ids); y++ {
			c.note(ids[x], ids[y], label(ids[x], ids[y]))
		}
	}
}

func (c *fusionCollector) noteNameAndAliasMatches(aliases []FusionAlias) {
	index := map[string]map[int64]string{}
	addIndex := func(key string, id int64, kind string) {
		if index[key] == nil {
			index[key] = map[int64]string{}
		}
		if _, seen := index[key][id]; !seen {
			index[key][id] = kind
		}
	}
	for _, person := range c.byID {
		addIndex(NormalizeName(person.Name), person.ID, "nom")
	}
	for _, alias := range aliases {
		if _, ok := c.byID[alias.PersonID]; ok {
			addIndex(alias.Normalized, alias.PersonID, "alias")
		}
	}
	for _, key := range sortedKeysOf(index) {
		idsByKind := index[key]
		if key == "" || len(idsByKind) < 2 {
			continue
		}
		ids := make([]int64, 0, len(idsByKind))
		for id := range idsByKind {
			ids = append(ids, id)
		}
		c.notePair(ids, func(a, b int64) string {
			if idsByKind[a] == "nom" && idsByKind[b] == "nom" {
				return "nom_identique: " + key
			}
			return "alias_partage: " + key
		})
	}
}

func (c *fusionCollector) noteSlugMatches() {
	tokensOf, byToken := c.indexSlugTokens()
	seenPairs := map[[2]int64]bool{}
	for _, ids := range byToken {
		if len(ids) > 40 {
			continue
		}
		c.noteSlugBucket(ids, tokensOf, seenPairs)
	}
}

func (c *fusionCollector) indexSlugTokens() (map[int64]map[string]bool, map[string][]int64) {
	tokensOf := map[int64]map[string]bool{}
	byToken := map[string][]int64{}
	for id, person := range c.byID {
		tokens := map[string]bool{}
		for _, token := range strings.Split(person.Slug, "-") {
			if token != "" {
				tokens[token] = true
			}
		}
		tokensOf[id] = tokens
		for token := range tokens {
			byToken[token] = append(byToken[token], id)
		}
	}
	return tokensOf, byToken
}

func (c *fusionCollector) noteSlugBucket(ids []int64, tokensOf map[int64]map[string]bool, seenPairs map[[2]int64]bool) {
	for _, i := range ids {
		for _, j := range ids {
			if i >= j {
				continue
			}
			key := [2]int64{i, j}
			if seenPairs[key] {
				continue
			}
			seenPairs[key] = true
			a, b := tokensOf[i], tokensOf[j]
			if sameTokenSet(a, b) || (minTokenCount(a, b) >= 2 && (tokenSubset(a, b) || tokenSubset(b, a))) {
				c.note(i, j, "slug_proche: "+c.byID[i].Slug+" / "+c.byID[j].Slug)
			}
		}
	}
}

func (c *fusionCollector) noteIdentityMatches(identities []FusionIdentity) {
	byValue := map[[2]string][]int64{}
	for _, identity := range identities {
		if _, ok := c.byID[identity.PersonID]; !ok {
			continue
		}
		key := [2]string{identity.Type, strings.ToLower(identity.Value)}
		if !containsInt64(byValue[key], identity.PersonID) {
			byValue[key] = append(byValue[key], identity.PersonID)
		}
	}
	for _, key := range sortedPairKeysOf(byValue) {
		c.notePair(byValue[key], func(a, b int64) string {
			return "identite_partagee: " + key[0] + " " + key[1]
		})
	}
}

func (c *fusionCollector) build() []FusionCandidate {
	out := make([]FusionCandidate, 0, len(c.reasons))
	for key, pairReasons := range c.reasons {
		a, b := c.byID[key[0]], c.byID[key[1]]
		out = append(out, FusionCandidate{
			A: a, B: b, Reasons: pairReasons, SameNature: a.Nature == b.Nature,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Reasons) != len(out[j].Reasons) {
			return len(out[i].Reasons) > len(out[j].Reasons)
		}
		if out[i].A.ID != out[j].A.ID {
			return out[i].A.ID < out[j].A.ID
		}
		return out[i].B.ID < out[j].B.ID
	})
	return out
}

func FusionCandidates(people []FusionPerson, aliases []FusionAlias, identities []FusionIdentity,
	distincts, commons [][2]int64) []FusionCandidate {
	collector := newFusionCollector(people, distincts)
	collector.noteNameAndAliasMatches(aliases)
	collector.noteSlugMatches()
	collector.noteIdentityMatches(identities)
	for _, pair := range commons {
		collector.note(pair[0], pair[1], "membre_commun")
	}
	return collector.build()
}

func sameTokenSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for token := range a {
		if !b[token] {
			return false
		}
	}
	return true
}

func minTokenCount(a, b map[string]bool) int {
	if len(a) < len(b) {
		return len(a)
	}
	return len(b)
}

func tokenSubset(a, b map[string]bool) bool {
	for token := range a {
		if !b[token] {
			return false
		}
	}
	return true
}

func sortedKeysOf(index map[string]map[int64]string) []string {
	keys := make([]string, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedPairKeysOf(index map[[2]string][]int64) [][2]string {
	keys := make([][2]string, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	return keys
}
