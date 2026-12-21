// The native `send` (ported from `cmd_envoyer` of `assistant/services_envoi.py`), its first half: the checks of the
// command line, what the send answers, the source that answers for its conversation, then every guardrail and the
// answer of `--dry-run`. Go answers where it can write: the chat connectors routed by the channel, Microsoft 365 and
// the mail connectors when they are the active connector, and the demo connector of a trial database. A first message
// (`--person`, or a proposal without an original message) is read by write_send_first.go; the creation of its
// conversation and any other connector are Python's whole, and so is a dry run whose switch of mark needs a verified
// approval (write_send_mark.go). A real send that every guardrail lets through is delivered by write_send_deliver.go.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// sendConnectors are the systems whose sends Go answers through the account of the channel: the chat connectors
// routed by the channel (`ENVOI_PAR_CANAL`), and the demo connector of a trial database.
var sendConnectors = []string{gmessages.Name, smsgateway.Name, whatsapp.Name, demo.Name}

// sendThroughActive are the systems whose sends go through the active connector, without an account
// (`connecteur_du_canal` without `ENVOI_PAR_CANAL`): Go answers only when the channel is of the active system, as
// Python refuses any other (`canal_non_gere`). The mail connectors answer only for a mail conversation.
var sendThroughActive = []string{m365.Name, gmail.Name, imap.Name}

// sendMarks are the marks `--mark` accepts, as stored.
var sendMarks = []string{core.MarkMarquee, "ninja"}

// sendDecl is the native `send [--proposal ID | --message ID --text ...] [--preflight PF-N] [--dry-run]`.
func sendDecl() verbDecl {
	return verbDecl{
		internal: "envoyer",
		decl: commandDecl{
			options: []optDecl{
				{flag: "--proposal", dest: "proposition", kind: optInt},
				{flag: "--message", dest: "message", kind: optInt},
				{flag: "--person", dest: "personne", kind: optAppendText},
				{flag: "--account", dest: "compte", kind: optText},
				{flag: "--text", dest: "texte", kind: optText},
				{flag: "--file", dest: "fichier", kind: optText},
				{flag: "--mark", dest: "marque", kind: optChoice, choices: sendMarks},
				{flag: "--approval", dest: "parole", kind: optText},
				{flag: "--subject", dest: "objet", kind: optText},
				{flag: "--inline", dest: "inline", kind: optAppendText},
				{flag: "--preflight", dest: "preflight", kind: optText},
				{flag: "--dry-run", dest: "simuler", kind: optFlag},
				{flag: "--no-bridge", dest: "sans_pont", kind: optFlag},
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
	first     *firstSend            // a first message, nil for a reply
	verify    string
	simulated bool
}

func (r *sendRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *sendRun) failUsage(reason string) int {
	return failUsage(r.native, r.internal, reason, r.wantJSON, r.stdout, r.stderr)
}

func (r *sendRun) python() int { return handToPython(r.native, r.v, r.stdout, r.stderr) }

// sendVerb answers `send`. What Go never answers is handed over before anything is read.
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
	if code, done := r.readTarget(ctx); done {
		return code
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

// chooseSource decides whether Go answers for the conversation (`connecteur_du_canal`), opens its connector, and
// reads the pre-flight given. Anything Go does not answer for is handed to Python before the mode is locked.
func (r *sendRun) chooseSource(ctx context.Context) (int, bool) {
	channelID := cmdMustInt(r.target.Channel, "id")
	source, err := resolveMessageSource(ctx, r.native, store.PreflightFacts{ChannelID: &channelID})
	if err != nil {
		return r.failUsage(err.Error()), true
	}
	channelType := cmdRowString(r.target.Channel, "type")
	if !r.sendable(source, channelType) || core.SendTargetKind(channelType, false) == "" || r.firstHandOver(source) {
		return r.python(), true
	}
	r.source = source
	if r.reader, err = openMessageConnector(r.native, source); err != nil {
		return r.python(), true
	}
	r.connector, r.account = r.reader, source.Account
	if slices.Contains(sendThroughActive, source.Provider) {
		if r.connector, err = openNamedConnector(r.native, source.Provider, nil); err != nil {
			return r.python(), true
		}
		r.account = nil
	}
	if r.verify, err = core.ApprovalVerifyMode(r.native.conf.Opt("approval", "verify"), r.native.rt.tr); err != nil {
		return r.fail(err), true
	}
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
		return r.python(), true
	}
	if facts.ChannelID == nil || *facts.ChannelID != channelID {
		return r.python(), true
	}
	if _, ok := core.ParseMailFilesJSON(facts.Attachments); !ok {
		return r.python(), true
	}
	if _, _, ok := core.ParseConfirmContext(facts.Context); !ok {
		return r.python(), true
	}
	r.declared = &facts
	return 0, false
}

// sendable says whether Go sends through this source: a chat connector routed by the channel, or the active connector
// when it is the system of the channel (Microsoft 365, or a mail connector for a mail conversation).
func (r *sendRun) sendable(source messageSource, channelType string) bool {
	if !slices.Contains(sendThroughActive, source.Provider) {
		return source.Native && slices.Contains(sendConnectors, source.Provider)
	}
	if source.Provider != activeSystemOf(r.native.conf) {
		return false
	}
	if source.Provider == m365.Name {
		return source.Native
	}
	return source.MailNative && channelType == core.ChannelMail
}

// intField reads a nullable integer column of a row, nil when it is NULL or absent.
func intField(row map[string]any, key string) *int64 {
	if v, ok := row[key].(int64); ok {
		return &v
	}
	return nil
}
