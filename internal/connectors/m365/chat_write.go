// The writes in a chat (ported from `envoyer_chat`, `envoyer_nouveau_chat`, `envoyer_nouveau_groupe` and `reagir` of
// `assistant/connecteurs/m365/connecteur.py`). A chat is opened in three steps: created, its members read again, and only
// when they are exactly those expected, written to.

package m365

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const (
	typePair         = "oneOnOne"
	typeGroup        = "group"
	maxReactionRunes = 8
	keycapMark       = '\u20e3'
	emojiJoiner      = '\u200d'
	maxHostedPages   = 3
	codeUsage        = "usage"
)

// reactionNames are the keys of reactionEmojis, in the order a refusal gives them.
const reactionNames = "like, heart, laugh, surprised, sad, angry"

var (
	_ core.ConnectorChatOpener    = (*Connector)(nil)
	_ core.ConnectorReactions     = (*Connector)(nil)
	_ core.ConnectorReactionNames = (*Connector)(nil)
)

type outgoingMessage struct {
	Body   graphBody       `json:"body"`
	Hosted []hostedContent `json:"hostedContents,omitempty"`
}

// hostedContent is an image of the body, which calls it by its number (core.HostedImageSource).
type hostedContent struct {
	Number  string `json:"@microsoft.graph.temporaryId"`
	Content string `json:"contentBytes"`
	Type    string `json:"contentType"`
}

type outgoingChat struct {
	Type    string           `json:"chatType"`
	Topic   string           `json:"topic,omitempty"`
	Members []outgoingMember `json:"members"`
}

type outgoingMember struct {
	Type  string   `json:"@odata.type"`
	Roles []string `json:"roles"`
	User  string   `json:"user@odata.bind"`
}

// graphReference is the answer to a creation.
type graphReference struct {
	ID string `json:"id"`
}

// SendChat posts a message in a chat.
func (c *Connector) SendChat(ctx context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.environment.Translator); err != nil {
		return core.WriteReceipt{}, err
	}
	if isBlankID(message.ChatRef) {
		return core.WriteReceipt{}, blankChat()
	}
	return c.post(ctx, message)
}

// post sends the message, then counts the images Graph shows in it: nothing is ever sent again for them.
func (c *Connector) post(ctx context.Context, message core.ChatMessageWrite) (core.WriteReceipt, error) {
	outgoing := outgoingMessage{Body: graphBody{ContentType: "html", Content: message.Body}}
	if !message.HTML {
		outgoing.Body.Content = core.MarkdownHTML(message.Body)
	}
	for i, image := range message.Images {
		outgoing.Hosted = append(outgoing.Hosted, hostedContent{Number: strconv.Itoa(i + 1), Type: image.Type,
			Content: base64.StdEncoding.EncodeToString(image.Content)})
	}
	address := "/chats/" + escapeID(message.ChatRef) + "/messages"
	response, err := c.graph.write(ctx, http.MethodPost, address, outgoing)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	receipt := core.WriteReceipt{Status: response.Status, MessageRef: replyOf[graphReference](response).ID}
	if len(message.Images) > 0 && !isBlankID(receipt.MessageRef) {
		images, _, err := getPages[graphReference](ctx, c.graph, address+"/"+escapeID(receipt.MessageRef)+"/hostedContents",
			maxHostedPages, nil)
		if err == nil { // the message is sent: a count that fails is an unknown count
			count := len(images)
			receipt.HostedImages = &count
		}
	}
	return receipt, nil
}

// OpenChat writes the first message to one person, or to several in a new group.
func (c *Connector) OpenChat(ctx context.Context, authorization core.WriteAuthorization, chat core.NewChatWrite) (core.NewChatReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, chat.TargetRef, c.environment.Translator); err != nil {
		return core.NewChatReceipt{}, err
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.NewChatReceipt{}, certain(err)
	}
	opened := core.NewChatReceipt{}
	if len(chat.Recipients) == 1 {
		opened.ChatRef, err = c.openPair(ctx, owner, chat.Recipients[0])
	} else if opened.ChatRef = chat.ChatRef; opened.ChatRef == "" {
		opened.ChatRef, err = c.openGroup(ctx, owner, chat)
		opened.Created = err == nil
	}
	if err != nil {
		return core.NewChatReceipt{}, err
	}
	if opened.Members, err = c.expectedMembers(ctx, owner, opened.ChatRef, chat.Recipients); err != nil {
		return core.NewChatReceipt{}, leavingChat(err, opened.ChatRef)
	}
	opened.WriteReceipt, err = c.post(ctx, core.ChatMessageWrite{ChatRef: opened.ChatRef, Body: chat.Body, HTML: chat.HTML,
		Images: chat.Images})
	if err != nil {
		return core.NewChatReceipt{}, leavingChat(err, opened.ChatRef)
	}
	return opened, nil
}

// leavingChat is a failure that leaves a chat without a message: the caller keeps it, not to open another one.
func leavingChat(err error, chatRef string) error {
	failure := asFailure(err)
	if failure == nil {
		return err
	}
	left := *failure
	left.Leftover.ChatRef = chatRef
	return &left
}

// openPair creates the chat of two people. Graph gives the one they have when there is one: whatever happens here, no
// message left, and another attempt finds the same chat.
func (c *Connector) openPair(ctx context.Context, owner core.SourceAccount, recipient core.ChatTarget) (string, error) {
	if strings.TrimSpace(owner.AccountID) == "" || strings.TrimSpace(recipient.User) == "" {
		return "", c.refusal("msg.m365_analyse.one_on_one_members_required")
	}
	response, err := c.graph.write(ctx, http.MethodPost, "/chats", outgoingChat{Type: typePair,
		Members: []outgoingMember{chatOwner(owner.AccountID), chatOwner(recipient.User)}})
	if err != nil {
		failure := certain(err)
		if core.WriteMayHaveLeft(err) {
			failure.Reason = c.environment.Translator.T("msg.m365_connecteur.chat_creation_unknown", core.StringParam("detail", err.Error())) //nolint:misspell // catalogue key shared with Python
		}
		return "", failure
	}
	created := replyOf[graphChat](response)
	if isBlankID(created.ID) {
		return "", c.refusal("msg.m365_connecteur.chat_creation_no_id", core.IntParam("status", int64(response.Status))) //nolint:misspell // catalogue key shared with Python
	}
	return created.ID, c.expectedType(created, typePair, "msg.m365_connecteur.chat_not_one_on_one") //nolint:misspell // catalogue key shared with Python
}

// openGroup creates a group. Graph makes a new one at each call: when it is not known whether it did, the write is
// uncertain although no message left, so that nobody tries again before looking at Teams.
func (c *Connector) openGroup(ctx context.Context, owner core.SourceAccount, chat core.NewChatWrite) (string, error) {
	outgoing := outgoingChat{Type: typeGroup, Topic: strings.TrimSpace(chat.Topic), Members: []outgoingMember{chatOwner(owner.AccountID)}}
	known := map[string]bool{strings.ToLower(strings.TrimSpace(owner.AccountID)): true}
	for _, recipient := range chat.Recipients {
		user := strings.TrimSpace(recipient.User)
		known[strings.ToLower(user)] = true
		outgoing.Members = append(outgoing.Members, chatOwner(user))
	}
	if len(chat.Recipients) < 2 || known[""] {
		return "", c.refusal("msg.m365_analyse.group_members_required")
	}
	if len(known) != len(outgoing.Members) {
		return "", c.refusal("msg.m365_analyse.group_member_twice")
	}
	response, err := c.graph.write(ctx, http.MethodPost, "/chats", outgoing)
	if core.WriteMayHaveLeft(err) {
		return "", &core.ConnectorError{Code: core.CodeWriteUncertain, Status: asFailure(err).Status,
			Reason: c.environment.Translator.T("msg.m365_connecteur.group_creation_unknown", core.StringParam("detail", err.Error()))} //nolint:misspell // catalogue key shared with Python
	}
	if err != nil {
		return "", err
	}
	created := replyOf[graphChat](response)
	if isBlankID(created.ID) {
		return "", &core.ConnectorError{Code: core.CodeWriteUncertain, Status: response.Status,
			Reason: c.environment.Translator.T("msg.m365_connecteur.group_creation_no_id", core.IntParam("status", int64(response.Status)))} //nolint:misspell // catalogue key shared with Python
	}
	return created.ID, c.expectedType(created, typeGroup, "msg.m365_connecteur.chat_not_group") //nolint:misspell // catalogue key shared with Python
}

// chatOwner names a member by their account id or their user name. Everyone in a chat is one of its owners.
func chatOwner(user string) outgoingMember {
	return outgoingMember{Type: "#microsoft.graph.aadUserConversationMember", Roles: []string{"owner"},
		User: graphRoot + "/users('" + strings.ReplaceAll(strings.TrimSpace(user), "'", "''") + "')"}
}

func (c *Connector) expectedType(chat graphChat, expected, key string) error {
	if chat.Type == "" || chat.Type == expected {
		return nil
	}
	failure := c.refusal(key, core.StringParam("chat", chat.ID), core.StringParam("type", chat.Type))
	failure.Gaps = []string{"type " + chat.Type}
	failure.Leftover.ChatRef = chat.ID
	return failure
}

// expectedMembers reads the members again, and refuses any other than the owner and the recipients.
func (c *Connector) expectedMembers(ctx context.Context, owner core.SourceAccount, chatRef string, recipients []core.ChatTarget) ([]core.SourcePerson, error) {
	pair, tr := len(recipients) == 1, c.environment.Translator
	people, err := c.ChatMembers(ctx, chatRef)
	if err != nil {
		failure, detail := certain(err), core.StringParam("detail", err.Error())
		if pair {
			failure.Reason = tr.T("msg.m365_connecteur.chat_members_not_reread", detail) //nolint:misspell // catalogue key shared with Python
		} else {
			failure.Reason = tr.T("msg.m365_connecteur.group_members_not_reread", core.StringParam("chat", chatRef), detail) //nolint:misspell // catalogue key shared with Python
		}
		return nil, failure
	}
	members := make([]core.ChatMember, len(people))
	for i, person := range people {
		members[i] = core.ChatMember{Name: person.Name, AccountID: person.AccountID, Mail: person.Mail, MailCertain: !person.MailUncertain}
	}
	self := core.ChatPerson{Name: owner.Name, AccountID: owner.AccountID, Mails: owner.Addresses}
	expected := make([]core.ChatPerson, len(recipients))
	for i, recipient := range recipients {
		expected[i] = recipient.ExpectedPerson()
	}
	var gaps []string
	key := "msg.m365_connecteur.group_members_unexpected" //nolint:misspell // catalogue key shared with Python
	if pair {
		key, gaps = "msg.m365_connecteur.chat_members_unexpected", core.PairMemberGaps(members, self, expected[0], tr) //nolint:misspell // catalogue key shared with Python
	} else {
		gaps = core.GroupMemberGaps(members, self, expected, tr)
	}
	if len(gaps) > 0 {
		failure := c.refusal(key, core.StringParam("chat", chatRef), core.StringParam("gaps", strings.Join(gaps, tr.ListSeparator())))
		failure.Gaps = gaps
		return nil, failure
	}
	return people, nil
}

// React sets a reaction on a message, or takes it away.
func (c *Connector) React(ctx context.Context, authorization core.WriteAuthorization, reaction core.ReactionWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionReaction, reaction.ChatRef, c.environment.Translator); err != nil {
		return core.WriteReceipt{}, err
	}
	if isBlankID(reaction.ChatRef) || isBlankID(reaction.MessageRef) {
		return core.WriteReceipt{}, blankChat()
	}
	emoji, err := c.NormalizeReaction(reaction.Reaction)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	verb := "/setReaction"
	if reaction.Remove {
		verb = "/unsetReaction"
	}
	// Under `/me/chats`, Graph answers 404 to a reaction.
	response, err := c.graph.write(ctx, http.MethodPost, "/chats/"+escapeID(reaction.ChatRef)+"/messages/"+
		escapeID(reaction.MessageRef)+verb, map[string]string{"reactionType": emoji})
	if err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{Status: response.Status}, nil
}

// NormalizeReaction gives the emoji of a name Graph used to know, or an emoji as it is.
func (c *Connector) NormalizeReaction(text string) (string, error) {
	text = strings.TrimSpace(text)
	refuse := func(key string, params ...core.Param) (string, error) {
		return "", &core.AppError{Code: codeUsage, Reason: c.environment.Translator.T(key, params...)}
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
