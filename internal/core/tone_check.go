// The tone check of a draft (ported from `assistant/noyau/tone.py`, visum#20): how far the form of a draft is from
// what the owner usually writes in the same kind of conversation. It reads the form alone (lists, bold, headings,
// semicolons, exclamation marks, emoji, length), so it holds in any language; a prior per channel type stands in for a
// thin history, and the style rules the owner validated adjust it. Pure, and never a refusal: an alert is a warning.

package core

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// ToneAlertThreshold is the score from which a draft alerts, calibrated on real history (see the Python module).
	ToneAlertThreshold = 0.30

	tonePriorStrength    = 5.0  // messages the prior weighs as
	toneHabitualRate     = 0.40 // from this rate on, a feature is a habit and costs nothing
	toneMinLength        = 60.0 // floor of the reference length, so a habit of "ok" does not make a sentence long
	toneLengthStart      = 2.0  // relative length where the penalty starts
	toneLengthFull       = 5.0  // relative length where it is whole
	toneFlattenedLength  = 200  // a longer message without any line break lost its structure when it was stored
	toneRelativeLength   = "relative_length"
	toneBullets          = "bullets"
	toneColonList        = "colon_list"
	toneBold             = "bold"
	toneHeadings         = "headings"
	toneSemicolons       = "semicolons"
	toneExclamation      = "exclamation"
	toneEmoji            = "emoji"
	toneStyleEmojiNever  = "jamais"    //nolint:misspell // stored style value shared with Python
	toneStyleEmojiRare   = "rare"      //nolint:misspell // stored style value shared with Python
	toneStyleEmojiOften  = "frequent"  //nolint:misspell // stored style value shared with Python
	toneStyleShort       = "courte"    //nolint:misspell // stored style value shared with Python
	toneStyleDetailed    = "detaillee" //nolint:misspell // stored style value shared with Python
	toneStyleFamiliar    = "familier"  //nolint:misspell // stored style value shared with Python
	toneStyleFormal      = "formel"    //nolint:misspell // stored style value shared with Python
	toneShortLength      = 120.0
	toneDetailedLength   = 450.0
	toneFamiliarRateCap  = 0.05
	toneFormalEmojiCap   = 0.02
	toneFormalExclaimCap = 0.05
	toneRareEmojiCap     = 0.05
)

// toneFeatures are the features a text has or has not, in the order their contributions are summed.
var toneFeatures = []string{toneBullets, toneColonList, toneBold, toneHeadings, toneSemicolons, toneExclamation, toneEmoji}

// toneStructural are the features that need line breaks to be seen.
var toneStructural = []string{toneBullets, toneColonList, toneHeadings}

// toneWeights sum to one, so a score lies between 0 and 1.
var toneWeights = map[string]float64{
	toneBullets: 0.22, toneColonList: 0.18, toneBold: 0.15, toneHeadings: 0.12, toneRelativeLength: 0.15,
	toneSemicolons: 0.07, toneExclamation: 0.05, toneEmoji: 0.06,
}

// tonePrior is the usual rate of each feature, in the order of toneFeatures, and the usual length in characters.
type tonePrior struct {
	rates  [7]float64
	length float64
}

// tonePriors are the priors by channel type; any other type reads toneDefaultPrior.
var tonePriors = map[string]tonePrior{
	ChannelTypeChat1a1:   {[7]float64{0.03, 0.02, 0.02, 0.01, 0.03, 0.15, 0.15}, 80},
	ChannelTypeGroupChat: {[7]float64{0.05, 0.03, 0.03, 0.01, 0.03, 0.15, 0.15}, 100},
	ChannelTypeTeam:      {[7]float64{0.10, 0.08, 0.08, 0.04, 0.05, 0.15, 0.15}, 150},
	ChannelMail:          {[7]float64{0.20, 0.15, 0.10, 0.05, 0.10, 0.10, 0.03}, 350},
	ChannelNotes:         {[7]float64{0.10, 0.08, 0.05, 0.03, 0.05, 0.10, 0.10}, 100},
}

var toneDefaultPrior = tonePrior{[7]float64{0.05, 0.04, 0.04, 0.02, 0.04, 0.15, 0.12}, 120}

// The form patterns. Where Python looks around a mark, the pattern takes the neighbour in: only the presence counts.
var (
	toneURLPattern         = regexp.MustCompile(`(?i)https?://` + guardNotSpace + `+|mailto:` + guardNotSpace + `+`)
	toneEntityPattern      = regexp.MustCompile(`&[A-Za-z0-9#]+;`)
	toneBulletPattern      = regexp.MustCompile(`(?m)^[ \t]*[-*•–—][ \t]+` + guardNotSpace)
	toneNumberedPattern    = regexp.MustCompile(`(?m)^[ \t]*\p{Nd}+[.)][ \t]+` + guardNotSpace)
	toneColonListPattern   = regexp.MustCompile(`:[ \t]*\n(?:[ \t]*\n)?[ \t]*(?:[-*•–—]|\p{Nd}+[.)])[ \t]+` + guardNotSpace)
	toneStarBoldPattern    = regexp.MustCompile(`\*\*` + guardNotSpace + `(?:.*?` + guardNotSpace + `)?\*\*`)
	toneUnderscorePattern  = regexp.MustCompile(`(?:^|[^` + guardWordSet + `])__` + guardNotSpace + `(?:.*?` + guardNotSpace + `)?__(?:[^` + guardWordSet + `]|$)`)
	toneHeadingPattern     = regexp.MustCompile(`(?m)^[ \t]*#{1,6}[ \t]+` + guardNotSpace)
	toneSemicolonPattern   = regexp.MustCompile(`;(?:[^)D(/\\]|$)`)
	toneExclamationPattern = regexp.MustCompile(`!(?:[^=]|$)`)
)

// toneEmojiPoints are the emoji outside the ranges of isToneEmoji.
var toneEmojiPoints = map[rune]bool{
	0x203C: true, 0x2049: true, 0x231A: true, 0x231B: true, 0x2328: true, 0x23CF: true,
	0x2B50: true, 0x2B55: true, 0x3030: true, 0x303D: true, 0x3297: true, 0x3299: true,
}

// isToneEmoji reports whether a character is an emoji, ordinary punctuation aside.
func isToneEmoji(r rune) bool {
	return (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x1F1E6 && r <= 0x1F1FF) ||
		(r >= 0x23E9 && r <= 0x23FA) || toneEmojiPoints[r]
}

// ContainsEmoji reports whether a text holds an emoji.
func ContainsEmoji(text string) bool { return strings.IndexFunc(text, isToneEmoji) >= 0 }

// normalizeLineEnds gives a text one kind of line break and no outer blank.
func normalizeLineEnds(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.TrimFunc(text, searchSpace)
}

// ToneTraits is the form of a text: the features it has, by name, and its length in characters.
type ToneTraits struct {
	Present map[string]bool
	Length  int
}

// ExtractToneTraits reads the form of a text (`extraire_traits`). One bullet makes a list; a numbered line alone does
// not, unless a colon introduces it.
func ExtractToneTraits(text string) ToneTraits {
	norm := normalizeLineEnds(text)
	traits := ToneTraits{Present: map[string]bool{}, Length: countSearchRunes(norm)}
	if norm == "" {
		return traits
	}
	clean := toneURLPattern.ReplaceAllLiteralString(norm, "URL")
	colonList := toneColonListPattern.MatchString(clean)
	numbered := len(toneNumberedPattern.FindAllStringIndex(clean, 2))
	traits.Present[toneColonList] = colonList
	traits.Present[toneBullets] = toneBulletPattern.MatchString(clean) || numbered >= 2 || (colonList && numbered >= 1)
	traits.Present[toneBold] = toneStarBoldPattern.MatchString(clean) || toneUnderscorePattern.MatchString(clean)
	traits.Present[toneHeadings] = toneHeadingPattern.MatchString(clean)
	traits.Present[toneSemicolons] = toneSemicolonPattern.MatchString(toneEntityPattern.ReplaceAllLiteralString(clean, ""))
	traits.Present[toneExclamation] = toneExclamationPattern.MatchString(clean)
	traits.Present[toneEmoji] = ContainsEmoji(clean)
	return traits
}

// ToneStyle is a style rule of the owner as the tone check reads it. Only a validated one counts.
type ToneStyle struct {
	Validation string
	Register   string
	Length     string
	Emojis     string
}

// ToneReference is the usual form of the owner in a channel type.
type ToneReference struct {
	Rates      map[string]float64
	Length     float64
	SampleSize int
}

// medianLength is the median length of some texts.
func medianLength(traits []ToneTraits) float64 {
	lengths := []int{}
	for _, t := range traits {
		lengths = append(lengths, t.Length)
	}
	sort.Ints(lengths)
	middle := len(lengths) / 2
	if len(lengths)%2 == 1 {
		return float64(lengths[middle])
	}
	return float64(lengths[middle-1]+lengths[middle]) / 2
}

// shrink mixes an observed total over n messages with a prior worth tonePriorStrength messages. The conversions keep
// each product rounded on its own, so every processor gives the same score.
func shrink(total, prior float64, n int) float64 {
	return (total + float64(tonePriorStrength*prior)) / (float64(n) + tonePriorStrength)
}

// BuildToneReference computes the owner's usual form from past messages (`construire_reference`): a blank message
// does not count, and one whose structure was lost does not count for the features that need lines.
func BuildToneReference(history []string, channelType string, styles []ToneStyle) ToneReference {
	prior, known := tonePriors[channelType]
	if !known {
		prior = toneDefaultPrior
	}
	all, structured := []ToneTraits{}, []ToneTraits{}
	for _, text := range history {
		norm := normalizeLineEnds(text)
		if norm == "" {
			continue
		}
		traits := ExtractToneTraits(norm)
		all = append(all, traits)
		if traits.Length <= toneFlattenedLength || strings.Contains(norm, "\n") {
			structured = append(structured, traits)
		}
	}
	ref := ToneReference{Rates: map[string]float64{}, Length: prior.length, SampleSize: len(all)}
	for i, feature := range toneFeatures {
		base := all
		if containsString(toneStructural, feature) {
			base = structured
		}
		count := 0
		for _, traits := range base {
			if traits.Present[feature] {
				count++
			}
		}
		ref.Rates[feature] = shrink(float64(count), prior.rates[i], len(base))
	}
	if len(all) > 0 {
		ref.Length = shrink(float64(float64(len(all))*medianLength(all)), prior.length, len(all))
	}
	applyToneStyles(&ref, styles)
	ref.Length = math.Max(ref.Length, toneMinLength)
	return ref
}

// applyToneStyles adjusts a reference with the validated style rules. Between two rules that contradict each other,
// the stricter one wins.
func applyToneStyles(ref *ToneReference, styles []ToneStyle) {
	emojis, lengths, registers := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, style := range styles {
		if style.Validation != StyleValidationValidated {
			continue
		}
		emojis[style.Emojis], lengths[style.Length], registers[style.Register] = true, true, true
	}
	lower := func(feature string, limit float64) { ref.Rates[feature] = math.Min(ref.Rates[feature], limit) }
	switch {
	case emojis[toneStyleEmojiNever]:
		ref.Rates[toneEmoji] = 0
	case emojis[toneStyleEmojiRare]:
		lower(toneEmoji, toneRareEmojiCap)
	case emojis[toneStyleEmojiOften]:
		ref.Rates[toneEmoji] = math.Max(ref.Rates[toneEmoji], toneHabitualRate)
	}
	switch {
	case lengths[toneStyleShort]:
		ref.Length = math.Min(ref.Length, toneShortLength)
	case lengths[toneStyleDetailed]:
		ref.Length = math.Max(ref.Length, toneDetailedLength)
	}
	if registers[toneStyleFamiliar] {
		for _, feature := range []string{toneBullets, toneColonList, toneBold, toneHeadings, toneSemicolons} {
			lower(feature, toneFamiliarRateCap)
		}
	}
	if registers[toneStyleFormal] {
		lower(toneEmoji, toneFormalEmojiCap)
		lower(toneExclamation, toneFormalExclaimCap)
	}
}

// ToneContribution is what one feature adds to a score.
type ToneContribution struct {
	Feature string
	Value   float64
}

// ToneCheck is the verdict on a draft: its score, the threshold, whether it alerts, the features that weigh (the
// heaviest first) and how many messages of the owner it was compared with.
type ToneCheck struct {
	Score         float64
	Threshold     float64
	Alert         bool
	Features      []string
	Contributions []ToneContribution
	SampleSize    int
	// NoText says the draft had nothing to measure. Python then writes a score of 0.0; with a text and no feature that
	// weighs, it writes the whole number 0 (`ToneCheckValue`).
	NoText bool
}

// roundDecimals rounds the way Python's `round` does: the nearest decimal of the exact value.
func roundDecimals(value float64, decimals int) float64 {
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', decimals, 64), 64)
	if err != nil {
		rounded = value // an infinite or undefined value, which no score is
	}
	return rounded
}

// sumContributions adds the values of some contributions the way Python's `sum` does since 3.12 (Neumaier): what each
// addition loses is kept apart and added at the end. A plain sum may fall on the other side of a rounding limit.
func sumContributions(contributions []ToneContribution) float64 {
	total, lost := 0.0, 0.0
	for _, c := range contributions {
		next := total + c.Value
		if math.Abs(total) >= math.Abs(c.Value) {
			lost += (total - next) + c.Value
		} else {
			lost += (c.Value - next) + total
		}
		total = next
	}
	return total + lost
}

// EvaluateTone scores a draft against the owner's usual form (`evaluer_ton`). It never blocks anything.
func EvaluateTone(text, channelType string, history []string, styles []ToneStyle, threshold float64) ToneCheck {
	ref := BuildToneReference(history, channelType, styles)
	traits := ExtractToneTraits(text)
	check := ToneCheck{Threshold: roundDecimals(threshold, 3), Features: []string{},
		Contributions: []ToneContribution{}, SampleSize: ref.SampleSize}
	if traits.Length == 0 {
		check.NoText = true
		return check
	}
	raw := []ToneContribution{}
	for _, feature := range toneFeatures {
		if !traits.Present[feature] {
			continue
		}
		surprise := math.Max(0, 1-ref.Rates[feature]/toneHabitualRate)
		if value := toneWeights[feature] * surprise; value > 0 {
			raw = append(raw, ToneContribution{feature, value})
		}
	}
	if ratio := float64(traits.Length) / ref.Length; ratio > toneLengthStart {
		signal := math.Min(1, (ratio-toneLengthStart)/(toneLengthFull-toneLengthStart))
		raw = append(raw, ToneContribution{toneRelativeLength, toneWeights[toneRelativeLength] * signal})
	}
	check.Score = roundDecimals(math.Min(1, sumContributions(raw)), 3)
	check.Alert = check.Score >= threshold
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].Value != raw[j].Value {
			return raw[i].Value > raw[j].Value
		}
		return raw[i].Feature < raw[j].Feature
	})
	for _, c := range raw {
		if value := roundDecimals(c.Value, 3); value > 0 {
			check.Features = append(check.Features, c.Feature)
			check.Contributions = append(check.Contributions, ToneContribution{c.Feature, value})
		}
	}
	return check
}

// storedToneCheck is a tone check as stored in JSON: pointers tell a missing or null value from a zero.
type storedToneCheck struct {
	Score         *float64            `json:"score"`
	Threshold     *float64            `json:"threshold"`
	Alert         *bool               `json:"alert"`
	Features      *[]*string          `json:"features"`
	Contributions map[string]*float64 `json:"contributions"`
	SampleSize    *int                `json:"sample_size"`
}

// ParseToneCheck reads a stored tone check, false when it is missing, incomplete or corrupt: it is then computed
// again.
func ParseToneCheck(stored string) (ToneCheck, bool) {
	var s storedToneCheck
	if err := json.Unmarshal([]byte(stored), &s); err != nil {
		return ToneCheck{}, false
	}
	if s.Score == nil || s.Threshold == nil || s.Alert == nil || s.Features == nil || s.Contributions == nil || s.SampleSize == nil {
		return ToneCheck{}, false
	}
	check := ToneCheck{Score: *s.Score, Threshold: *s.Threshold, Alert: *s.Alert, Features: []string{},
		Contributions: []ToneContribution{}, SampleSize: *s.SampleSize}
	if check.Score < 0 || check.Score > 1 || check.Threshold <= 0 || check.SampleSize < 0 {
		return ToneCheck{}, false
	}
	for _, feature := range *s.Features {
		if feature == nil {
			return ToneCheck{}, false
		}
		check.Features = append(check.Features, *feature)
	}
	names := []string{}
	for name, value := range s.Contributions {
		if value == nil {
			return ToneCheck{}, false
		}
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := *s.Contributions[names[i]], *s.Contributions[names[j]]
		if a != b {
			return a > b
		}
		return names[i] < names[j]
	})
	for _, name := range names {
		check.Contributions = append(check.Contributions, ToneContribution{name, *s.Contributions[name]})
	}
	return check, true
}

// ReusableToneCheck gives back a stored tone check that still holds (`peut_reutiliser_cache`): complete, dated, and
// with neither a style rule nor a message of the owner after it ("" when there is none).
func ReusableToneCheck(stored, storedAt, lastStyleChange, lastOwnerMessage string) (ToneCheck, bool) {
	check, ok := ParseToneCheck(stored)
	at := strings.TrimFunc(storedAt, searchSpace)
	if !ok || at == "" || strings.TrimFunc(lastStyleChange, searchSpace) > at || strings.TrimFunc(lastOwnerMessage, searchSpace) > at {
		return ToneCheck{}, false
	}
	return check, true
}

// ToneWarning is the one-line warning of a draft that alerts (`avertissement`), "" otherwise.
func ToneWarning(check ToneCheck, tr *Translator) string {
	if !check.Alert {
		return ""
	}
	features := strings.Join(check.Features, ", ")
	if features == "" {
		features = "-"
	}
	return tr.T("msg.tone.alert_warning",
		StringParam("score", strconv.FormatFloat(check.Score, 'f', 2, 64)),
		StringParam("threshold", strconv.FormatFloat(check.Threshold, 'f', 2, 64)),
		StringParam("features", features))
}
