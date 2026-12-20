// The native `preflight confirm` of a chat message (ported from `cmd_confirmer` of `assistant/services_preflight.py`,
// the `message` action): which source answers for the channel, the checks of the text, the conversation read again, and
// the write. The source and the text are decided from the stored facts before anything is written or printed; a case
// that is not ported is Python's whole.
package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// routedConnectors are the connectors that read and write through the account of the channel and that Go answers for.
var routedConnectors = []string{gmessages.Name, smsgateway.Name, whatsapp.Name}

// messageSource is the channel of a message pre-flight and the connector it is read through. Native says Go answers for
// it; when it does not, only the fact that it does not is used.
type messageSource struct {
	Native   bool
	Channel  store.PreflightChannel
	Provider string
	Account  *core.Compte
}

// resolveMessageSource says which connector reads the channel of a pre-flight, as `connecteur_du_canal` and `source`
// choose it. Go answers for the demo connector of a trial database, and for a connector that routes by channel when the
// account of the channel is known. Anything else is Python's.
func resolveMessageSource(ctx context.Context, native nativeRead, facts store.PreflightFacts) (messageSource, error) {
	if facts.ChannelID == nil {
		return messageSource{}, nil
	}
	channel, err := native.db.PreflightChannelOf(ctx, *facts.ChannelID)
	if err != nil || channel == nil || channel.System == "" {
		return messageSource{}, err
	}
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return messageSource{Channel: *channel}, nil //nolint:nilerr // a configuration Go cannot read is Python's to report
	}
	var slug, provider string
	if channel.AccountID != nil {
		var found bool
		if slug, provider, found, err = native.db.AccountOfID(ctx, *channel.AccountID); err != nil || !found {
			return messageSource{Channel: *channel}, err
		}
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return messageSource{}, err
	}
	source := messageSource{Channel: *channel, Provider: channel.System}
	switch {
	case trial == "1" && channel.System == demo.Name:
		choice, chooseErr := core.ChooseSource(spaces.Accounts, channel.System, slug, provider, demo.Name, native.rt.tr)
		source.Native, source.Account = chooseErr == nil, choice.Account
	case trial != "1" && slices.Contains(routedConnectors, channel.System):
		source.Account = core.AccountFor(spaces.Accounts, channel.System, slug)
		source.Native = source.Account != nil
	}
	return source, nil
}

// nativeClock is the time of the call as the connectors read it.
type nativeClock struct{ now time.Time }

// Now implements core.Clock.
func (c nativeClock) Now() time.Time { return c.now }

// openMessageConnector opens the connector of the channel. Opening makes no call: a failure is a configuration Go
// cannot read, which Python reports.
func openMessageConnector(native nativeRead, source messageSource) (core.ConnectorRead, error) {
	return openNamedConnector(native, source.Provider, source.Account)
}

// openNamedConnector opens a connector in the Go registry by name, locking to demo when it is demo.
func openNamedConnector(native nativeRead, provider string, account *core.Compte) (core.ConnectorRead, error) {
	registry, err := newConnectorRegistry(native.rt.tr, provider == demo.Name)
	if err != nil {
		return nil, err
	}
	return openConnector(native.db, registry, provider, account, connectors.Environment{
		Config: native.conf, Clock: nativeClock{native.now}, Translator: native.rt.tr})
}

// resolveReactionSource returns the active connector name (`registre.systeme`) and whether it is in Go's registry.
func resolveReactionSource(ctx context.Context, native nativeRead) (string, bool, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return "", false, err
	}
	system := demo.Name
	if trial != "1" {
		system = activeSystemOf(native.conf)
	}
	registry, err := newConnectorRegistry(native.rt.tr, trial == "1")
	if err != nil {
		return system, false, nil //nolint:nilerr // unreadable connector configuration falls back to Python
	}
	return system, slices.Contains(registry.Names(), system), nil
}

// messageRun is one confirmation of a message or reaction, from its checks to its write.
type messageRun struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer

	facts        store.PreflightFacts
	mode         core.PreflightModeFacts
	context      core.OrderedObject // the stored context, as it is rewritten
	alerts       []core.PreflightAlert
	source       messageSource
	activeSystem string
	mandate      bool
	warnings     []string
}

// fail answers a refusal or an error of the core.
func (r *messageRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

// failStore answers a failure of the database: it stops the command, it is never a warning.
func (r *messageRun) failStore(err error) int {
	return failUsage(r.native, r.internal, err.Error(), r.wantJSON, r.stdout, r.stderr)
}

// confirm answers `preflight confirm` of a chat message or reaction, once Go is decided to answer it. The checks
// follow Python's order: the pre-flight, the text (or reaction), the content and size (messages), the conversation, the
// tone (messages), the group members, then the write.
func (r *messageRun) confirm() int {
	tr := r.native.rt.tr
	reference := core.FormatPreflightReference(r.facts.ID)
	if refusals := core.EvaluatePreflightConfirmation(core.PreflightConfirmation{Reference: reference,
		State: r.facts.State, ExpiresAt: r.facts.ExpiresAt, Action: r.facts.Action, Commitment: r.facts.Commitment,
		Send: r.mode.Send, CommitmentMandate: r.mandate, Alerts: r.alerts, Now: nowISO(r.native)}, tr); len(refusals) > 0 {
		return r.fail(core.NewRefusals(refusals...))
	}
	text, code, done := r.prepareText(reference)
	if done {
		return code
	}
	connector, err := openMessageConnector(r.native, r.source)
	if err != nil {
		return handToPython(r.native, r.v, r.stdout, r.stderr)
	}
	content, rendering, code, done := r.checkBody(text, connector)
	if done {
		return code
	}
	if code, done = r.checkMoved(connector); done {
		return code
	}
	tone, toneFound, code, done := r.checkTone(text)
	if done {
		return code
	}
	members, membersConfirmed, code, done := r.confirmMembers(connector)
	if done {
		return code
	}
	return r.bind(text, content, rendering, tone, toneFound, members, membersConfirmed)
}

// prepareText validates the message text or reaction name, returning the sealed text to bind.
func (r *messageRun) prepareText(reference string) (string, int, bool) {
	tr := r.native.rt.tr
	if r.facts.Action != core.PreflightActionReaction {
		text, warnings, err := core.CheckMessageText(core.MessageText{Text: r.v.text("texte"), Mark: r.mode.Mark, Reference: reference}, tr)
		if err != nil {
			return "", r.fail(err), true
		}
		r.warnings = warnings
		return text, 0, false
	}
	activeConn, err := openNamedConnector(r.native, r.activeSystem, nil)
	if err != nil {
		return "", handToPython(r.native, r.v, r.stdout, r.stderr), true
	}
	rn, err := connectors.Ability[core.ConnectorReactionNames](activeConn, "valider_reaction", tr)
	if err != nil {
		return "", r.fail(err), true
	}
	reaction, err := rn.NormalizeReaction(core.SealedText(r.v.text("texte")))
	if err != nil {
		return "", r.fail(core.ReactionTextError(err, tr)), true
	}
	return core.SealedReactionText(reaction, r.v.flag("retirer")), 0, false
}

// checkBody checks overrides, seen summary, and (for messages) content and rendered size.
func (r *messageRun) checkBody(text string, connector core.ConnectorRead) (core.ContentOutcome, core.MessageRendering, int, bool) {
	tr := r.native.rt.tr
	if r.facts.Action != core.PreflightActionMessage {
		if _, err := core.CheckContentOverrides(r.v.all("malgre_contenu"), tr); err != nil {
			return core.ContentOutcome{}, core.MessageRendering{}, r.fail(err), true
		}
		r.context = core.WithSeenByAgent(r.context, r.v.text("vu"))
		return core.ContentOutcome{}, core.MessageRendering{}, 0, false
	}
	caps := connector.Capabilities()
	delivery := core.MessageDelivery{Mark: r.mode.Mark, MarkText: r.mode.MarkText, Plain: caps.PlainTextOnly, Limit: caps.MaxTextRunes}
	return r.checkContent(text, delivery)
}

// checkTone computes or reuses the tone check for message confirmations.
func (r *messageRun) checkTone(text string) (store.ToneResult, bool, int, bool) {
	if r.facts.Action != core.PreflightActionMessage {
		return store.ToneResult{}, false, 0, false
	}
	tone, found, err := r.native.db.ToneOrReuse(context.Background(), store.ToneRequest{Text: text, Channel: r.source.Channel,
		Styles: r.toneStyles(), MessageID: r.facts.MessageID, Facts: r.facts})
	if err != nil {
		return store.ToneResult{}, false, r.failStore(err), true
	}
	if found {
		r.context.Set("tone_check", tone.Value)
		if warning := core.ToneWarning(tone.Check, r.native.rt.tr); warning != "" {
			r.warnings = append(r.warnings, warning)
		}
	}
	return tone, found, 0, false
}

// toneStyles are the style rules the pre-flight was opened with.
func (r *messageRun) toneStyles() []core.ToneStyle {
	styles, _ := r.context.Get("style")
	return core.ToneStylesOf(styles)
}

// checkContent checks the content and the size of what leaves, and notes the content check in the context.
func (r *messageRun) checkContent(text string, delivery core.MessageDelivery) (core.ContentOutcome, core.MessageRendering, int, bool) {
	tr := r.native.rt.tr
	target := core.ContentTargetFor(r.source.Channel.Type, false)
	if delivery.Plain {
		target = core.ContentTargetPlain
	}
	mark := ""
	if r.mode.Mark == core.MarkMarquee {
		mark = r.mode.MarkText
	}
	r.context = core.WithSeenByAgent(r.context, r.v.text("vu"))
	content, err := core.CheckMessageContent(text, target, mark, r.v.all("malgre_contenu"), tr)
	if err != nil {
		return content, core.MessageRendering{}, r.fail(err), true
	}
	r.context.Set("content_check", content.Findings)
	if len(content.Used) > 0 {
		r.context.Set("content_overrides", stringListValue(content.Used))
	} else {
		r.context.Delete("content_overrides")
	}
	r.warnings = append(r.warnings, content.Warnings...)
	rendering := core.RenderMessage(text, delivery, tr)
	if len(rendering.Refusals) > 0 {
		return content, rendering, r.fail(core.NewRefusals(rendering.Refusals...)), true
	}
	return content, rendering, 0, false
}

// freshnessThreshold is the minutes after which a collection counts as stale (`[preflight] collection_freshness_min`).
func freshnessThreshold(conf *core.INIFile) int {
	if minutes, ok := conf.Int("preflight", "collection_freshness_min"); ok {
		return minutes
	}
	return core.CollectionStaleMinutes
}

// rereadFailureText is how a failed reading of the source is told: the reason of an external failure, cut at 200
// characters, or the kind of the failure.
func rereadFailureText(err error) string {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		return core.RereadFailureDetail(failure.Reason)
	}
	return "Exception"
}

// rereadChat reads the conversation of the channel again (`relire_discussion`). A channel that does not exist yet or
// is not a readable chat is not read. A failure of the source is a warning, a failure of the database stops the command.
func (r *messageRun) rereadChat(connector core.ConnectorRead) (split core.RereadSplit, state string, err error) {
	if core.IsNewChatRef(r.source.Channel.Ref) ||
		(r.source.Channel.Type != core.ChannelTypeChat1a1 && r.source.Channel.Type != core.ChannelTypeGroupChat) {
		return core.RereadSplit{}, core.RereadNotNeeded, nil
	}
	since, err := core.RereadSince(r.facts.CreatedAt)
	if err != nil {
		return core.RereadSplit{}, "", err
	}
	request := store.RereadRequest{Ref: r.source.Channel.Ref, Since: since, OpenedAt: r.facts.CreatedAt,
		Seen: store.ParseShownRefs(r.facts.SeenMessages)}
	ctx := context.Background()
	read, readErr := store.ReadChatSource(ctx, connector, request)
	if readErr != nil {
		r.warnings = append(r.warnings, r.native.rt.tr.T("msg.services_preflight.reread_failed",
			core.StringParam("erreur", rereadFailureText(readErr))))
		return core.RereadSplit{}, core.RereadFailed, nil
	}
	split, err = r.native.db.SplitRereadMessages(ctx, read, request)
	return split, core.RereadDone, err
}

// localActivity reads the local database again (the local reading of `controle_bouge`), with the freshness of the collection.
func (r *messageRun) localActivity(shown []string) ([]core.RereadMessage, bool, error) {
	if slices.Contains(core.ActivityExcludedChannelTypes, r.source.Channel.Type) {
		return nil, false, nil
	}
	ctx, tr := context.Background(), r.native.rt.tr
	passes, err := r.native.db.CollectionPasses(ctx)
	if err != nil {
		return nil, false, err
	}
	if report := core.EvaluateCollectionFreshness(passes, nowISO(r.native), r.native.rt.loc, freshnessThreshold(r.native.conf), tr); report != nil {
		r.warnings = append(r.warnings, report.Warning)
	}
	targets, err := r.native.db.PreflightActivityTargets(ctx, r.facts)
	if err != nil {
		return nil, false, err
	}
	var maxOpenID *int64
	if value, ok := r.context.Get("activite_max_message_id"); ok && value.Kind == core.ValueInt { //nolint:misspell // key stored by Python
		maxOpenID = &value.Int
	}
	seen := append(store.ParseShownRefs(r.facts.SeenMessages), shown...)
	found, err := r.native.db.LocalActivity(ctx, store.LocalActivityRequest{Channel: r.source.Channel, Targets: targets,
		OpenedAt: r.facts.CreatedAt, MaxOpenID: maxOpenID, Seen: seen, Translator: tr})
	if err != nil {
		return nil, false, err
	}
	return core.RereadFromActivity(found, tr.Prog), true, nil
}

// checkMoved reads the conversation again, then the local database, and refuses when messages arrived since the
// pre-flight was opened (`controle_bouge`). Messages shown are noted before the refusal: the next confirmation passes.
func (r *messageRun) checkMoved(connector core.ConnectorRead) (int, bool) {
	split, state, err := r.rereadChat(connector)
	if err != nil {
		return r.failStore(err), true
	}
	shown := make([]string, 0, len(split.New)+len(split.Owner))
	for _, m := range append(slices.Clone(split.New), split.Owner...) {
		if m.Ref != "" {
			shown = append(shown, m.Ref)
		}
	}
	local, localActive, err := r.localActivity(shown)
	if err != nil {
		return r.failStore(err), true
	}
	tr := r.native.rt.tr
	outcome := core.EvaluateMoved(core.MovedCheck{Reread: state, AutoMode: r.mode.Send == core.SendAuto,
		ToReconfirm: r.facts.ToReconfirm, Unchecked: state == core.RereadNotNeeded && !localActive,
		NewMessages: append(slices.Clone(split.New), local...), OwnerMessages: split.Owner}, r.native.rt.loc, tr)
	if outcome.Decision != core.MovedShow && outcome.Decision != core.MovedNewPreflight {
		return 0, false
	}
	if outcome.Decision == core.MovedShow {
		noted := make([]string, 0, len(split.New)+len(local))
		for _, m := range append(slices.Clone(split.New), local...) {
			noted = append(noted, m.Ref)
		}
		if err := r.native.db.NoteShown(context.Background(), r.facts.ID, store.ParseShownRefs(r.facts.SeenMessages), noted,
			nowISO(r.native)); err != nil {
			return r.failStore(err), true
		}
	}
	return r.fail(core.NewRefusals(outcome.Refusals...)), true
}

// confirmMembers re-reads and seals group chat members (`membres_a_confirmer`, `lire_membres_groupe`), updating the
// stored context even when unreadable (matching Python's non-blocking behavior at confirmation).
func (r *messageRun) confirmMembers(connector core.ConnectorRead) (core.GroupMembersOutcome, bool, int, bool) {
	ctx, tr := context.Background(), r.native.rt.tr
	guarded, err := r.native.db.HasExactMembersGuard(ctx, r.source.Channel.ID)
	if err != nil {
		return core.GroupMembersOutcome{}, false, r.failStore(err), true
	}
	if !core.ShouldConfirmMembers(r.facts.Action, r.source.Channel.Type, r.source.Channel.Ref, true, guarded) {
		return core.GroupMembersOutcome{}, false, 0, false
	}
	rawMembers, readErr := connector.ChatMembers(ctx, r.source.Channel.Ref)
	var labels []string
	if readErr != nil {
		var ext *core.ConnectorError
		if !errors.As(readErr, &ext) {
			return core.GroupMembersOutcome{}, false, r.failStore(readErr), true
		}
		r.warnings = append(r.warnings, tr.T("msg.services_preflight.members_not_read", core.StringParam("erreur", ext.Error())))
	} else {
		labels = core.MemberLabels(rawMembers)
	}
	outcome := core.ConfirmGroupMembers(core.ContextStringList(r.context, "membres_chat"), labels, tr) //nolint:misspell // stored key shared with Python
	if len(outcome.Confirmed) > 0 {
		if outcome.Warning != "" {
			r.warnings = append(r.warnings, outcome.Warning)
		}
		r.context.Set("membres_chat", stringListValue(outcome.Confirmed))         //nolint:misspell // stored key shared with Python
		r.context.Set("empreinte_membres", core.StringValue(outcome.Fingerprint)) //nolint:misspell // stored key shared with Python
	} else {
		r.context.Set("membres_chat", core.NullValue()) //nolint:misspell // stored key shared with Python
		r.context.Delete("empreinte_membres")           //nolint:misspell // stored key shared with Python
	}
	return outcome, true, 0, false
}

// bind writes the confirmation and answers it (`cmd_confirmer`). The write is one transaction; the pre-flight another
// call used meanwhile is a refusal. A message without image seals none; a reaction keeps `pieces_jointes` untouched.
func (r *messageRun) bind(text string, content core.ContentOutcome, rendering core.MessageRendering, tone store.ToneResult,
	toneFound bool, members core.GroupMembersOutcome, membersConfirmed bool) int {
	ctx, tr := context.Background(), r.native.rt.tr
	seal := core.SealText(text)
	if seal == "" {
		return r.failStore(errors.New("pre-flight " + core.FormatPreflightReference(r.facts.ID) + ": the text cannot be sealed"))
	}
	contextJSON, err := core.PythonJSON(core.ObjectValue(r.context))
	if err != nil {
		return r.failStore(err)
	}
	isMessage := r.facts.Action == core.PreflightActionMessage
	done, err := r.native.db.BindPreflight(ctx, store.PreflightBinding{ID: r.facts.ID, Text: text, Seal: seal,
		Now: nowISO(r.native), Context: contextJSON, ClearImages: isMessage})
	if err != nil {
		return r.failStore(err)
	}
	if !done {
		return r.fail(core.PreflightAlreadyConsumed(tr))
	}
	reference := core.FormatPreflightReference(r.facts.ID)
	fields := slices.Clone(rendering.Fields)
	if membersConfirmed {
		membersValue := core.NullValue()
		if len(members.Confirmed) > 0 {
			membersValue = stringListValue(members.Confirmed)
		}
		fields = append(fields, fld("membres_confirmes", membersValue)) //nolint:misspell // internal key, translated at the boundary
	}
	if toneFound {
		fields = append(fields, fld("tone_check", tone.Value))
	}
	if isMessage {
		fields = append(fields, fld("content_check", content.Findings))
		if len(content.Used) > 0 {
			fields = append(fields, fld("content_overrides", stringListValue(content.Used)))
		}
	}
	next := core.ConfirmedNext(reference, tr)
	if r.facts.Action == core.PreflightActionReaction {
		next = core.ConfirmedReactionNext(r.facts.MessageID, reference, tr)
	}
	fields = append(fields,
		fld("reference", core.StringValue(reference)),
		fld("etat", core.StringValue(core.PreflightStateConfirmed)),                      //nolint:misspell // internal key, translated at the boundary
		fld("expire_paris", core.StringValue(localInstant(r.facts.ExpiresAt, r.native))), //nolint:misspell // internal key, translated at the boundary
		fld("texte_sha256", core.StringValue(seal)),                                      //nolint:misspell // internal key, translated at the boundary
		fld("taille", core.IntValue(int64(utf8.RuneCountInString(text)))),                //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(r.facts.Action)),
		fld("suite", core.StringValue(next)), //nolint:misspell // internal key, translated at the boundary
	)
	if rendering.Warning != "" {
		r.warnings = append(r.warnings, rendering.Warning)
	}
	return succeed(r.native, r.internal, objectOf(fields...), r.warnings, r.wantJSON, r.stdout, r.stderr)
}
