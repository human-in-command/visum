// What is new since the last welcomed version (ported from `assistant/noyau/nouveautes.py`,
// visum#57), pure: normalized version tags and comparable version keys, the selection of pull
// request titles (`feat`, `fix`, `perf`, and any breaking change, breaking first, capped), and the
// `new_since` section for `welcome` and `welcome --short`. The git call stays outside, in the entry
// point that hands the titles in.

package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SeenVersionKey is the settings key of the last welcomed version (`CLE_VERSION_VUE`).
const SeenVersionKey = "version_vue" //nolint:misspell // stored settings key, shared with Python

// NewsRepoURL is the default repository the release links point at.
const NewsRepoURL = "https://github.com/human-in-command/visum"

// NewsLineLimit caps the selected titles (`LIMITE_LIGNES`).
const NewsLineLimit = 15

// KnownTitleTypes and KeptTitleTypes are the normalized pull request title types.
var (
	KnownTitleTypes = []string{"feat", "fix", "perf", "refactor", "docs", "ci", "chore", "test"}
	KeptTitleTypes  = []string{"feat", "fix", "perf"}
)

var (
	rcSuffixPattern   = regexp.MustCompile(`(?i)^-?rc\.?(\d+)$`)
	versionPattern    = regexp.MustCompile(`(?i)^v?(\d+)\.(\d+)\.(\d+)(.*)$`)
	titlePattern      = regexp.MustCompile(`^([a-z]+)(!)?:\s+(.+)$`)
	prSuffixPattern   = regexp.MustCompile(`\s+\(#\d+\)$`)
	issueParenPattern = regexp.MustCompile(`\(#\d+[^)]*\)`)
)

// NormalizeVersion strips whitespace and a leading `v` before digits; "" answers "".
func NormalizeVersion(version string) string {
	brut := strings.TrimSpace(version)
	if brut == "" {
		return ""
	}
	if (brut[0] == 'v' || brut[0] == 'V') && len(brut) > 1 && brut[1] >= '0' && brut[1] <= '9' {
		return brut[1:]
	}
	return brut
}

// VersionTag is the git/GitHub version tag (`0.4.1` -> `v0.4.1`); a PEP 440 pre-release
// (`0.22.0rc1`) becomes a SemVer tag (`v0.22.0-rc.1`). The second answer is false when empty.
func VersionTag(version string) (string, bool) {
	v := NormalizeVersion(version)
	if v == "" {
		return "", false
	}
	if m := versionPattern.FindStringSubmatch(v); m != nil {
		suffix := strings.TrimSpace(m[4])
		if rc := rcSuffixPattern.FindStringSubmatch(suffix); rc != nil {
			return fmt.Sprintf("v%s.%s.%s-rc.%s", m[1], m[2], m[3], rc[1]), true
		}
	}
	return "v" + v, true
}

// VersionKey is a comparable semver key, or false when unparseable. An RC sorts numerically,
// under the matching stable; an RC and its dotted form compare equal.
type VersionKey struct {
	Major      int
	Minor      int
	Patch      int
	Stable     bool
	SuffixRank int // 0: no suffix key (stable), 1: other suffix, 2: RC number
	RC         int
	Suffix     string
}

// Compare orders two keys: major, minor, patch, then a suffixed version before its stable, then
// the suffix key (none, then other suffixes by text, then RC numbers).
func (k VersionKey) Compare(other VersionKey) int {
	if k.Major != other.Major {
		return compareInts(k.Major, other.Major)
	}
	if k.Minor != other.Minor {
		return compareInts(k.Minor, other.Minor)
	}
	if k.Patch != other.Patch {
		return compareInts(k.Patch, other.Patch)
	}
	if k.Stable != other.Stable {
		if k.Stable {
			return 1
		}
		return -1
	}
	if k.SuffixRank != other.SuffixRank {
		return compareInts(k.SuffixRank, other.SuffixRank)
	}
	switch k.SuffixRank {
	case 2:
		return compareInts(k.RC, other.RC)
	case 1:
		return strings.Compare(k.Suffix, other.Suffix)
	default:
		return 0
	}
}

func compareInts(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// VersionKeyOf reads a comparable semver key, or false when unparseable.
func VersionKeyOf(version string) (VersionKey, bool) {
	v := NormalizeVersion(version)
	if v == "" {
		return VersionKey{}, false
	}
	m := versionPattern.FindStringSubmatch(v)
	if m == nil {
		return VersionKey{}, false
	}
	key := VersionKey{Major: atoiDigits(m[1]), Minor: atoiDigits(m[2]), Patch: atoiDigits(m[3])}
	suffix := strings.TrimSpace(m[4])
	if suffix == "" {
		key.Stable = true
		return key, true
	}
	if rc := rcSuffixPattern.FindStringSubmatch(suffix); rc != nil {
		key.SuffixRank = 2
		key.RC = atoiDigits(rc[1])
		return key, true
	}
	key.SuffixRank = 1
	key.Suffix = strings.ToLower(suffix)
	return key, true
}

// atoiDigits reads a whole number a regex has already shaped (0 on overflow).
func atoiDigits(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// IsNewerVersion reports whether both versions parse and installed is strictly newer than seen.
func IsNewerVersion(installed, seen string) bool {
	a, okA := VersionKeyOf(installed)
	b, okB := VersionKeyOf(seen)
	return okA && okB && a.Compare(b) > 0
}

// NewsLinks are the compare and release notes URLs between two versions.
type NewsLinks struct {
	Compare string
	Release string
}

// NewsLinksOf builds the compare URL (`vA...vB`) and release notes URL for seen -> installed.
func NewsLinksOf(seen, installed, repoURL string) NewsLinks {
	tagA, _ := VersionTag(seen)
	tagB, _ := VersionTag(installed)
	base := strings.TrimRight(repoURLOr(repoURL), "/")
	return NewsLinks{
		Compare: fmt.Sprintf("%s/compare/%s...%s", base, tagA, tagB),
		Release: fmt.Sprintf("%s/releases/tag/%s", base, tagB),
	}
}

// repoURLOr is the repository URL, or the default when empty.
func repoURLOr(repoURL string) string {
	if repoURL == "" {
		return NewsRepoURL
	}
	return repoURL
}

// CleanTitle drops the trailing ` (#PR)` when the title already carries an issue in parentheses.
func CleanTitle(title string) string {
	brut := strings.TrimSpace(title)
	if m := prSuffixPattern.FindStringIndex(brut); m != nil && issueParenPattern.MatchString(brut[:m[0]]) {
		return strings.TrimRight(brut[:m[0]], " \t")
	}
	return brut
}

// TitleInfo is a kept pull request title: its type, whether it breaks, and its cleaned line.
type TitleInfo struct {
	Type     string
	Breaking bool
	Line     string
}

// AnalyzeTitle keeps a normalized title if it is breaking or of a kept type.
func AnalyzeTitle(title string) (TitleInfo, bool) {
	brut := CleanTitle(title)
	if brut == "" {
		return TitleInfo{}, false
	}
	m := titlePattern.FindStringSubmatch(brut)
	if m == nil {
		return TitleInfo{}, false
	}
	kind := m[1]
	if !containsString(KnownTitleTypes, kind) {
		return TitleInfo{}, false
	}
	breaking := m[2] == "!"
	if !breaking && !containsString(KeptTitleTypes, kind) {
		return TitleInfo{}, false
	}
	return TitleInfo{Type: kind, Breaking: breaking, Line: brut}, true
}

// SelectTitles filters titles, puts the breaking ones first, and caps at limit lines.
func SelectTitles(titles []string, limit int) ([]string, int) {
	breaking := []string{}
	other := []string{}
	for _, title := range titles {
		info, ok := AnalyzeTitle(title)
		if !ok {
			continue
		}
		if info.Breaking {
			breaking = append(breaking, info.Line)
		} else {
			other = append(other, info.Line)
		}
	}
	all := append(breaking, other...)
	if limit < 0 {
		limit = 0
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all, len(breaking) + len(other)
}

// NewsSection is the `new_since` block for `welcome`, or false when nothing is newer. The dict
// keeps its internal keys; the output boundary translates them.
func NewsSection(tr *Translator, seen, installed string, titles []string, hasTitles bool, repoURL string, limit int) (Value, bool) {
	if !IsNewerVersion(installed, seen) {
		return Value{}, false
	}
	vA := NormalizeVersion(seen)
	vB := NormalizeVersion(installed)
	tagA, _ := VersionTag(vA)
	var selection []string
	total := 0
	if hasTitles {
		selection, total = SelectTitles(titles, limit)
	}
	links := NewsLinksOf(vA, vB, repoURL)
	obj := NewOrderedObject(
		Field{Key: "titre", Value: StringValue(tr.T("accueil.nouveautes.titre", StringParam("precedente", tagA)))}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "depuis", Value: StringValue(vA)},                                                               //nolint:misspell // internal key, translated at the boundary
		Field{Key: "version", Value: StringValue(vB)},
		Field{Key: "comparaison", Value: StringValue(links.Compare)},     //nolint:misspell // internal key, translated at the boundary
		Field{Key: "note_de_version", Value: StringValue(links.Release)}, //nolint:misspell // internal key, translated at the boundary
	)
	if hasTitles && len(selection) > 0 {
		items := make([]Value, len(selection))
		for i, line := range selection {
			items[i] = StringValue(line)
		}
		obj.Set("changements", ListValue(items)) //nolint:misspell // internal key, translated at the boundary
		obj.Set("total", IntValue(int64(total)))
		if total > len(selection) {
			obj.Set("tronque", BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	return ObjectValue(obj), true
}

// NewsShortLine is the one-line `new_since` for `welcome --short`, or false when nothing is newer.
func NewsShortLine(tr *Translator, seen, installed string, titles []string, hasTitles bool, limit int) (string, bool) {
	if !IsNewerVersion(installed, seen) {
		return "", false
	}
	tagA, _ := VersionTag(seen)
	tagB, _ := VersionTag(installed)
	total := -1
	if hasTitles {
		_, total = SelectTitles(titles, limit)
	}
	if total > 0 {
		key := "accueil.nouveautes.court"
		if total == 1 {
			key = "accueil.nouveautes.court_un"
		}
		return tr.M(key, StringParam("courante", tagB), StringParam("precedente", tagA), IntParam("n", int64(total))), true //nolint:misspell // message parameter names, shared with Python
	}
	return tr.M("accueil.nouveautes.court_sans_compte", StringParam("courante", tagB), StringParam("precedente", tagA)), true
}

// WelcomedVersionToRecord is the version a full `welcome` stores as the last welcomed one: the
// installed version, normalized, when it parses and differs from the stored one (a downgrade
// too, so the next call shows nothing). False when there is nothing to write, or when a development
// build would replace a published version (dev_build.go relies on it).
func WelcomedVersionToRecord(installed, seen string) (string, bool) {
	if _, ok := VersionKeyOf(installed); !ok {
		return "", false
	}
	next := NormalizeVersion(installed)
	if next == NormalizeVersion(seen) || (IsDevelopmentBuild(next) && isPublishedVersion(seen)) {
		return "", false
	}
	return next, true
}
