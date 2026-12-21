// The shared reaction normalizer: the reaction names Microsoft 365 used to know, their emoji, and the guardrails that
// also accept a literal emoji, a keycap or a joined sequence — one table and one refusal wording for every connector.

package wire

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxReactionRunes = 8
	keycapMark       = '\u20e3'
	emojiJoiner      = '\u200d'
	codeUsage        = "usage"
)

// ReactionNames are the keys of ReactionEmojis, in the order a refusal gives them.
const ReactionNames = "like, heart, laugh, surprised, sad, angry"

// ReactionEmojis are the reactions Graph used to name. It takes and gives an emoji today.
var ReactionEmojis = map[string]string{"like": "\U0001F44D", "heart": "\u2764\uFE0F", "laugh": "\U0001F606",
	"surprised": "\U0001F62E", "sad": "\U0001F622", "angry": "\U0001F620"}

// NormalizeReaction gives the emoji of a name Graph used to know, or an emoji as it is.
func NormalizeReaction(tr *core.Translator, text string) (string, error) {
	text = strings.TrimSpace(text)
	refuse := func(key string, params ...core.Param) (string, error) {
		return "", &core.AppError{Code: codeUsage, Reason: tr.T(key, params...)}
	}
	if text == "" {
		return refuse("msg.m365_analyse.empty_reaction")
	}
	shown := core.StringParam("reaction", core.PythonRepr(text))
	if !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII }) {
		if emoji := ReactionEmojis[strings.ToLower(text)]; emoji != "" {
			return emoji, nil
		}
		return refuse("msg.m365_analyse.reaction_unknown", shown, core.StringParam("names", ReactionNames))
	}
	if count := utf8.RuneCountInString(text); count > maxReactionRunes {
		return refuse("msg.m365_analyse.reaction_too_long", core.IntParam("n", int64(count)))
	}
	for i, r := range text {
		char := core.StringParam("char", core.PythonRepr(string(r)))
		switch {
		case r <= unicode.MaxASCII:
			// The base of a keycap is the one ASCII character an emoji may start with.
			if i != 0 || !strings.ContainsRune("0123456789#*", r) || !strings.ContainsRune(text, keycapMark) {
				return refuse("msg.m365_analyse.reaction_ascii_forbidden", shown, char)
			}
		case r != emojiJoiner && !unicode.In(r, unicode.So, unicode.Sk, unicode.Me, unicode.Mn):
			return refuse("msg.m365_analyse.reaction_not_emoji", shown, char, core.StringParam("code", strings.ToUpper(hexCode(r))))
		}
	}
	return text, nil
}

func hexCode(r rune) string {
	code := strconv.FormatInt(int64(r), 16)
	return strings.Repeat("0", max(0, 4-len(code))) + code
}
