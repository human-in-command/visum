// What a send that went out answers (ported from the end of `cmd_envoyer` in `assistant/services_envoi.py`, with
// `construire_rappel_envoi` of `assistant/noyau/qualification.py` for the reminder). Pure: the report owed to the
// owner after an automatic send and where it went (send_report.go), and the answer of the send, the answer of its dry
// run completed with the proof of the write.

//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

// SendReport is the report owed after an automatic send (`compte_rendu`): the phase, whether a report goes after each
// send and whether it waits for the daily point. Reason says why the owner gets none, "" otherwise.
type SendReport struct {
	Phase     string
	AfterEach bool
	Daily     bool
	Reason    string
	Sent      *SentReport // where the report went, nil when it did not go
	Error     string      // why the report did not go, "" when it went or was not posted
	Relay     bool        // relayed to the agent in command or none mode: no chat was tried, nothing failed
	Text      string      // the report text the agent passes on to the owner, when Relay is set
}

// PlanSendReport is the report of a send, nil for a send the owner validated. post says the report goes right after
// the send (an automatic send reported after each, without `--no-bridge`). In the owner's notes chat the owner reads
// the send live, and gets no report.
func PlanSendReport(autoWay bool, phase, supervision, channelType string, noBridge bool,
	tr *Translator) (report *SendReport, post bool) {
	if !autoWay {
		return nil, false
	}
	rules := PhaseReportsFor(phase, supervision)
	report = &SendReport{Phase: phase, AfterEach: rules.AfterEach, Daily: rules.Daily}
	if channelType == ChannelNotes {
		report.AfterEach, report.Daily = false, false
		report.Reason = tr.T("msg.services_envoi.notes_owner_reads_live")
	}
	return report, report.AfterEach && !noBridge
}

// CodeSendReportRequired is the public code of a send whose mandate requires a report after each send and that asked
// to drop it (`--no-bridge`).
const CodeSendReportRequired = "send_report_required"

// RequireSendReport refuses `--no-bridge` on a send whose report is due right after it: the owner chose that
// supervision, the agent it supervises cannot switch it off. nil when no report is due (a send the owner validated,
// a report at the checkpoint, none, or the owner's notes chat) or when the report is not dropped. Pure.
func RequireSendReport(report *SendReport, noBridge bool, tr *Translator) error {
	if report == nil || !report.AfterEach || !noBridge {
		return nil
	}
	return NewRefusals(Refusal{Code: CodeSendReportRequired, Rule: tr.T("regle.compte_rendu_envoi"),
		Reason: tr.T("refus.envoi.compte_rendu_obligatoire")})
}

// SendReportValue is the report as the answer gives it, null for a send without one: where it went when it went
// (`canal_fil` and `canal_msg` over the bridge, `notes_envoi` in the notes chat), or why it did not.
func SendReportValue(report *SendReport) Value {
	if report == nil {
		return NullValue()
	}
	obj := NewOrderedObject(Field{Key: "phase", Value: StringValue(report.Phase)},
		Field{Key: "apres_chaque", Value: BoolValue(report.AfterEach)},
		Field{Key: "quotidien", Value: BoolValue(report.Daily)},
		Field{Key: "envoye", Value: BoolValue(report.Sent != nil)})
	if report.Reason != "" {
		obj.Set("raison", StringValue(report.Reason))
	}
	if report.Relay {
		obj.Set("relais", BoolValue(true))
		obj.Set("texte", StringValue(report.Text))
	}
	switch sent := report.Sent; {
	case sent != nil && sent.Bridge:
		obj.Set("canal_fil", IntValue(sent.Thread))
		obj.Set("canal_msg", sent.Message)
	case sent != nil:
		obj.Set("notes_envoi", IntValue(sent.NotesSendID))
	case report.Error != "":
		obj.Set("erreur", StringValue(report.Error))
	}
	return ObjectValue(obj)
}

// QualificationReminderValue is the reminder of what a send still owes, as the answer gives it
// (`qualification_differee`): the sentence, the contacts and the topics when there are any, then the commands.
func QualificationReminderValue(owed *OwedQualifications) Value {
	if owed == nil {
		return NullValue()
	}
	obj := NewOrderedObject(Field{Key: "rappel", Value: StringValue(owed.Reminder)})
	if len(owed.Contacts) > 0 {
		contacts := make([]Value, len(owed.Contacts))
		for i, c := range owed.Contacts {
			entry := NewOrderedObject(Field{Key: "nom", Value: StringValue(c.Name)},
				Field{Key: "identifiant", Value: StringValue(c.Identifier)})
			if c.PersonID != nil {
				entry.Set("personne_id", IntValue(*c.PersonID))
			}
			entry.Set("occurrences", IntValue(int64(c.Sends)))
			entry.Set("repeated", BoolValue(c.Repeated))
			contacts[i] = ObjectValue(entry)
		}
		obj.Set("contacts", ListValue(contacts))
	}
	if len(owed.Topics) > 0 {
		topics := make([]Value, len(owed.Topics))
		for i, t := range owed.Topics {
			topics[i] = ObjectValue(NewOrderedObject(Field{Key: "nom", Value: StringValue(t.Name)},
				Field{Key: "identifiant", Value: StringValue(t.Identifier)}))
		}
		obj.Set("sujets", ListValue(topics))
	}
	commands := make([]Value, len(owed.NextCommands))
	for i, command := range owed.NextCommands {
		commands[i] = StringValue(command)
	}
	obj.Set("commandes_suivantes", ListValue(commands))
	return ObjectValue(obj)
}

// SendDone is what a send that went out adds to the answer of its dry run. MessageRef is "" and Status 0 when the
// connector gave none. Commitment says the pre-flight declared a commitment; MessageID names the message answered.
// MemoryPrompts is nil when nothing is prompted.
type SendDone struct {
	SendID        int64
	ProposalID    int64
	MessageID     int64
	MessageRef    string
	Status        int
	Approval      string
	Journal       string
	Report        *SendReport
	HTML          *string
	Commitment    bool
	ClosedIDs     []int64
	Deferred      *OwedQualifications
	MemoryPrompts *OrderedObject
	ImagesCheck   *Value // the images read back in the posted message, nil for a send without image
}

// SendDoneValue is the answer of a send that went out, in Python's key order: the answer of the dry run, then the
// proof of the write, and what follows it when there is any.
func SendDoneValue(summary SendSummary, done SendDone, tr *Translator) Value {
	out := SendSummaryValue(summary, tr).Object
	ref, status, html := NullValue(), NullValue(), NullValue()
	if done.MessageRef != "" {
		ref = StringValue(done.MessageRef)
	}
	if done.Status != 0 {
		status = IntValue(int64(done.Status))
	}
	if done.HTML != nil {
		html = StringValue(*done.HTML)
	}
	for _, f := range []Field{{Key: "envoye", Value: BoolValue(true)}, {Key: "envoi_id", Value: IntValue(done.SendID)},
		{Key: "proposition_id", Value: IntValue(done.ProposalID)}, {Key: "ref_message", Value: ref},
		{Key: "http", Value: status}, {Key: "message_statut", Value: StringValue("envoye")},
		{Key: "parole", Value: StringValue(done.Approval)}, {Key: "journal", Value: StringValue(done.Journal)},
		{Key: "compte_rendu", Value: SendReportValue(done.Report)}, {Key: "html", Value: html}} {
		out.Set(f.Key, f.Value)
	}
	if done.Commitment {
		out.Set("a_noter", StringValue(tr.M("msg.services_suite.after_commitment", IntParam("id", done.MessageID))))
	}
	if done.ImagesCheck != nil {
		out.Set("controle_images", *done.ImagesCheck)
	}
	if len(done.ClosedIDs) > 0 {
		closed := make([]Value, len(done.ClosedIDs))
		for i, id := range done.ClosedIDs {
			closed[i] = IntValue(id)
		}
		out.Set("messages_clos_rafale", ListValue(closed))
	}
	if done.Deferred != nil {
		out.Set("qualification_differee", QualificationReminderValue(done.Deferred))
	}
	if done.MemoryPrompts != nil {
		out.Set("memory_prompts", ObjectValue(*done.MemoryPrompts))
	}
	return ObjectValue(out)
}

// PostedImagesCheck is what a send with images says of the posted message (`relecture_images`): the images declared,
// the ones the source shows (null when it was not read again), and the gap, which is also a warning ("" without gap).
// Nothing is ever sent again.
func PostedImagesCheck(declared int, hosted *int, tr *Translator) (Value, string) {
	gap := PostedImagesGap(declared, hosted, tr)
	seen, told := NullValue(), NullValue()
	if hosted != nil {
		seen = IntValue(int64(*hosted))
	}
	if gap != "" {
		told = StringValue(gap)
	}
	return ObjectValue(NewOrderedObject(Field{Key: "declarees", Value: IntValue(int64(declared))},
		Field{Key: "hebergees", Value: seen}, Field{Key: "ecart", Value: told})), gap
}
