// Who a first message reaches (ported from `assistant/noyau/chat.py`): the reference of a conversation that does not
// exist yet, the known one that must be reused instead, and the single identity a person is reached by. Nothing is
// guessed: two possible identities, or none, are a refusal. Pure: stored rows in, a target or a refusal out.

package core

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The prefixes of the reference of a conversation that is not created yet: with one person, with several.
const (
	newChatPrefix  = "chat-nouveau:"
	newGroupPrefix = "chat-groupe-nouveau:"
)

// The same two prefixes, for a read that finds the people of a conversation not created yet in the database.
const (
	NewChatRefPrefix  = newChatPrefix
	NewGroupRefPrefix = newGroupPrefix
)

var (
	newChatPattern  = regexp.MustCompile(`^chat-nouveau:([0-9]+)$`)
	newGroupPattern = regexp.MustCompile(`^chat-groupe-nouveau:([0-9]+(?:,[0-9]+)+)$`)
)

// ErrNewChatRecipients is the error of a new conversation whose recipients do not fit: one known person, or at least two
// for a group, the owner excluded.
var ErrNewChatRecipients = errors.New("a new conversation needs one known person, a new group at least two")

// NewChatRef is the reference of a chat not created yet with one person (`ref_pseudo`).
func NewChatRef(personID int64) (string, error) {
	if personID <= 0 {
		return "", ErrNewChatRecipients
	}
	return newChatPrefix + strconv.FormatInt(personID, 10), nil
}

// PersonOfNewChatRef is the person of such a reference (`personne_de_ref`), false for any other one: only the text
// NewChatRef writes reads back.
func PersonOfNewChatRef(ref string) (int64, bool) {
	match := newChatPattern.FindStringSubmatch(ref)
	if match == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		return 0, false
	}
	if again, err := NewChatRef(id); err != nil || again != ref {
		return 0, false
	}
	return id, true
}

// NewGroupRef is the reference of a group not created yet (`ref_pseudo_groupe`): its recipients, each once, sorted.
func NewGroupRef(personIDs []int64) (string, error) {
	ids := idsWithout(personIDs, nil)
	if len(ids) < 2 || ids[0] <= 0 {
		return "", ErrNewChatRecipients
	}
	texts := make([]string, len(ids))
	for i, id := range ids {
		texts[i] = strconv.FormatInt(id, 10)
	}
	return newGroupPrefix + strings.Join(texts, ","), nil
}

// PeopleOfNewGroupRef is the recipients of such a reference (`personnes_de_ref_groupe`), false for any other one: only
// the text NewGroupRef writes reads back.
func PeopleOfNewGroupRef(ref string) ([]int64, bool) {
	match := newGroupPattern.FindStringSubmatch(ref)
	if match == nil {
		return nil, false
	}
	ids := []int64{}
	for _, text := range strings.Split(match[1], ",") {
		id, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, false
		}
		ids = append(ids, id)
	}
	if again, err := NewGroupRef(ids); err != nil || again != ref {
		return nil, false
	}
	return ids, true
}

// startsLikeNewChat reports whether a reference is one of a conversation not created yet, readable or not: it is never
// the one of a real chat (`est_ref_nouveau`).
func startsLikeNewChat(ref string) bool {
	return strings.HasPrefix(ref, newChatPrefix) || strings.HasPrefix(ref, newGroupPrefix)
}

// IsNewChatRef reports whether a reference is one of a conversation not created yet: with one person, or with a group
// (`est_ref_nouveau`).
func IsNewChatRef(ref string) bool {
	_, pair := PersonOfNewChatRef(ref)
	_, group := PeopleOfNewGroupRef(ref)
	return pair || group
}

// NewConversationMembers is the member evidence of a first message that opens its conversation. Nobody can be read
// before the send; that is accepted only when the reference is the one of a new conversation and the connector reads the
// members again after the creation, before it posts. Otherwise the members are simply not read, and the send is refused.
func NewConversationMembers(ref string, rereadAfterCreation bool) MemberEvidence {
	return MemberEvidence{NewConversation: rereadAfterCreation && IsNewChatRef(ref)}
}

// KnownChat is a chat of the database. Members are the people attached to it; LastActivity is UTC ISO, "" when unknown.
type KnownChat struct {
	ID           int64
	Type         string
	Ref          string
	Members      []int64
	LastActivity string
	// HasNonOwnerMessage is true when somebody else than the owner wrote in the chat, attached to a person or not.
	HasNonOwnerMessage bool
}

// chatPeople is the members of a known chat, the owner left out.
func (c KnownChat) chatPeople(ownerIDs []int64) []int64 { return idsWithout(c.Members, ownerIDs) }

// ChooseExistingChat is the one-to-one chat already known with a person, the most recently active one when several are,
// and the others; zero when there is none. A chat somebody else wrote in is never the owner's chat with themselves.
func ChooseExistingChat(chats []KnownChat, personID int64, ownerIDs []int64) (chosen int64, others []int64) {
	excluded := ownerIDs
	self := slices.Contains(ownerIDs, personID)
	if self {
		excluded = nil
	}
	fit := []KnownChat{}
	for _, chat := range chats {
		if self && chat.HasNonOwnerMessage {
			continue
		}
		if chat.Type == ChannelTypeChat1a1 && !startsLikeNewChat(chat.Ref) &&
			slices.Equal(chat.chatPeople(excluded), []int64{personID}) {
			fit = append(fit, chat)
		}
	}
	slices.SortFunc(fit, func(a, b KnownChat) int {
		if order := strings.Compare(b.LastActivity, a.LastActivity); order != 0 {
			return order
		}
		if a.ID > b.ID {
			return -1
		}
		return 1
	})
	others = []int64{}
	for i, chat := range fit {
		if i == 0 {
			chosen = chat.ID
		} else {
			others = append(others, chat.ID)
		}
	}
	return chosen, others
}

// ExistingGroups is the group chats already known with exactly these people, to warn: a new conversation is never merged
// with one of them.
func ExistingGroups(chats []KnownChat, personIDs, ownerIDs []int64) []int64 {
	wanted, ids := idsWithout(personIDs, nil), []int64{}
	for _, chat := range chats {
		if chat.Type == ChannelTypeGroupChat && !startsLikeNewChat(chat.Ref) && slices.Equal(chat.chatPeople(ownerIDs), wanted) {
			ids = append(ids, chat.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// The kinds of identity a person is reached by, as stored.
const (
	identityAccount   = "compte_id"
	identityMail      = "mail"
	identityPhone     = "telephone"
	identityMessaging = "messagerie_id"
)

// PersonIdentity is one current identity of a person.
type PersonIdentity struct {
	Type  string
	Value string
}

// ChatTarget is who a chat is opened with. User is the identity given to the source and By its kind. Refusal is the
// sentence that says why nobody can be reached, "" when somebody can; nothing else is to be used then.
type ChatTarget struct {
	PersonID  int64
	Name      string
	User      string
	By        string
	AccountID string
	Mail      string
	Phone     string
	Ref       string
	Warning   string
	Refusal   string
}

// identityValues is the values of one kind, read by a function that may refuse some, each once, sorted.
func identityValues(identities []PersonIdentity, kind string, read func(string) (string, bool)) []string {
	values := []string{}
	for _, identity := range identities {
		if identity.Type != kind {
			continue
		}
		if value, ok := read(strings.TrimFunc(identity.Value, searchSpace)); ok && value != "" {
			values = append(values, value)
		}
	}
	slices.Sort(values)
	return slices.Compact(values)
}

// ResolveChatTarget is who a chat is opened with (`cible_connecteur`): the account id first, else the mail address,
// taken for the name of the account, with a warning.
func ResolveChatTarget(identities []PersonIdentity, tr *Translator) ChatTarget {
	accounts := identityValues(identities, identityAccount, func(v string) (string, bool) { return v, true })
	mails := identityValues(identities, identityMail, func(v string) (string, bool) { return lowerText(v), true })
	target := ChatTarget{}
	if len(accounts) == 1 {
		target.AccountID = accounts[0]
	}
	if len(mails) == 1 {
		if address, ok := writeAddress(mails[0]); ok {
			target.Mail = address
		}
	}
	switch {
	case len(accounts) == 1:
		target.User, target.By = target.AccountID, identityAccount
	case len(accounts) > 1:
		target.Refusal = tr.T("msg.chat.several_account_ids")
	case len(mails) > 1:
		target.Refusal = tr.T("msg.chat.several_addresses_no_id")
	case target.Mail == "":
		target.Refusal = tr.T("msg.chat.no_identity")
	default:
		target.User, target.By = target.Mail, identityMail
		target.Warning = tr.T("msg.chat.address_assumed_account", StringParam("mail", target.Mail))
	}
	return target
}

// ResolveMessagingTarget is who a phone messaging connector reaches (`cible_messagerie`). Prefix names the connector:
// `sms` and `gm` only know a phone number, the others prefer the messaging id of the person.
func ResolveMessagingTarget(identities []PersonIdentity, prefix, defaultCountryCode string, tr *Translator) ChatTarget {
	prefix = strings.TrimRight(lowerText(strings.TrimFunc(prefix, searchSpace)), ":")
	phones := identityValues(identities, identityPhone, func(v string) (string, bool) {
		return TryNormalizePhoneNumber(v, nil, defaultCountryCode)
	})
	target := ChatTarget{}
	if len(phones) == 1 {
		target.Phone = phones[0]
	}
	refuse := func(key string) ChatTarget {
		target.Refusal = tr.T(key)
		return target
	}
	if prefix == "" {
		return refuse("msg.chat.no_identity")
	}
	if prefix != "sms" && prefix != "gm" {
		messaging := identityValues(identities, identityMessaging, func(v string) (string, bool) {
			return v, strings.HasPrefix(v, prefix+":") && len(v) > len(prefix)+1
		})
		if len(messaging) > 1 {
			return refuse("msg.chat.several_phones")
		}
		if len(messaging) == 1 {
			target.User, target.By, target.Ref = messaging[0][len(prefix)+1:], identityMessaging, messaging[0]
			return target
		}
	}
	switch {
	case len(phones) > 1:
		return refuse("msg.chat.several_phones")
	case len(phones) == 0:
		return refuse("msg.chat.no_phone")
	}
	target.User, target.By = target.Phone, identityPhone
	if prefix == "wa" {
		target.User = strings.TrimLeft(target.Phone, "+") + "@s.whatsapp.net"
	}
	target.Ref = prefix + ":" + target.User
	return target
}

// ChooseChatAccount is the account a person is reached from (`choisir_compte`): the requested one when it reaches them,
// else the default one, else the only other one. Several others, or a requested one that does not reach them, are a
// refusal. Without an account nor a refusal nobody reaches them, and the refusal of their identity says so.
func ChooseChatAccount(requested, reachingDefault string, reachingOthers []string, tr *Translator) (account, refusal string) {
	clean := func(text string) string { return strings.TrimFunc(text, searchSpace) }
	requested, reachingDefault = clean(requested), clean(reachingDefault)
	others := []string{}
	for _, other := range reachingOthers {
		if other = clean(other); other != "" && other != reachingDefault && !slices.Contains(others, other) {
			others = append(others, other)
		}
	}
	switch {
	case requested != "" && (requested == reachingDefault || slices.Contains(others, requested)):
		return requested, ""
	case requested != "":
		return "", tr.T("msg.chat.account_cannot_reach", StringParam("compte", requested))
	case reachingDefault != "":
		return reachingDefault, ""
	case len(others) == 1:
		return others[0], ""
	case len(others) > 1:
		return "", tr.T("msg.chat.several_accounts", StringParam("comptes", strings.Join(others, ", ")))
	default:
		return "", ""
	}
}

// PersonIdentities is a recipient of a new group and the identities they are reached by.
type PersonIdentities struct {
	PersonID   int64
	Name       string
	Identities []PersonIdentity
}

// GroupTargets is who a new group is opened with, in the order given. With a refusal nothing leaves.
type GroupTargets struct {
	Targets  []ChatTarget
	Refusals []string
	Warnings []string
}

// ResolveGroupTargets is who a new group is opened with (`cibles_connecteur`). Two recipients that are the same account
// are a refusal, and so are fewer than two recipients.
func ResolveGroupTargets(people []PersonIdentities, tr *Translator) GroupTargets {
	out := GroupTargets{Targets: []ChatTarget{}, Refusals: []string{}, Warnings: []string{}}
	if len(people) < 2 {
		out.Refusals = append(out.Refusals, tr.T("msg.chat.group_needs_two"))
	}
	names := map[string]string{}
	for _, person := range people {
		target := ResolveChatTarget(person.Identities, tr)
		target.PersonID, target.Name = person.PersonID, person.Name
		out.Targets = append(out.Targets, target)
		if target.Refusal != "" {
			out.Refusals = append(out.Refusals, person.Name+" : "+target.Refusal)
		} else if target.Warning != "" {
			out.Warnings = append(out.Warnings, person.Name+" : "+target.Warning)
		}
		key := foldKey(target.User)
		if key == "" {
			continue
		}
		if first, taken := names[key]; taken {
			out.Refusals = append(out.Refusals, tr.T("msg.chat.same_account", StringParam("premier", first),
				StringParam("second", person.Name), StringParam("compte", target.User)))
		}
		names[key] = person.Name
	}
	return out
}

// NewChatRefusals turns the sentences that stop a new conversation into the refusal of its creation, none when there is
// no sentence. Rule names the kind of conversation. The remedy names what is missing — an identifier for the
// connector, or a connector that knows the person — never a pre-flight that would refuse the same way.
func NewChatRefusals(sentences []string, rule string, tr *Translator) []Refusal {
	if len(sentences) == 0 {
		return []Refusal{}
	}
	fix := tr.T("msg.chat.cannot_create_chat_fix")
	return []Refusal{{Code: CodeCannotCreateChat, Fix: &fix, Reason: strings.Join(sentences, tr.ListSeparator()), Rule: rule}}
}

// PairChatRefusal is the refusal that stops a first message to one person before any pre-flight, when the connector
// cannot reach them (`target.Refusal`): nil when somebody can be reached. The reason names the person and what is
// missing; the remedy is the same missing identifier, so the caller never sends the reader to a pre-flight that
// fails with `cannot_create_chat`.
func PairChatRefusal(name string, target ChatTarget, tr *Translator) *RefusalsError {
	if target.Refusal == "" {
		return nil
	}
	fix := tr.T("msg.chat.cannot_create_chat_fix")
	return NewRefusals(Refusal{Code: CodeCannotCreateChat, Fix: &fix,
		Reason: name + " : " + target.Refusal, Rule: tr.T("msg.services_chat.rule_pair_chat")})
}
