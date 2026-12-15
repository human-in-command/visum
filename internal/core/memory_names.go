// Dictated names (ported from `assistant/noyau/noms.py`): added or not, a person search has to
// find the same person from a dictated spelling (« René », « Renée »). Pure:
// lists and strings in, strings and scores out, no database, no clock. The resolution decision of
// `services_memoire.decider_resolution` and the one-line preview of `services_memoire.apercu`
// live here too, beside the proximity they judge.

package core

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// nameParticles are the words a name search drops before comparing (« de », « van »…).
var nameParticles = map[string]bool{
	"de": true, "du": true, "des": true, "la": true, "le": true, "van": true, "von": true, "d": true,
}

// foldedLetters maps a precomposed letter to the ASCII letters its compatibility decomposition
// gives, the way `unicodedata.normalize("NFKD", ...)` unfolds them for the Latin scripts
// names use. A letter with no decomposition (œ, æ, ß, ł…) is not here: it falls to a space,
// as in Python.
var foldedLetters = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ǎ': "a", 'ȁ': "a", 'ȃ': "a", 'ạ': "a", 'ả': "a", 'ấ': "a", 'ầ': "a", 'ẩ': "a", 'ẫ': "a",
	'ậ': "a", 'ắ': "a", 'ằ': "a", 'ẳ': "a", 'ẵ': "a", 'ặ': "a",
	'ç': "c", 'ć': "c", 'ĉ': "c", 'ċ': "c", 'č': "c",
	'ď': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ĕ': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ȅ': "e", 'ȇ': "e", 'ẹ': "e", 'ẻ': "e", 'ẽ': "e", 'ế': "e", 'ề': "e", 'ể': "e", 'ễ': "e", 'ệ': "e",
	'ĝ': "g", 'ğ': "g", 'ġ': "g", 'ģ': "g",
	'ĥ': "h",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ĩ': "i", 'ī': "i", 'ĭ': "i", 'į': "i", 'ỉ': "i", 'ị': "i",
	'ĵ': "j",
	'ķ': "k",
	'ĺ': "l", 'ļ': "l", 'ľ': "l",
	'ñ': "n", 'ń': "n", 'ņ': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ō': "o", 'ŏ': "o", 'ő': "o", 'ơ': "o",
	'ȍ': "o", 'ȏ': "o", 'ọ': "o", 'ỏ': "o", 'ố': "o", 'ồ': "o", 'ổ': "o", 'ỗ': "o", 'ộ': "o",
	'ớ': "o", 'ờ': "o", 'ở': "o", 'ỡ': "o", 'ợ': "o",
	'ŕ': "r", 'ŗ': "r", 'ř': "r",
	'ś': "s", 'ŝ': "s", 'ş': "s", 'š': "s", 'ș': "s",
	'ţ': "t", 'ť': "t", 'ț': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ũ': "u", 'ū': "u", 'ŭ': "u", 'ů': "u", 'ű': "u",
	'ų': "u", 'ư': "u", 'ụ': "u", 'ủ': "u", 'ứ': "u", 'ừ': "u", 'ử': "u", 'ữ': "u", 'ự': "u",
	'ý': "y", 'ÿ': "y", 'ŷ': "y", 'ỳ': "y", 'ỵ': "y", 'ỷ': "y", 'ỹ': "y",
	'ź': "z", 'ż': "z", 'ž': "z",
	'ﬀ': "ff", 'ﬁ': "fi", 'ﬂ': "fl", 'ﬃ': "ffi", 'ﬄ': "ffl", 'ﬅ': "st", 'ﬆ': "st",
}

// NormalizeName is lower case, without accents, punctuation turned into spaces and the spaces
// compacted (`noms.normaliser`).
func NormalizeName(text string) string {
	var b strings.Builder
	for _, r := range text {
		lower := unicode.ToLower(r)
		if unicode.In(lower, unicode.Mn, unicode.Mc, unicode.Me) {
			continue
		}
		if folded, ok := foldedLetters[lower]; ok {
			b.WriteString(folded)
			continue
		}
		switch {
		case lower >= 'a' && lower <= 'z' || lower >= '0' && lower <= '9':
			b.WriteRune(lower)
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// SlugName is a name as a slug: the normalized form joined by hyphens (« Camille René » reads
// « camille-rene »), the shape of the card file names (`noms.slug`).
func SlugName(name string) string {
	return strings.ReplaceAll(NormalizeName(name), " ", "-")
}

// NameWords is the normalized words of a name without its particles (`noms.mots`).
func NameWords(text string) []string {
	words := []string{}
	for _, w := range strings.Fields(NormalizeName(text)) {
		if !nameParticles[w] {
			words = append(words, w)
		}
	}
	return words
}

// phoneticSteps are the coarse French sound substitutions of `noms.cle_phonetique`, in their
// order: a later step sees the output of the earlier ones.
var phoneticSteps = [][2]string{
	{"ph", "f"}, {"qu", "k"}, {"ck", "k"}, {"ch", "5"}, {"sh", "5"}, {"gn", "n"}, {"eau", "o"},
	{"au", "o"}, {"ou", "u"}, {"ai", "e"}, {"ei", "e"}, {"oi", "wa"}, {"an", "a"}, {"am", "a"},
	{"en", "a"}, {"em", "a"}, {"in", "1"}, {"im", "1"}, {"on", "o"}, {"om", "o"}, {"un", "1"},
	{"gu", "g"}, {"ge", "j"}, {"gi", "j"}, {"ce", "s"}, {"ci", "s"}, {"ca", "k"}, {"co", "k"},
	{"cu", "k"}, {"c", "k"}, {"y", "i"}, {"w", "v"}, {"z", "s"}, {"h", ""}, {"x", "ks"},
	{"b", "p"}, {"d", "t"}, {"g", "k"}, {"v", "f"},
}

// PhoneticKey is the coarse phonetic key of one normalized word (`noms.cle_phonetique`): the
// substitutions above, doubled letters collapsed, inner vowels dropped past three letters, and
// a silent final consonant removed.
func PhoneticKey(word string) string {
	m := strings.ReplaceAll(NormalizeName(word), " ", "")
	if m == "" {
		return ""
	}
	for _, step := range phoneticSteps {
		m = strings.ReplaceAll(m, step[0], step[1])
	}
	runes := []rune(m)
	collapsed := runes[:0]
	for i, r := range runes {
		if i == 0 || r != runes[i-1] {
			collapsed = append(collapsed, r)
		}
	}
	runes = collapsed
	var key []rune
	if len(runes) > 3 {
		key = append(key, runes[0])
		for _, r := range runes[1:] {
			if !strings.ContainsRune("eaiou", r) {
				key = append(key, r)
			}
		}
	} else {
		key = runes
	}
	if n := len(key); n > 0 && strings.ContainsRune("sptk", key[n-1]) {
		if trimmed := key[:n-1]; len(trimmed) > 0 {
			key = trimmed
		}
	}
	return string(key)
}

// NameProximity scores two names from 0 to 1 (`noms.proximite`): 1 when they are identical
// once normalized, then word by word — an exact word, a prefix of the other, equal phonetic
// keys of at least two letters, or a close spelling — averaged over the query words.
func NameProximity(query, candidate string) float64 {
	q, c := NormalizeName(query), NormalizeName(candidate)
	if q == "" || c == "" {
		return 0
	}
	if q == c {
		return 1
	}
	mq, mc := NameWords(query), NameWords(candidate)
	if len(mq) == 0 || len(mc) == 0 {
		return 0
	}
	points := 0.0
	for _, w := range mq {
		best := 0.0
		wKey := PhoneticKey(w)
		for _, v := range mc {
			switch {
			case w == v:
				best = 1
			case strings.HasPrefix(v, w) || strings.HasPrefix(w, v):
				best = math.Max(best, 0.85)
			case len([]rune(wKey)) >= 2 && wKey == PhoneticKey(v):
				best = math.Max(best, 0.8)
			default:
				best = math.Max(best, relativeNameDistance(w, v))
			}
			if best == 1 {
				break
			}
		}
		points += best
	}
	return math.RoundToEven(points/float64(len(mq))*1000) / 1000
}

// relativeNameDistance is 1 - Levenshtein/length, kept only past clear typos
// (`noms._distance_relative`).
func relativeNameDistance(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	if absInt(len(ar)-len(br)) > 2 || minInt(len(ar), len(br)) < 4 {
		return 0
	}
	prev := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range ar {
		cur := []int{i + 1}
		for j, cb := range br {
			cost := 1
			if ca == cb {
				cost = 0
			}
			cur = append(cur, min3(prev[j+1]+1, cur[j]+1, prev[j]+cost))
		}
		prev = cur
	}
	longer := maxInt(len(ar), len(br))
	s := 1 - float64(prev[len(br)])/float64(longer)
	if s >= 0.7 {
		return s
	}
	return 0
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min3(a, b, c int) int { return minInt(minInt(a, b), c) }

// PersonNameRef is one carrier of a name, as the homonym search reads it: an id and the name
// it carries.
type PersonNameRef struct {
	ID   int64
	Name string
}

// HomonymIDs answers the ids of the carriers of exactly this name (normalized), except
// exceptID — 0 excludes nobody (`noms.homonymes`). Sorted, each id once; an empty normalized
// name has no homonym.
func HomonymIDs(name string, carriers []PersonNameRef, exceptID int64) []int64 {
	n := NormalizeName(name)
	if n == "" {
		return []int64{}
	}
	seen := map[int64]bool{}
	ids := []int64{}
	for _, carrier := range carriers {
		if carrier.ID != exceptID && NormalizeName(carrier.Name) == n && !seen[carrier.ID] {
			seen[carrier.ID] = true
			ids = append(ids, carrier.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// ResolutionVerdict is the decision of DecideResolution.
type ResolutionVerdict string

const (
	// ResolutionUnique: exactly one candidate reaches the threshold.
	ResolutionUnique ResolutionVerdict = "unique"
	// ResolutionAmbiguous: several candidates reach it, best score first.
	ResolutionAmbiguous ResolutionVerdict = "ambiguous"
	// ResolutionNone: no candidate reaches it.
	ResolutionNone ResolutionVerdict = "none"
)

// ScoredEntity is one candidate of a fuzzy resolution: its id and its score.
type ScoredEntity struct {
	ID    int64
	Score float64
}

// DecideResolution judges a fuzzy reference (`services_memoire.decider_resolution`): the
// candidates at or past threshold, best score first then id; one is unique, several are
// ambiguous, none is none.
func DecideResolution(scores []ScoredEntity, threshold float64) (ResolutionVerdict, []int64) {
	good := []ScoredEntity{}
	for _, s := range scores {
		if s.Score >= threshold {
			good = append(good, s)
		}
	}
	sort.Slice(good, func(i, j int) bool {
		if good[i].Score != good[j].Score {
			return good[i].Score > good[j].Score
		}
		return good[i].ID < good[j].ID
	})
	switch len(good) {
	case 0:
		return ResolutionNone, []int64{}
	case 1:
		return ResolutionUnique, []int64{good[0].ID}
	default:
		ids := make([]int64, len(good))
		for i, s := range good {
			ids[i] = s.ID
		}
		return ResolutionAmbiguous, ids
	}
}

var whitespaceRunes = regexp.MustCompile(`\s+`)

// PreviewText is the flat one-line preview of a text (`services_memoire.apercu`): whitespace
// collapsed, then cut at limit runes with an ellipsis when it is longer.
func PreviewText(text string, limit int) string {
	t := strings.TrimSpace(whitespaceRunes.ReplaceAllString(text, " "))
	runes := []rune(t)
	if len(runes) <= limit {
		return t
	}
	cut := limit - 1
	if cut < 0 {
		cut = 0
	}
	return strings.TrimRight(string(runes[:cut]), " ") + "…"
}
