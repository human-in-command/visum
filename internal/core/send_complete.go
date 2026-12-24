//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

// Reason is why the owner gets none, "" otherwise.
type SendReport struct {
	Phase     string
	AfterEach bool
	Daily     bool
	Reason    string
	Sent      *SentReport // where the report went, nil when it did not go
	Error     string      // why the report did not go, "" when it went or was not posted
	Relay     bool        // relayed to the agent in command or none mode: no chat was tried, nothing failed
	Text      string
}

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

const CodeSendReportRequired = "send_report_required"

// The agent under supervision cannot drop a report the owner required.
// nil when no report is due or the report is not dropped.
func RequireSendReport(report *SendReport, noBridge bool, tr *Translator) error {
	if report == nil || !report.AfterEach || !noBridge {
		return nil
	}
	return NewRefusals(Refusal{Code: CodeSendReportRequired, Rule: tr.T("regle.compte_rendu_envoi"),
		Reason: tr.T("refus.envoi.compte_rendu_obligatoire")})
}

// null in the answer for a send without a report.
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

// MessageRef is "" and Status 0 when the connector gave none.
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
	ImagesCheck   *Value // nil for a send without image
}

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

// Nothing is ever sent again. The gap is also a warning; "" without a gap.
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
