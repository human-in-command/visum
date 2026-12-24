// The native `send` (ported from `cmd_envoyer` of `assistant/services_envoi.py`), its first half: the checks of the
// command line, what the send answers, the source that answers for its conversation, then every guardrail and the
// answer of `--dry-run`. A first message (`--person`, or a proposal without an original message) is read by
// write_send_first.go. A real send that every guardrail lets through is delivered by write_send_deliver.go.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// routedSendConnectors are the connectors whose sends route through the channel's account (`ENVOI_PAR_CANAL`).
var routedSendConnectors = core.RoutedSendConnectors

// sendMarks are the marks `--mark` accepts, as stored.
var sendMarks = []string{core.MarkMarquee, "ninja"}

// sendDecl is the native `send [--proposal ID | --message ID --text ... | --preflight PF-N] [--dry-run]`.
func sendDecl() verbDecl {
	return verbDecl{
		internal: "envoyer",
		decl: commandDecl{
			options: []optDecl{
				{flag: "--proposal", dest: "proposition", kind: optInt, help: "arg.proposition"},
				{flag: "--message", dest: "message", kind: optInt, help: "arg.message"},
				{flag: "--person", dest: "personne", kind: optAppendText, help: "arg.envoyer.personne"},
				{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},
				{flag: "--text", dest: "texte", kind: optText, help: "arg.texte"},
				{flag: "--file", dest: "fichier", kind: optText, help: "arg.envoyer.fichier"},
				{flag: "--mark", dest: "marque", kind: optChoice, choices: sendMarks, help: "arg.marque"},
				{flag: "--approval", dest: "parole", kind: optText, help: "arg.envoyer.parole"},
				{flag: "--subject", dest: "objet", kind: optText, help: "arg.envoyer.objet"},
				{flag: "--inline", dest: "inline", kind: optAppendText, help: "arg.envoyer.inline", metavar: "NAME=PATH"},
				{flag: "--preflight", dest: "preflight", kind: optText, help: "arg.envoyer.preflight"},
				{flag: "--dry-run", dest: "simuler", kind: optFlag, help: "arg.simuler"},
				{flag: "--no-bridge", dest: "sans_pont", kind: optFlag, help: "arg.sans-pont"},
			},
		},
		native: sendVerb,
	}
}

// sendRun is one native `send`, from its command line to its answer.
type sendRun struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	warnings []string

	target    store.SendTarget
	text      string
	source    messageSource
	connector core.ConnectorRead    // the connector that sends, and reads the members (`connecteur_du_canal`)
	reader    core.ConnectorRead    // the connector that reads the conversation again, at the channel's account
	account   *core.Compte          // the account the send goes through, nil for the active connector's own
	declared  *store.PreflightFacts // the pre-flight given, nil when none was given or found
	sealed    *store.PreflightFacts // the same, read with the target for the text it sealed
	fromSeal  bool                  // the target of the send is the pre-flight's own: nothing else names it
	first     *firstSend            // a first message, nil for a reply
	routed    bool                  // whether the opened connector sends for this channel's system
	verify    string
	seal      core.TargetSeal // of a send the seal lets pass
	simulated bool
}

func (r *sendRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *sendRun) failUsage(reason string) int {
	return failUsage(r.native, r.internal, reason, r.wantJSON, r.stdout, r.stderr)
}

// sendVerb answers `send`.
func sendVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	run := &sendRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		simulated: v.flag("simuler")}
	return run.execute(context.Background())
}

// optionalID is an integer option as Python reads it: absent, or zero, is no id.
func (r *sendRun) optionalID(dest string) (int64, bool) {
	id, ok := r.v.intValue(dest)
	return id, ok && id != 0
}

func (r *sendRun) execute(ctx context.Context) int {
	given := r.v.text("texte")
	if code, done := r.readTarget(ctx); done {
		return code
	}
	if err := r.useSealedBytes(given); err != nil {
		return r.fail(err)
	}
	if err := r.sealedGate(ctx); err != nil {
		return r.fail(err)
	}
	if code, done := r.chooseSource(ctx); done {
		return code
	}
	return r.check(ctx)
}

// readTarget checks the command line in Python's order and reads the proposal or the message the send answers.
func (r *sendRun) readTarget(ctx context.Context) (int, bool) {
	tr := r.native.rt.tr
	proposalID, hasProposal := r.optionalID("proposition")
	messageID, hasMessage := r.optionalID("message")
	person := len(r.v.all("personne")) > 0
	if r.v.has("preflight") {
		facts, err := r.native.db.PreflightFactsOf(ctx, r.v.text("preflight"))
		switch {
		case err == nil:
			r.sealed = &facts
		case !errors.Is(err, store.ErrPreflightNotFound):
			return r.failUsage(err.Error()), true
		}
		r.fromSeal = !person && !hasProposal && !hasMessage
	}
	if r.fromSeal {
		if r.sealed == nil {
			return failCode(r.native, r.internal, "preflight_introuvable",
				preflightNotFoundReason(r.native, r.v.text("preflight")), r.wantJSON, r.stdout, r.stderr), true
		}
		if err := r.checkSealedTarget(); err != nil {
			return r.fail(err), true
		}
		delete(r.v.texts, "texte") // the paths below name no text of their own; useSealedBytes puts it back
		stored, _, _ := core.ParseConfirmContext(r.sealed.Context)
		switch bound, ok := core.BoundProposalOf(stored); {
		case ok:
			proposalID, hasProposal = bound.ID, true
		case r.sealed.MessageID != nil:
			messageID, hasMessage = *r.sealed.MessageID, true
		default:
			return r.readSealedChannel(ctx)
		}
	}
	if person && hasMessage {
		return r.failUsage(tr.T("msg.services_envoi.person_or_message")), true
	}
	if person && !hasProposal {
		return r.readPersonTarget(ctx)
	}
	if hasProposal && !hasMessage {
		proposal, err := r.native.db.SendProposalOf(ctx, proposalID)
		if err != nil {
			return r.lookupFailure(err, proposalID), true
		}
		if intField(proposal, "message_id") == nil {
			return r.readProposalFirst(ctx, proposal)
		}
		r.target.Proposal = proposal
	}
	if hasProposal == hasMessage || person {
		id := core.Param{Key: "id"}
		if given, ok := r.v.intValue("proposition"); ok {
			id = core.IntParam("id", given)
		}
		return r.failUsage(tr.T("msg.services_envoi.send_exactly_one", id)), true
	}
	if r.v.text("fichier") != "" {
		return r.failUsage(tr.T("msg.services_envoi.file_only_with_person")), true
	}
	if hasProposal {
		if r.v.text("texte") != "" {
			return r.failUsage(tr.T("msg.services_envoi.text_only_with_message")), true
		}
		messageID = *intField(r.target.Proposal, "message_id")
	}
	var err error
	if r.target.Message, r.target.Channel, err = r.native.db.ProposeMessage(ctx, messageID); err != nil {
		return r.lookupFailure(err, messageID), true
	}
	raw := r.v.text("texte")
	if raw == "" && r.sealed != nil {
		raw = r.sealed.ConfirmedText
	}
	if hasProposal {
		if r.target.Answer, r.target.Approval, err = r.native.db.SendAnswerOf(ctx, proposalID); err != nil {
			return r.failUsage(err.Error()), true
		}
		raw = cmdRowString(r.target.Answer, "texte_final")
		if raw == "" {
			raw = cmdRowString(r.target.Proposal, "texte")
		}
	}
	text := core.RegisterNoteText(raw)
	if text == nil {
		return r.failUsage(tr.T("msg.services_envoi.empty_text")), true
	}
	r.text = *text
	if _, err := core.CheckInlineMarkers(r.text, r.v.all("inline"), tr); err != nil {
		return r.fail(err), true
	}
	return 0, false
}

// checkSealedTarget refuses a pre-flight that cannot say alone what to send: one that sealed no text yet, or one of
// another write than a message.
func (r *sendRun) checkSealedTarget() error {
	tr := r.native.rt.tr
	if r.sealed.ConfirmedText == "" {
		return core.NewRefusals(core.Refusal{Code: core.CodePreflightNotConfirmed, Rule: tr.T("regle.preflight"),
			Reason: tr.T("preflight.non_confirme", core.StringParam("etat", r.sealed.State))})
	}
	action := r.sealed.Action
	if action == core.PreflightActionMessage || (action == core.PreflightActionMail && r.sealed.MailOperation == "") {
		return nil
	}
	return core.NewRefusals(core.Refusal{Code: core.CodePreflightActionDifferent, Rule: tr.T("regle.preflight"),
		Reason: tr.T("preflight.action_differente", core.StringParam("attendu", action), //nolint:misspell // catalogue param
			core.StringParam("recu", core.PreflightActionMessage))})
}

// readSealedChannel reads a first message from the conversation of the pre-flight, when it answers no message and no
// proposal.
func (r *sendRun) readSealedChannel(ctx context.Context) (int, bool) {
	if r.v.text("fichier") != "" || r.sealed.ChannelID == nil {
		return r.failUsage(r.native.rt.tr.T("msg.services_envoi.file_only_with_person")), true
	}
	channel, err := r.native.db.ChannelRowByID(ctx, *r.sealed.ChannelID)
	if err != nil {
		return r.failUsage(err.Error()), true
	}
	people, err := r.native.db.FirstSendPeopleOf(ctx, channel, r.native.rt.tr)
	if err != nil {
		return r.fail(err), true
	}
	r.target.Channel = channel
	r.first = newFirstSend(channel, people)
	return r.firstText(r.sealed.ConfirmedText)
}

// useSealedBytes makes a send under a pre-flight carry the bytes that were sealed, whichever way the text was given.
// A proposal named on the command line brings its own text, sealed or not.
func (r *sendRun) useSealedBytes(given string) error {
	if r.sealed == nil || r.sealed.ConfirmedText == "" {
		return nil
	}
	if !r.fromSeal && given == "" {
		given = r.text
	}
	text := core.RegisterNoteText(core.SendBytes(given, r.sealed.ConfirmedText, r.sealed.TextSeal))
	if text != nil && core.SealText(*text) == r.sealed.TextSeal {
		r.text = core.SealedText(*text)
	} else if r.fromSeal && text != nil {
		r.text = *text
	}
	_, err := core.CheckInlineMarkers(r.text, r.v.all("inline"), r.native.rt.tr)
	return err
}

// lookupFailure answers a proposal or a message that is not there, and any other failure of the database.
func (r *sendRun) lookupFailure(err error, id int64) int {
	tr := r.native.rt.tr
	switch {
	case errors.Is(err, store.ErrProposalNotFound):
		return failCode(r.native, r.internal, "proposition_introuvable",
			tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", id)), r.wantJSON, r.stdout, r.stderr)
	case errors.Is(err, store.ErrMessageNotFound):
		return failCode(r.native, r.internal, "message_introuvable",
			tr.T("msg.services_envoi.message_not_found", core.IntParam("id", id)), r.wantJSON, r.stdout, r.stderr)
	default:
		return r.failUsage(err.Error())
	}
}

// chooseSource opens the connector that sends for the conversation (`connecteur_du_canal`) and reads the pre-flight
// given.
func (r *sendRun) chooseSource(ctx context.Context) (int, bool) {
	if _, err := readSpacesOrConfigError(r.native.conf); err != nil {
		return r.fail(err), true
	}
	if err := r.openSendConnectors(ctx); err != nil {
		return r.fail(err), true
	}
	if err := requireSendLevel(r.native, r.source.Account, r.source.Provider, cmdRowString(r.target.Channel, "type")); err != nil {
		return r.fail(err), true
	}
	var err error
	if r.verify, err = core.ApprovalVerifyMode(r.native.conf.Opt("approval", "verify"), r.native.rt.tr); err != nil {
		return r.fail(err), true
	}
	return r.loadDeclaredPreflight(ctx)
}

// openSendConnectors selects and opens the sending and reading connectors matching `connecteur_du_canal`:
// connectors with `ENVOI_PAR_CANAL` route by channel account; all others use the active connector.
func (r *sendRun) openSendConnectors(ctx context.Context) error {
	trialVal, _, err := r.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return err
	}
	trial := trialVal == "1"
	activeSys := activeSystemOf(r.native.conf)
	if trial {
		activeSys = demo.Name
	}
	if err := unusableConnector(r.native, activeSys, trial); err != nil {
		return err
	}
	channelID := cmdMustInt(r.target.Channel, "id")
	channel, err := r.native.db.PreflightChannelOf(ctx, channelID)
	if err != nil {
		return err
	}
	if channel == nil {
		return errors.New("send: channel not found")
	}
	// a key with a reach sends through the account of the conversation, never through a connector no account names,
	// whatever the connector (#794)
	byAccount := r.native.db.Reach() != nil && channel.AccountID != nil && channel.System == activeSys
	if !trial && (byAccount || slices.Contains(routedSendConnectors, channel.System)) {
		choice, err := resolveChannelSource(ctx, r.native, channel.System, channel.AccountID)
		if err != nil {
			return err
		}
		conn, err := openTrialConnector(ctx, r.native, choice.Provider, choice.Account)
		if err != nil {
			return err
		}
		r.routed = true
		r.connector, r.reader, r.account = conn, conn, choice.Account
		r.source = messageSource{Channel: *channel, Provider: choice.Provider, Native: true, Account: choice.Account}
		return nil
	}
	activeConn, err := openTrialConnector(ctx, r.native, activeSys, nil)
	if err != nil {
		return err
	}
	r.routed = channel.System == activeSys
	r.connector, r.reader, r.account = activeConn, activeConn, nil
	r.source = messageSource{Channel: *channel, Provider: activeSys, Native: true}
	if r.routed && !trial && activeSys != demo.Name {
		if choice, err := resolveChannelSource(ctx, r.native, activeSys, channel.AccountID); err == nil && choice.Account != nil {
			if reader, err := openTrialConnector(ctx, r.native, choice.Provider, choice.Account); err == nil {
				r.reader = reader
				r.source.Account = choice.Account
			}
		}
	}
	return nil
}

// loadDeclaredPreflight loads the `--preflight` row when given, refusing corrupt JSON natively.
func (r *sendRun) loadDeclaredPreflight(ctx context.Context) (int, bool) {
	if !r.v.has("preflight") {
		return 0, false
	}
	facts, err := r.native.db.PreflightFactsOf(ctx, r.v.text("preflight"))
	switch {
	case errors.Is(err, store.ErrPreflightNotFound):
		return 0, false
	case err != nil:
		return r.failUsage(err.Error()), true
	}
	if _, ok := core.ParsePreflightMode(facts.Mode); !ok {
		return r.failUsage("corrupt preflight mode"), true
	}
	if _, ok := core.ParseMailFilesJSON(facts.Attachments); !ok {
		return r.failUsage("corrupt preflight attachments"), true
	}
	if _, _, ok := core.ParseConfirmContext(facts.Context); !ok {
		return r.failUsage("corrupt preflight context"), true
	}
	r.declared = &facts
	return 0, false
}

// intField reads a nullable integer column of a row, nil when it is NULL or absent.
func intField(row map[string]any, key string) *int64 {
	if v, ok := row[key].(int64); ok {
		return &v
	}
	return nil
}
