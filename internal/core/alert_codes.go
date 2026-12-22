// The alerts of a pre-flight and their public names. The alert list gathers an alert under its internal name (as stored:
// a pre-flight opened before an update still confirms), and the JSON output shows the public name and severity from
// `locales/alerts.json`, the single source of the public names, as `locales/errors.json` is for the errors. Every code the
// code emits is a constant of this file, so a test can check it against the catalogue. Pure.

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/human-in-command/visum"
)

// The internal names of the alerts, as stored and as the emitters list them. The public name is in the catalogue. The
// two exported ones are emitted by cmd/visum (the images of a message, the owner's reaction).
const (
	// AlertCodeCrossChannelActivity and AlertCodeStaleCollection are emitted by cmd/visum (the activity of the same
	// people in other channels, a stale local collection), exported for it.
	AlertCodeCrossChannelActivity      = "activite_externe"  //nolint:misspell // internal name, as stored
	AlertCodeStaleCollection           = "collecte_obsolete" //nolint:misspell // internal name, as stored
	alertCodeMailHorsTitulaire         = "mail_hors_titulaire"
	alertCodeModeJamais                = "mode_jamais"
	alertCodeModeInconnu               = "mode_inconnu"
	alertCodeAutoSuspendu              = "auto_suspendu"
	alertCodeSujetACadrer              = "sujet_a_cadrer"
	alertCodeCanalAGarde               = "canal_a_garde"
	alertCodeMarqueImposeeNotes        = "marque_imposee_notes"
	alertCodeDossierNeJamaisRelancer   = "dossier_ne_jamais_relancer"
	alertCodeValidationRequise         = "validation_requise"
	alertCodeDestinatairesIncoherents  = "destinataires_incoherents"
	alertCodeSujetNePasTraiter         = "sujet_ne_pas_traiter"
	alertCodeSujetTitulaireSeul        = "sujet_titulaire_seul"
	alertCodeSujetAgentDeProjet        = "sujet_agent_de_projet"
	alertCodeDeclaredTopicNotQualified = "declared_topic_not_qualified"
	alertCodeConfianceAQualifier       = "confiance_a_qualifier"
	alertCodeFaitsNonCertains          = "faits_non_certains"
	alertCodeStyleNonValide            = "style_non_valide"
	alertCodeStyleInconnu              = "style_inconnu"
	AlertCodeReactionDuTitulaire       = "reaction_du_titulaire"
	alertCodeEngagementAccordRequis    = "engagement_accord_requis"
	AlertCodeImagesMessage             = "images_message"
	alertCodeEngagement                = "engagement"
	alertCodePersonnesImportantes      = "personnes_importantes"
	alertCodeConflitEngage             = "conflit_engage" //nolint:misspell // internal name, as stored
	alertCodeConflitLeve               = "conflit_leve"   //nolint:misspell // internal name, as stored
	alertCodeEvenementAnnule           = "evenement_annule"
	alertCodeTitulaireOrganisateur     = "titulaire_organisateur"
	alertCodeEvenementBloc             = "evenement_bloc"
	alertCodePasUnBloc                 = "pas_un_bloc"
	alertCodeDecisionContraire         = "decision_contraire"
	alertCodeDecisionEnCours           = "decision_en_cours"
	alertCodeConvocation               = "convocation"
	alertCodeInvitesHorsDomaine        = "invites_hors_domaine"
	alertCodeSansLienTeams             = "sans_lien_teams"
	alertCodeBlocLie                   = "bloc_lie"
	alertCodeBlocLieAInvitation        = "bloc_lie_a_invitation"
	alertCodeCancelsForAttendees       = "cancels_for_attendees"
	alertCodeUpdatesForAttendees       = "updates_for_attendees"
)

// emittedAlertCodes lists every alert code core and cmd/visum emit: the test checks each one is in the catalogue.
var emittedAlertCodes = []string{
	AlertCodeCrossChannelActivity,
	AlertCodeStaleCollection,
	alertCodeMailHorsTitulaire,
	alertCodeModeJamais,
	alertCodeModeInconnu,
	alertCodeAutoSuspendu,
	alertCodeSujetACadrer,
	alertCodeCanalAGarde,
	alertCodeMarqueImposeeNotes,
	alertCodeDossierNeJamaisRelancer,
	alertCodeValidationRequise,
	alertCodeDestinatairesIncoherents,
	alertCodeSujetNePasTraiter,
	alertCodeSujetTitulaireSeul,
	alertCodeSujetAgentDeProjet,
	alertCodeDeclaredTopicNotQualified,
	alertCodeConfianceAQualifier,
	alertCodeFaitsNonCertains,
	alertCodeStyleNonValide,
	alertCodeStyleInconnu,
	AlertCodeReactionDuTitulaire,
	alertCodeEngagementAccordRequis,
	AlertCodeImagesMessage,
	alertCodeEngagement,
	alertCodePersonnesImportantes,
	alertCodeConflitEngage,
	alertCodeConflitLeve,
	alertCodeEvenementAnnule,
	alertCodeTitulaireOrganisateur,
	alertCodeEvenementBloc,
	alertCodePasUnBloc,
	alertCodeDecisionContraire,
	alertCodeDecisionEnCours,
	alertCodeConvocation,
	alertCodeInvitesHorsDomaine,
	alertCodeSansLienTeams,
	alertCodeBlocLie,
	alertCodeBlocLieAInvitation,
	alertCodeCancelsForAttendees,
	alertCodeUpdatesForAttendees,
}

// The severities of an alert as the pre-flight stores them, and their public names in the JSON output.
var alertSeverities = map[string]string{
	AlertBlocking:  "blocking",
	AlertAttention: "attention",
	AlertInfo:      "info",
}

// AlertCatalogue is `locales/alerts.json`: every alert of a pre-flight, with its public name, its severity and its meaning.
type AlertCatalogue struct {
	SchemaVersion int     `json:"schema_version"`
	Alerts        []Alert `json:"alerts"`
}

// Alert is one entry of the alert catalogue.
type Alert struct {
	Internal string `json:"internal"` // the name the alert is stored and emitted under
	Public   string `json:"code"`     // the public English code of the JSON output: stable, a published code is never renamed
	Severity string `json:"severity"` // the public severity: blocking, attention or info
	Meaning  string `json:"meaning"`  // one line: what the alert says
}

// alertSchemaVersion is the one schema of `alerts.json` this code reads.
const alertSchemaVersion = 1

// publicSeverities are the severities the catalogue may declare.
var publicSeverities = map[string]bool{"blocking": true, "attention": true, "info": true}

// LoadAlertCatalogue reads the alert catalogue and validates it: names in lower snake case, no name twice, a known
// severity. A binary built with a file that breaks one of these rules must not start. Pure.
func LoadAlertCatalogue(data []byte) (*AlertCatalogue, error) {
	c := new(AlertCatalogue)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("alert catalogue: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("alert catalogue: data after the end of the document")
	}
	if c.SchemaVersion != alertSchemaVersion {
		return nil, fmt.Errorf("alert catalogue: schema version %d, %d expected", c.SchemaVersion, alertSchemaVersion)
	}
	internals, publics := map[string]bool{}, map[string]bool{}
	for _, a := range c.Alerts {
		switch {
		case !namePattern.MatchString(a.Internal) || !namePattern.MatchString(a.Public):
			return nil, fmt.Errorf("alert catalogue: %q is not a lower snake case name", a.Public)
		case !publicSeverities[a.Severity] || a.Meaning == "":
			return nil, fmt.Errorf("alert catalogue: alert %q is not declared in full", a.Public)
		case internals[a.Internal]:
			return nil, fmt.Errorf("alert catalogue: internal name %q is declared twice", a.Internal)
		case publics[a.Public]:
			return nil, fmt.Errorf("alert catalogue: public code %q is declared twice", a.Public)
		}
		internals[a.Internal], publics[a.Public] = true, true
	}
	return c, nil
}

// alertCatalogue is the shared catalogue, read once from the file the root package embeds.
var alertCatalogue = mustLoadAlertCatalogue(visum.AlertsJSON)

// mustLoadAlertCatalogue gives the catalogue or panics: the file is part of the build.
func mustLoadAlertCatalogue(data []byte) *AlertCatalogue {
	c, err := LoadAlertCatalogue(data)
	if err != nil {
		panic(err)
	}
	return c
}

// AlertDocCatalogue is a copy of the shared alert catalogue, in the order of the file, for the reference page.
func AlertDocCatalogue() AlertCatalogue {
	return AlertCatalogue{SchemaVersion: alertCatalogue.SchemaVersion, Alerts: append([]Alert(nil), alertCatalogue.Alerts...)}
}

// PublicAlertCode is the public code of an alert, by its internal name. A name the catalogue does not know is left as
// written: the test that lists the emitted codes is the one that refuses it.
func PublicAlertCode(internal string) string {
	for _, a := range alertCatalogue.Alerts {
		if a.Internal == internal {
			return a.Public
		}
	}
	return internal
}

// PublicAlertSeverity is the public severity of an internal one (`bloquant` is `blocking`); an unknown one is left as
// written.
func PublicAlertSeverity(internal string) string {
	if public, ok := alertSeverities[internal]; ok {
		return public
	}
	return internal
}
