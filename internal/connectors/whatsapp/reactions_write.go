// The guarded writes of the WhatsApp (GOWA) adapter: one `POST /message/{id}/reaction` per reaction,
// authorized first, never replayed, with an idempotency key derived from the confirmed pre-flight.

package whatsapp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxReactionRunes = 8
	keycapMark       = '\u20e3'
	emojiJoiner      = '\u200d'
	codeUsage        = "usage"
)

// reactionNames are the keys of reactionEmojis, in the order a refusal gives them.
const reactionNames = "like, heart, laugh, surprised, sad, angry"

var reactionEmojis = map[string]string{"like": "\U0001F44D", "heart": "\u2764\ufe0f", "laugh": "\U0001F606",
	"surprised": "\U0001F62E", "sad": "\U0001F622", "angry": "\U0001F620"}

var (
	_ core.ConnectorReactions     = (*Connector)(nil)
	_ core.ConnectorReactionNames = (*Connector)(nil)
)

// NormalizeReaction gives the emoji of a known reaction name (the names Microsoft 365 uses), or an emoji as it is.
func (c *Connector) NormalizeReaction(text string) (string, error) {
	text = strings.TrimSpace(text)
	refuse := func(key string, params ...core.Param) (string, error) {
		return "", &core.AppError{Code: codeUsage, Reason: c.tr.T(key, params...)}
	}
	if text == "" {
		return refuse("msg.m365_analyse.empty_reaction")
	}
	shown := core.StringParam("reaction", core.PythonRepr(text))
	if !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII }) {
		if emoji := reactionEmojis[strings.ToLower(text)]; emoji != "" {
			return emoji, nil
		}
		return refuse("msg.m365_analyse.reaction_unknown", shown, core.StringParam("names", reactionNames))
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

// certain is a failure that came before anything could leave: a NormalizeReaction refusal or a certain error,
// mirroring the m365 handler. Its status is dropped when it would tell the contrary.
func certain(err error) *core.ConnectorError {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		told := *failure
		if told.Code == core.CodeWriteUncertain {
			told.Code = core.CodeExternal
		}
		if told.Status >= http.StatusInternalServerError {
			told.Status = 0
		}
		return &told
	}
	var appErr *core.AppError
	if errors.As(err, &appErr) {
		return &core.ConnectorError{Code: appErr.Code, Reason: appErr.Reason}
	}
	return &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
}

// React sets a reaction on a message, or takes it away.
func (c *Connector) React(ctx context.Context, authorization core.WriteAuthorization, reaction core.ReactionWrite) (core.WriteReceipt, error) {
	// 1. Permit first — zero network calls on refusal.
	if err := authorization.Permit(core.PreflightActionReaction, reaction.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	// 2. Respect directSend (ENVOI=direct).
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.whatsapp.send_disabled"),
		}
	}
	// 3. Validate chatJID via parseJIDFromRef, reject ignored JIDs.
	chatJID, ok := parseJIDFromRef(reaction.ChatRef, c.settings.defaultCountryCode)
	if !ok || isIgnoredJID(chatJID) {
		return core.WriteReceipt{}, c.invalidTarget(reaction.ChatRef)
	}
	// Strip RefPrefix+":" from MessageRef and validate message ID.
	msgID := strings.TrimPrefix(reaction.MessageRef, RefPrefix+":")
	if !isValidMessageID(msgID) {
		return core.WriteReceipt{}, c.invalidTarget(reaction.MessageRef)
	}
	// 4. Validate emoji with NormalizeReaction. When Remove is true, send empty emoji to GOWA.
	emoji, err := c.NormalizeReaction(reaction.Reaction)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	if reaction.Remove {
		emoji = ""
	}
	// 5. Send POST /message/{wire.QuotePath(msgID)}/reaction via c.doPostWrite
	//    with JSON {"phone": chatJID, "emoji": emoji} and Idempotency-Key header.
	payload := map[string]string{
		"phone": chatJID,
		"emoji": emoji,
	}
	headers := http.Header{}
	headers.Set("Idempotency-Key", wire.IdempotencyKey(authorization.PreflightID(), reaction.ChatRef, false))
	_, resp, err := c.doPostWrite(ctx, "/message/"+wire.QuotePath(msgID)+"/reaction", payload, headers)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	// 6. Reuse c.doPostWrite error semantics (4xx certain failure vs 5xx/timeout → write_uncertain).
	//    Return the receipt with status and message ref.
	return core.WriteReceipt{Status: resp.Status, MessageRef: RefPrefix + ":" + msgID}, nil
}
