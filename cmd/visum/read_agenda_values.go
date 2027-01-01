package main

import (
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func agendaDecisionValue(decision *store.AgendaDecisionLine) core.Value {
	if decision == nil {
		return core.NullValue()
	}
	return objectOf(
		fld("id", core.IntValue(decision.ID)),
		fld("decision", core.StringValue(decision.Decision)),
		fld("libelle", core.StringValue(decision.Label)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(decision.Source)),
		fld("raison", nullableTextValue(decision.Reason)),           //nolint:misspell // internal key, translated at the boundary
		fld("depuis_paris", nullableTextValue(decision.SinceLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("portee", core.StringValue(decision.Scope)),             //nolint:misspell // internal key, translated at the boundary
	)
}

func agendaEventBase(line store.AgendaEventLine) core.OrderedObject {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("sujet", nullableTextValue(line.Subject)),                 //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", nullableTextValue(line.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),            //nolint:misspell // internal key, translated at the boundary
		fld("toute_journee", core.BoolValue(line.AllDay)),             //nolint:misspell // internal key, translated at the boundary
		fld("organisateur", nullableTextValue(line.Organizer)),        //nolint:misspell // internal key, translated at the boundary
		fld("reponse_titulaire", nullableTextValue(line.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
		fld("montre_comme", nullableTextValue(line.ShownAs)),          //nolint:misspell // internal key, translated at the boundary
		fld("bloc", core.BoolValue(line.Block)),                       //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(line.Cancelled)),                 //nolint:misspell // internal key, translated at the boundary
		fld("decision", agendaDecisionValue(line.Decision)),
	)
	if line.AgendaName != nil && *line.AgendaName != "" {
		obj.Set("agenda", core.StringValue(*line.AgendaName)) //nolint:misspell // internal key, shared with Python
	}
	if line.AgendaID != nil && *line.AgendaID != "" {
		obj.Set("agenda_id", core.StringValue(*line.AgendaID))
	}
	return obj
}

func agendaListEventValue(line store.AgendaEventLine) core.Value {
	obj := agendaEventBase(line)
	if line.Space != nil {
		obj.Set(core.SectionSpace, core.StringValue(*line.Space)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Category != nil {
		obj.Set("categorie", core.StringValue(*line.Category)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Account != nil {
		obj.Set(core.SectionAccount, core.StringValue(*line.Account)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Connector != nil {
		obj.Set(core.SectionConnector, core.StringValue(*line.Connector)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Tool != nil {
		obj.Set("outil", core.StringValue(*line.Tool)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("en_conflit_avec", int64ListValue(line.ConflictsWith)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

func agendaConflictValue(line store.AgendaConflictLine) core.Value {
	events := make([]core.Value, 0, 2)
	for _, event := range line.Events {
		obj := agendaEventBase(event.AgendaEventLine)
		obj.Set("presents_importants", strListValue(event.ImportantAttendees)) //nolint:misspell // internal key, translated at the boundary
		events = append(events, core.ObjectValue(obj))
	}
	return objectOf(
		fld("debut_paris", nullableTextValue(line.StartLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),     //nolint:misspell // internal key, translated at the boundary
		fld("minutes", core.IntValue(int64(line.Minutes))),
		fld("evenements", core.ListValue(events)),                         //nolint:misspell // internal key, translated at the boundary
		fld("tranche_par_titulaire", core.BoolValue(line.DecidedByOwner)), //nolint:misspell // internal key, translated at the boundary
	)
}

func agendaConflictsValue(result store.AgendaConflictsResult) core.Value {
	values := make([]core.Value, len(result.Conflicts))
	for i, line := range result.Conflicts {
		values[i] = agendaConflictValue(line)
	}
	return objectOf(
		fld("du_paris", core.StringValue(result.FromLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("au_paris", core.StringValue(result.ToLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("sans_decision_du_titulaire", core.IntValue(int64(result.WithoutOwnerDecision))), //nolint:misspell // internal key, translated at the boundary
		fld("conflits", core.ListValue(values)),                                              //nolint:misspell // internal key, translated at the boundary
		fld("regle", core.StringValue(result.Rule)),                                          //nolint:misspell // internal key, translated at the boundary
	)
}

func agendaPendingValue(result store.AgendaPendingResult) core.Value {
	values := make([]core.Value, len(result.Invitations))
	for i, line := range result.Invitations {
		values[i] = agendaPendingLineValue(line)
	}
	return objectOf(
		fld("total", core.IntValue(int64(result.Total))),
		fld("invitations", core.ListValue(values)),
	)
}

func agendaPendingLineValue(line store.PendingInvitationLine) core.Value {
	obj := agendaEventBase(line.AgendaEventLine)
	obj.Set("organisateur_etiquettes", strListValue(line.OrganizerLabels)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("presents", core.IntValue(int64(line.Attendees)))              //nolint:misspell // internal key, translated at the boundary
	obj.Set("presents_importants", strListValue(line.ImportantAttendees))  //nolint:misspell // internal key, translated at the boundary
	conflicts := make([]core.Value, len(line.ConflictsWith))
	for i, ref := range line.ConflictsWith {
		conflicts[i] = objectOf(
			fld("id", core.IntValue(ref.ID)),
			fld("sujet", nullableTextValue(ref.Subject)),                 //nolint:misspell // internal key, translated at the boundary
			fld("reponse_titulaire", nullableTextValue(ref.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
			fld("minutes", core.IntValue(int64(ref.Minutes))),
		)
	}
	obj.Set("en_conflit_avec", core.ListValue(conflicts)) //nolint:misspell // internal key, translated at the boundary
	blocks := make([]core.Value, len(line.LinkedBlocks))
	for i, ref := range line.LinkedBlocks {
		blocks[i] = objectOf(
			fld("id", core.IntValue(ref.ID)),
			fld("sujet", nullableTextValue(ref.Subject)),          //nolint:misspell // internal key, translated at the boundary
			fld("debut_paris", nullableTextValue(ref.StartLocal)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("blocs_lies", core.ListValue(blocks)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

func agendaMorningValue(point store.AgendaMorningPointResult) core.Value {
	values := make([]core.Value, len(point.Conflicts.List))
	for i, line := range point.Conflicts.List {
		values[i] = agendaConflictValue(line)
	}
	conflicts := objectOf(
		fld("du_paris", nullableTextValue(point.Conflicts.FromLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("au_paris", nullableTextValue(point.Conflicts.ToLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(point.Conflicts.Total))),
		fld("sans_decision_du_titulaire", core.IntValue(int64(point.Conflicts.WithoutOwnerDecision))), //nolint:misspell // internal key, translated at the boundary
		fld("liste", core.ListValue(values)),                                                          //nolint:misspell // internal key, translated at the boundary
	)
	invitations := make([]core.Value, len(point.UnansweredInvitations.Invitations))
	for i, line := range point.UnansweredInvitations.Invitations {
		invitations[i] = agendaPendingLineValue(line)
	}
	return objectOf(
		fld("conflits", conflicts), //nolint:misspell // internal key, translated at the boundary
		fld("invitations_sans_reponse", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("total", core.IntValue(int64(point.UnansweredInvitations.Total))),
			fld("liste", core.ListValue(invitations)), //nolint:misspell // internal key, translated at the boundary
		)),
	)
}

func agendaDecisionFullValue(line store.AgendaDecisionFullLine) core.Value {
	var event = core.NullValue()
	if line.Event != nil {
		event = objectOf(
			fld("id", core.IntValue(line.Event.ID)),
			fld("sujet", nullableTextValue(line.Event.Subject)),          //nolint:misspell // internal key, translated at the boundary
			fld("debut_paris", nullableTextValue(line.Event.StartLocal)), //nolint:misspell // internal key, translated at the boundary
			fld("annule", core.BoolValue(line.Event.Cancelled)),          //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("decision", core.StringValue(line.Decision)),
		fld("libelle", core.StringValue(line.Label)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(line.Source)),
		fld("raison", nullableTextValue(line.Reason)),             //nolint:misspell // internal key, translated at the boundary
		fld("depuis_paris", nullableTextValue(line.SinceLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("portee", core.StringValue(line.Scope)),               //nolint:misspell // internal key, translated at the boundary
		fld("cle", core.StringValue(line.Key)),                    //nolint:misspell // internal key, translated at the boundary
		fld("en_cours", core.BoolValue(line.InProgress)),          //nolint:misspell // internal key, translated at the boundary
		fld("jusqu_au_paris", nullableTextValue(line.UntilLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("evenement", event),                                   //nolint:misspell // internal key, translated at the boundary
		fld("parole", ptrIntValue(line.Approval)),                 //nolint:misspell // internal key, translated at the boundary
	)
}

func agendaBlocksValue(result store.AgendaBlocksResult) core.Value {
	values := make([]core.Value, len(result.Blocks))
	for i, line := range result.Blocks {
		values[i] = agendaBlockValue(line)
	}
	return objectOf(
		fld("total", core.IntValue(int64(result.Total))),
		fld("a_proposer_au_retrait", core.IntValue(int64(result.ToProposeRemoval))),               //nolint:misspell // internal key, translated at the boundary
		fld("sans_invitation_officielle", core.IntValue(int64(result.WithoutOfficialInvitation))), //nolint:misspell // internal key, translated at the boundary
		fld("blocs", core.ListValue(values)),                                                      //nolint:misspell // internal key, translated at the boundary
		fld("regle", core.StringValue(result.Rule)),                                               //nolint:misspell // internal key, translated at the boundary
	)
}

func agendaBlockValue(line store.AgendaBlockLine) core.Value {
	links := make([]core.Value, len(line.Links))
	for i, link := range line.Links {
		links[i] = objectOf(
			fld("lien", core.IntValue(link.Link)),                                   //nolint:misspell // internal key, translated at the boundary
			fld("statut", core.StringValue(link.Status)),                            //nolint:misspell // internal key, translated at the boundary
			fld("retrait_propose_paris", nullableTextValue(link.RemovalProposedAt)), //nolint:misspell // internal key, translated at the boundary
			fld("retire_paris", nullableTextValue(link.RemovedAt)),                  //nolint:misspell // internal key, translated at the boundary
			fld("raison", nullableTextValue(link.Reason)),                           //nolint:misspell // internal key, translated at the boundary
			fld("invitation", objectOf( //nolint:misspell // internal key, shared with Python
				fld("id", core.IntValue(link.Invitation.ID)),
				fld("sujet", nullableTextValue(link.Invitation.Subject)),                 //nolint:misspell // internal key, translated at the boundary
				fld("debut_paris", nullableTextValue(link.Invitation.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
				fld("reponse_titulaire", nullableTextValue(link.Invitation.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
				fld("annule", core.BoolValue(link.Invitation.Cancelled)),                 //nolint:misspell // internal key, translated at the boundary
			)),
			fld("a_proposer_au_retrait", core.BoolValue(link.ToProposeRemoval)), //nolint:misspell // internal key, translated at the boundary
			fld("remarque", core.StringValue(link.Remark)),                      //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("sujet", nullableTextValue(line.Subject)),                       //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", nullableTextValue(line.StartLocal)),              //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),                  //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(line.Cancelled)),                       //nolint:misspell // internal key, translated at the boundary
		fld("liens", core.ListValue(links)),                                 //nolint:misspell // internal key, translated at the boundary
		fld("a_proposer_au_retrait", core.BoolValue(line.ToProposeRemoval)), //nolint:misspell // internal key, translated at the boundary
	)
	if line.WithoutOfficialInvitation {
		obj.Set("sans_invitation_officielle", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		candidates := make([]core.Value, len(line.CandidateInvitations))
		for i, candidate := range line.CandidateInvitations {
			candidates[i] = objectOf(
				fld("id", core.IntValue(candidate.ID)),
				fld("sujet", nullableTextValue(candidate.Subject)),                 //nolint:misspell // internal key, translated at the boundary
				fld("debut_paris", nullableTextValue(candidate.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
				fld("organisateur", nullableTextValue(candidate.Organizer)),        //nolint:misspell // internal key, translated at the boundary
				fld("reponse_titulaire", nullableTextValue(candidate.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("invitations_candidates", core.ListValue(candidates)) //nolint:misspell // internal key, shared with Python
	}
	return core.ObjectValue(obj)
}
