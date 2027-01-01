// Alerts are stored under their internal name: a pre-flight opened before an update still confirms.

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/human-in-command/visum"
)

const (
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
	alertCodeUnconfirmedReservedTopic  = "unconfirmed_reserved_topic"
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
	alertCodeReponseDejaPartie         = "reponse_deja_partie" //nolint:misspell // internal name, as stored
)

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
	alertCodeUnconfirmedReservedTopic,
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
	alertCodeReponseDejaPartie,
}

var alertSeverities = map[string]string{
	AlertBlocking:  "blocking",
	AlertAttention: "attention",
	AlertInfo:      "info",
}

type AlertCatalogue struct {
	SchemaVersion int     `json:"schema_version"`
	Alerts        []Alert `json:"alerts"`
}

type Alert struct {
	Internal string `json:"internal"`
	Public   string `json:"code"` // stable: a published code changes only in a new major version
	Severity string `json:"severity"`
	Meaning  string `json:"meaning"`
}

const alertSchemaVersion = 1

var publicSeverities = map[string]bool{"blocking": true, "attention": true, "info": true}

// Rejects non-snake-case or duplicate names and unknown severities: a binary must not start on such a file.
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

var alertCatalogue = mustLoadAlertCatalogue(visum.AlertsJSON)

// Panics: the file is part of the build.
func mustLoadAlertCatalogue(data []byte) *AlertCatalogue {
	c, err := LoadAlertCatalogue(data)
	if err != nil {
		panic(err)
	}
	return c
}

func AlertDocCatalogue() AlertCatalogue {
	return AlertCatalogue{SchemaVersion: alertCatalogue.SchemaVersion, Alerts: append([]Alert(nil), alertCatalogue.Alerts...)}
}

// An unknown name is left as written; the emitted-codes test refuses it.
func PublicAlertCode(internal string) string {
	for _, a := range alertCatalogue.Alerts {
		if a.Internal == internal {
			return a.Public
		}
	}
	return internal
}

// An unknown severity is left as written.
func PublicAlertSeverity(internal string) string {
	if public, ok := alertSeverities[internal]; ok {
		return public
	}
	return internal
}
