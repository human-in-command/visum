// Never a refusal: an alert is only a warning. (visum#20)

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

var toneFeatures = []string{toneBullets, toneColonList, toneBold, toneHeadings, toneSemicolons, toneExclamation, toneEmoji}

var toneStructural = []string{toneBullets, toneColonList, toneHeadings}

// toneWeights sum to one, so a score lies between 0 and 1.
var toneWeights = map[string]float64{
	toneBullets: 0.22, toneColonList: 0.18, toneBold: 0.15, toneHeadings: 0.12, toneRelativeLength: 0.15,
	toneSemicolons: 0.07, toneExclamation: 0.05, toneEmoji: 0.06,
}

// The usual length is in characters; the rates follow the order of toneFeatures.
type tonePrior struct {
	rates  [7]float64
	length float64
}

var tonePriors = map[string]tonePrior{
	ChannelTypeChat1a1:   {[7]float64{0.03, 0.02, 0.02, 0.01, 0.03, 0.15, 0.15}, 80},
	ChannelTypeGroupChat: {[7]float64{0.05, 0.03, 0.03, 0.01, 0.03, 0.15, 0.15}, 100},
	ChannelTypeTeam:      {[7]float64{0.10, 0.08, 0.08, 0.04, 0.05, 0.15, 0.15}, 150},
	ChannelMail:          {[7]float64{0.20, 0.15, 0.10, 0.05, 0.10, 0.10, 0.03}, 350},
	ChannelNotes:         {[7]float64{0.10, 0.08, 0.05, 0.03, 0.05, 0.10, 0.10}, 100},
}

var toneDefaultPrior = tonePrior{[7]float64{0.05, 0.04, 0.04, 0.02, 0.04, 0.15, 0.12}, 120}

// Python's look-around is replaced by the neighbour: only the presence of a mark counts.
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

var toneEmojiPoints = map[rune]bool{
	0x203C: true, 0x2049: true, 0x231A: true, 0x231B: true, 0x2328: true, 0x23CF: true,
	0x2B50: true, 0x2B55: true, 0x3030: true, 0x303D: true, 0x3297: true, 0x3299: true,
}

func isToneEmoji(r rune) bool {
	return (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x1F1E6 && r <= 0x1F1FF) ||
		(r >= 0x23E9 && r <= 0x23FA) || toneEmojiPoints[r]
}

func ContainsEmoji(text string) bool { return strings.IndexFunc(text, isToneEmoji) >= 0 }

func normalizeLineEnds(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.TrimFunc(text, searchSpace)
}

// Length is in characters.
type ToneTraits struct {
	Present map[string]bool
	Length  int
}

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

// Only a validated style rule counts.
type ToneStyle struct {
	Validation string
	Register   string
	Length     string
	Emojis     string
}

type ToneReference struct {
	Rates      map[string]float64
	Length     float64
	SampleSize int
}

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

// Each product is rounded on its own, so every processor gives the same score.
func shrink(total, prior float64, n int) float64 {
	return (total + float64(tonePriorStrength*prior)) / (float64(n) + tonePriorStrength)
}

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

type ToneContribution struct {
	Feature string
	Value   float64
}

type ToneCheck struct {
	Score         float64
	Threshold     float64
	Alert         bool
	Features      []string
	Contributions []ToneContribution
	SampleSize    int
	// NoText: the draft had nothing to measure, and Python writes a score of 0.0 then.
	// With a text and no weighing feature, it writes the whole number 0 instead.
	NoText bool
}

// roundDecimals rounds the way Python's `round` does: the nearest decimal of the exact value.
func roundDecimals(value float64, decimals int) float64 {
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', decimals, 64), 64)
	if err != nil {
		rounded = value
	}
	return rounded
}

// Neumaier summation as Python's sum does since 3.12: a plain sum may round across a limit.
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

// Pointers tell a missing or null value from a zero.
type storedToneCheck struct {
	Score         *float64            `json:"score"`
	Threshold     *float64            `json:"threshold"`
	Alert         *bool               `json:"alert"`
	Features      *[]*string          `json:"features"`
	Contributions map[string]*float64 `json:"contributions"`
	SampleSize    *int                `json:"sample_size"`
}

// false when it is missing, incomplete or corrupt; the check is then computed again.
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

// Empty lastStyleChange or lastOwnerMessage means there is none.
func ReusableToneCheck(stored, storedAt, lastStyleChange, lastOwnerMessage string) (ToneCheck, bool) {
	check, ok := ParseToneCheck(stored)
	at := strings.TrimFunc(storedAt, searchSpace)
	if !ok || at == "" || strings.TrimFunc(lastStyleChange, searchSpace) > at || strings.TrimFunc(lastOwnerMessage, searchSpace) > at {
		return ToneCheck{}, false
	}
	return check, true
}

// ToneWarning is "" unless the draft alerts.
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
