// Every row is invented and constant: a trial database reads nothing from the workstation.

//nolint:misspell // the SQL names and internal French values shared with Python are French, byte for byte
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const (
	demoFolderDefault     = "visum-demo"
	demoFileName          = "demo.db"
	demoMarkerKey         = core.DemoSettingKey
	demoRequestMessageID  = 42
	demoApprovalMessageID = 108
	demoProposedText      = "Thanks, I will review this tomorrow morning."
	demoPropositionReason = "routine status reply, but no mandate for automatic sends"
	demoToneCheck         = `{"score": 0, "threshold": 0.3, "alert": false, "features": [], "contributions": {}, "sample_size": 1}`
	demoSystem            = "demo"
)

type demoPerson struct {
	slug, name, mail, category, job, organisation string
}

var demoPeople = []demoPerson{
	{"alex-morgan", "Alex Morgan", "alex.morgan@larkspur.example", "titulaire", "Head of Delivery", "Larkspur Analytics"},
	{"daniel-okafor", "Daniel Okafor", "daniel.okafor@brightwater-foods.example", "client", "Operations Director", "Brightwater Foods"},
	{"priya-raman", "Priya Raman", "priya.raman@larkspur.example", "collegue", "Data Engineer", "Larkspur Analytics"},
	{"tomas-ibarra", "Tomás Ibarra", "tomas.ibarra@larkspur.example", "collegue", "Product Designer", "Larkspur Analytics"},
	{"hannah-becker", "Hannah Becker", "hannah.becker@larkspur.example", "manager", "Chief Operating Officer", "Larkspur Analytics"},
	{"kofi-mensah", "Kofi Mensah", "kofi.mensah@larkspur.example", "collegue", "Account Manager", "Larkspur Analytics"},
	{"elena-petrova", "Elena Petrova", "elena.petrova@quillon-legal.example", "externe", "Contract Lawyer", "Quillon Legal"},
	{"marcus-chen", "Marcus Chen", "marcus.chen@brightwater-foods.example", "client", "IT Manager", "Brightwater Foods"},
	{"leila-haddad", "Leila Haddad", "leila.haddad@larkspur.example", "collegue", "Finance Officer", "Larkspur Analytics"},
	{"sofia-lindqvist", "Sofia Lindqvist", "sofia@northfjord-recruiting.example", "externe", "Recruiter", "Northfjord Recruiting"},
}

var demoChatMembers = map[string][]string{
	"chat-daniel":   {"alex-morgan", "daniel-okafor"},
	"chat-delivery": {"alex-morgan", "priya-raman", "tomas-ibarra", "kofi-mensah"},
}

type demoTopic struct {
	slug, label, scope, keywords string
}

var demoTopics = []demoTopic{
	{"brightwater-dashboard", "Brightwater dashboard", "assistant", "dashboard,brightwater,status"},
	{"quarterly-budget", "Quarterly budget", "titulaire_seul", "budget,forecast"},
	{"recruiting-offers", "Recruiting offers", "ne_pas_traiter", "recruiting,job offer,position"},
}

type demoSummary struct {
	people       int
	messages     int64
	topics       int
	chatDanielID int64
}

func insertDemoRow(ctx context.Context, db *store.DB, table string, fields ...store.Field) (int64, error) {
	return db.Insert(ctx, table, "code", 0, false, fields...)
}

func field(name string, value any) store.Field { return store.Field{Name: name, Value: value} }

func isoAt(instant time.Time, delta time.Duration) string {
	return core.ToUTCISO(instant.Add(delta))
}

func fillDemo(ctx context.Context, db *store.DB, instant time.Time) (demoSummary, error) {
	summary := demoSummary{people: len(demoPeople), topics: len(demoTopics)}
	if err := db.SetSetting(ctx, demoMarkerKey, "1", "code", 0); err != nil {
		return summary, fmt.Errorf("mark the trial database: %w", err)
	}
	if err := db.SetSetting(ctx, "titulaire_nom", "Alex Morgan", "code", 0); err != nil {
		return summary, fmt.Errorf("name the trial owner: %w", err)
	}
	spaceID, err := insertDemoRow(ctx, db, "espace",
		field("slug", "larkspur"), field("nom", "Larkspur Analytics"),
		field("categorie", "pro"), field("actif", int64(1)))
	if err != nil {
		return summary, err
	}

	ids, err := demoPeopleRows(ctx, db, instant, spaceID)
	if err != nil {
		return summary, err
	}
	topicIDs, err := demoTopicRows(ctx, db)
	if err != nil {
		return summary, err
	}
	channels, err := demoChannels(ctx, db, instant, spaceID)
	if err != nil {
		return summary, err
	}
	summary.chatDanielID = channels.chatDaniel
	if err := demoChannelMemberRows(ctx, db, instant, ids, channels); err != nil {
		return summary, err
	}
	if err := demoMessages(ctx, db, instant, ids, topicIDs, channels); err != nil {
		return summary, err
	}
	styleMessageID, err := demoStyleMessage(ctx, db, instant, ids, channels.notes)
	if err != nil {
		return summary, err
	}
	if err := demoTrustAndStyle(ctx, db, instant, ids, styleMessageID); err != nil {
		return summary, err
	}
	if err := demoMeeting(ctx, db, instant, ids, channels.agenda, spaceID); err != nil {
		return summary, err
	}
	if err := demoMandate(ctx, db, instant); err != nil {
		return summary, err
	}
	summary.messages, err = demoMessageCount(ctx, db)
	if err != nil {
		return summary, err
	}
	return summary, nil
}

func demoPeopleBySlug() map[string]demoPerson {
	people := map[string]demoPerson{}
	for _, person := range demoPeople {
		people[person.slug] = person
	}
	return people
}

func demoPeopleRows(ctx context.Context, db *store.DB, instant time.Time, spaceID int64) (map[string]int64, error) {
	day := 24 * time.Hour
	ids := map[string]int64{}
	for _, person := range demoPeople {
		owner := int64(0)
		if person.category == "titulaire" {
			owner = 1
		}
		id, err := insertDemoRow(ctx, db, "personne",
			field("slug", person.slug), field("nom", person.name),
			field("categorie", person.category), field("est_titulaire", owner))
		if err != nil {
			return nil, err
		}
		ids[person.slug] = id
		if _, err := insertDemoRow(ctx, db, "identite",
			field("personne_id", id), field("systeme", demoSystem), field("type", "mail"),
			field("valeur", person.mail), field("valide_du", isoAt(instant, -90*day)), field("espace_id", spaceID)); err != nil {
			return nil, err
		}
		for _, attr := range []struct{ name, value string }{
			{"fonction", person.job}, {"organisation", person.organisation},
		} {
			if _, err := insertDemoRow(ctx, db, "fait_personne",
				field("personne_id", id), field("attribut", attr.name), field("valeur", attr.value),
				field("source", "referentiel"), field("valide_du", isoAt(instant, -90*day))); err != nil {
				return nil, err
			}
		}
	}
	return ids, nil
}

func demoTopicRows(ctx context.Context, db *store.DB) (map[string]int64, error) {
	topicIDs := map[string]int64{}
	for _, topic := range demoTopics {
		id, err := insertDemoRow(ctx, db, "sujet",
			field("slug", topic.slug), field("libelle", topic.label),
			field("perimetre", topic.scope), field("mots_cles", topic.keywords))
		if err != nil {
			return nil, err
		}
		topicIDs[topic.slug] = id
	}
	return topicIDs, nil
}

type demoChannelIDs struct {
	notes, chatDaniel, chatTeam, mailBudget, mailContract, mailOffer, agenda int64
}

func demoChannels(ctx context.Context, db *store.DB, instant time.Time, spaceID int64) (demoChannelIDs, error) {
	day := 24 * time.Hour
	// Conversations date from the fictional history (identities valid 90 days), so the trial source is not
	// fresh and no onboarding block asks for a history lookback it would never collect.
	channel := func(kind, ref, title string) (int64, error) {
		return insertDemoRow(ctx, db, "canal",
			field("systeme", demoSystem), field("type", kind), field("ref_externe", ref),
			field("titre", title), field("espace_id", spaceID), field("outil", demoSystem),
			field("cree_le", isoAt(instant, -90*day)))
	}
	notesID, err := channel("notes", "48:notes", "Notes")
	if err != nil {
		return demoChannelIDs{}, err
	}
	chatDanielID, err := channel("chat_1a1", "chat-daniel", "Daniel Okafor")
	if err != nil {
		return demoChannelIDs{}, err
	}
	chatTeamID, err := channel("chat_groupe", "chat-delivery", "Delivery team")
	if err != nil {
		return demoChannelIDs{}, err
	}
	mailBudgetID, err := channel("conversation_mail", "conv-budget", "Q3 budget review")
	if err != nil {
		return demoChannelIDs{}, err
	}
	mailContractID, err := channel("conversation_mail", "conv-contract", "Brightwater contract renewal")
	if err != nil {
		return demoChannelIDs{}, err
	}
	mailOfferID, err := channel("conversation_mail", "conv-offer", "An opportunity you might like")
	if err != nil {
		return demoChannelIDs{}, err
	}
	agendaID, err := channel("agenda", "agenda", "Calendar")
	if err != nil {
		return demoChannelIDs{}, err
	}
	return demoChannelIDs{
		notes: notesID, chatDaniel: chatDanielID, chatTeam: chatTeamID, mailBudget: mailBudgetID,
		mailContract: mailContractID, mailOffer: mailOfferID, agenda: agendaID,
	}, nil
}

func demoChannelMemberRows(ctx context.Context, db *store.DB, instant time.Time, ids map[string]int64, channels demoChannelIDs) error {
	day := 24 * time.Hour
	bySlug := demoPeopleBySlug()
	for _, member := range []struct {
		channelID int64
		ref       string
	}{{channels.chatDaniel, "chat-daniel"}, {channels.chatTeam, "chat-delivery"}} {
		for _, slug := range demoChatMembers[member.ref] {
			person := bySlug[slug]
			if _, err := insertDemoRow(ctx, db, "canal_membre",
				field("canal_id", member.channelID), field("personne_id", ids[slug]),
				field("nom", person.name), field("mail", person.mail),
				field("vu_le", isoAt(instant, -30*day))); err != nil {
				return err
			}
		}
	}
	return nil
}

func demoMessages(ctx context.Context, db *store.DB, instant time.Time, ids, topicIDs map[string]int64, channels demoChannelIDs) error {
	day := 24 * time.Hour
	bySlug := demoPeopleBySlug()
	message := func(channelID int64, authorSlug, when, text, subject, status, topicSlug string, fixedID int64) error {
		person := bySlug[authorSlug]
		var topic any
		if topicSlug != "" {
			topic = topicIDs[topicSlug]
		}
		fields := []store.Field{
			field("canal_id", channelID),
			field("ref_message", fmt.Sprintf("demo-%d-%s", channelID, when)),
			field("auteur_personne_id", ids[authorSlug]),
			field("auteur_nom", person.name),
			field("auteur_mail", person.mail),
			field("de_titulaire", map[bool]int64{true: 1, false: 0}[authorSlug == "alex-morgan"]),
			field("emetteur", map[bool]string{true: "titulaire", false: "autrui"}[authorSlug == "alex-morgan"]),
			field("recu_le", when),
			field("objet", nilString(subject)),
			field("corps_texte", text),
			field("statut", status),
			field("sujet_id", topic),
		}
		if fixedID != 0 {
			fields = append([]store.Field{field("id", fixedID)}, fields...)
		}
		_, err := insertDemoRow(ctx, db, "message", fields...)
		return err
	}
	if err := message(channels.chatDaniel, "alex-morgan", isoAt(instant, -6*day),
		"Hi Daniel, the first dashboard draft is ready for review.", "", "clos", "brightwater-dashboard", 0); err != nil {
		return err
	}
	if err := message(channels.chatDaniel, "daniel-okafor", isoAt(instant, -6*day+time.Hour),
		"Thanks Alex, looks promising. I'll share it with the team.", "", "clos", "brightwater-dashboard", 0); err != nil {
		return err
	}
	if err := message(channels.chatDaniel, "daniel-okafor", isoAt(instant, -2*time.Hour),
		"Hi Alex, could you send me a short status update on the Brightwater dashboard before Friday? "+
			"Our board meets on Monday.", "", "a_repondre", "brightwater-dashboard", demoRequestMessageID); err != nil {
		return err
	}
	if err := message(channels.chatTeam, "priya-raman", isoAt(instant, -5*time.Hour),
		"The nightly data load for Brightwater finished without errors.", "", "a_lire", "brightwater-dashboard", 0); err != nil {
		return err
	}
	if err := message(channels.chatTeam, "tomas-ibarra", isoAt(instant, -4*time.Hour),
		"I pushed the new chart colours, feedback welcome.", "", "a_lire", "brightwater-dashboard", 0); err != nil {
		return err
	}
	if err := message(channels.chatTeam, "kofi-mensah", isoAt(instant, -3*time.Hour),
		"Daniel asked me about the renewal date, I said Alex would confirm.", "", "a_lire", "brightwater-dashboard", 0); err != nil {
		return err
	}
	if err := message(channels.mailBudget, "hannah-becker", isoAt(instant, -20*time.Hour),
		"Alex, please send me your delivery forecast for Q3 by Thursday. Numbers only, I will consolidate.",
		"Q3 budget review", "a_repondre", "quarterly-budget", 0); err != nil {
		return err
	}
	if err := message(channels.mailBudget, "leila-haddad", isoAt(instant, -18*time.Hour),
		"Adding the finance template for the forecast.", "RE: Q3 budget review", "a_lire", "quarterly-budget", 0); err != nil {
		return err
	}
	if err := message(channels.mailContract, "elena-petrova", isoAt(instant, -day),
		"Please find the renewal draft attached. Could you confirm the service levels on page 4?",
		"Brightwater contract renewal", "a_repondre", "", 0); err != nil {
		return err
	}
	if err := message(channels.mailOffer, "sofia-lindqvist", isoAt(instant, -7*time.Hour),
		"Hello Alex, I have a Head of Data position that might interest you. Would you have 15 minutes this week?",
		"An opportunity you might like", "nouveau", "recruiting-offers", 0); err != nil {
		return err
	}
	if err := message(channels.notes, "alex-morgan", isoAt(instant, -30*time.Minute),
		"OK to reply to Daniel: thanks, I will review this tomorrow morning.", "", "clos", "", demoApprovalMessageID); err != nil {
		return err
	}
	return nil
}

func demoMandate(ctx context.Context, db *store.DB, instant time.Time) error {
	day := 24 * time.Hour
	if _, err := insertDemoRow(ctx, db, "mandat",
		field("titre", "Brightwater dashboard: routine status replies"), field("origine", "titulaire"),
		field("etat", "actif"), field("actif_du", isoAt(instant, -10*day)), field("supervision", "compte_rendu_chaque"),
		field("texte", "Routine status replies to Brightwater about the dashboard may be proposed. "+
			"No dates, prices or commitments without asking me.")); err != nil {
		return err
	}
	return nil
}

func demoMessageCount(ctx context.Context, db *store.DB) (int64, error) {
	var messages int64
	err := db.Tx(ctx, func(ops core.StoreOps) error {
		count, err := ops.QueryInt64(ctx, "SELECT COUNT(*) FROM message")
		if err != nil {
			return err
		}
		messages = count
		return nil
	})
	return messages, err
}

func nilString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func demoStyleMessage(ctx context.Context, db *store.DB, instant time.Time, ids map[string]int64, notesID int64) (int64, error) {
	day := 24 * time.Hour
	alex := ids["alex-morgan"]
	styleID, err := insertDemoRow(ctx, db, "message",
		field("canal_id", notesID),
		field("ref_message", fmt.Sprintf("demo-%d-%s", notesID, isoAt(instant, -20*day))),
		field("auteur_personne_id", alex), field("auteur_nom", "Alex Morgan"),
		field("auteur_mail", "alex.morgan@larkspur.example"), field("de_titulaire", int64(1)),
		field("emetteur", "titulaire"), field("recu_le", isoAt(instant, -20*day)),
		field("objet", nil),
		field("corps_texte", "Style with Daniel: formal, short, no emojis, open with 'Hi Daniel', close with 'Best, Alex'."),
		field("statut", "clos"), field("sujet_id", nil))
	if err != nil {
		return 0, err
	}
	paroleID, err := insertDemoRow(ctx, db, "parole",
		field("canal_fil", int64(0)), field("canal_msg", styleID), field("auteur", "titulaire (notes)"),
		field("dite_le", isoAt(instant, -20*day)),
		field("citation", "Style with Daniel: formal, short, no emojis"),
		field("statut_verif", "verifiee"), field("verifiee_le", isoAt(instant, -20*day)),
		field("source", "notes"), field("ref_externe", "demo-notes-style"))
	if err != nil {
		return 0, err
	}
	return paroleID, nil
}

func demoTrustAndStyle(ctx context.Context, db *store.DB, instant time.Time, ids map[string]int64, paroleID int64) error {
	day := 24 * time.Hour
	daniel := ids["daniel-okafor"]
	if _, err := insertDemoRow(ctx, db, "confiance",
		field("personne_id", daniel), field("niveau", "moyenne"), field("source", "observe"),
		field("raison", "long-standing client contact"), field("valide_du", isoAt(instant, -60*day))); err != nil {
		return err
	}
	_, err := insertDemoRow(ctx, db, "style_titulaire",
		field("personne_id", daniel), field("tutoiement", "vous"), field("registre", "formel"),
		field("longueur", "courte"), field("emojis", "jamais"), field("ouverture", "Hi Daniel"),
		field("cloture", "Best, Alex"), field("langue", "en"), field("confiance", "haute"),
		field("source", "dit_titulaire"), field("statut", "valide"), field("parole_id", paroleID),
		field("valide_du", isoAt(instant, -20*day)))
	return err
}

func demoMeeting(ctx context.Context, db *store.DB, instant time.Time, ids map[string]int64, agendaID, spaceID int64) error {
	day := 24 * time.Hour
	eventID, err := insertDemoRow(ctx, db, "evenement",
		field("ref_evenement", "demo-ev-1"), field("sujet", "Brightwater dashboard review"),
		field("debut", isoAt(instant, day+time.Hour)), field("fin", isoAt(instant, day+2*time.Hour)),
		field("organisateur_id", ids["daniel-okafor"]), field("organisateur_nom", "Daniel Okafor"),
		field("en_ligne", int64(1)), field("reponse_titulaire", "notResponded"),
		field("vu_le", isoAt(instant, 0)),
		field("canal_id", agendaID), field("espace_id", spaceID))
	if err != nil {
		return err
	}
	people := demoPeopleBySlug()
	for _, guest := range []struct {
		slug, answer string
		hasAnswer    bool
	}{
		{"daniel-okafor", "organizer", true},
		{"marcus-chen", "accepted", true},
		{"alex-morgan", "", false},
	} {
		var answer any
		if guest.hasAnswer {
			answer = guest.answer
		}
		p := people[guest.slug]
		if _, err := insertDemoRow(ctx, db, "evenement_participant",
			field("evenement_id", eventID), field("personne_id", ids[guest.slug]),
			field("nom", p.name), field("mail", p.mail), field("reponse", answer)); err != nil {
			return err
		}
	}
	return nil
}

func proposeDemo(ctx context.Context, db *store.DB, instant time.Time, tr *core.Translator, chatDanielID int64) (int64, error) {
	options := []string{
		tr.T("msg.services_envoi.option_send_as_is"),
		tr.T("msg.services_envoi.option_correct"),
		tr.T("msg.services_envoi.option_no_reply"),
	}
	parts := make([]string, len(options))
	for i, option := range options {
		encoded, err := json.Marshal(option)
		if err != nil {
			return 0, fmt.Errorf("encode the proposal options: %w", err)
		}
		parts[i] = string(encoded)
	}
	optionsJSON := "[" + strings.Join(parts, ", ") + "]"
	proposalID, err := insertDemoRow(ctx, db, "proposition",
		field("message_id", int64(demoRequestMessageID)), field("canal_id", chatDanielID),
		field("destinataires", "Daniel Okafor"), field("texte", demoProposedText),
		field("options", optionsJSON), field("regle_mode_id", nil),
		field("envoi_calcule", "proposition"), field("marque_calculee", "marquee"),
		field("jugement_auto", "non"), field("jugement_raison", demoPropositionReason),
		field("action", "propose"), field("tone_check", demoToneCheck))
	if err != nil {
		return 0, err
	}
	reason := tr.T("msg.services_envoi.status_reason_proposal", core.IntParam("id", proposalID))
	if err := db.AddState(ctx, "message_statut", demoRequestMessageID, "propose", "assistant",
		reason, 0, core.ToUTCISO(time.Now())); err != nil {
		return 0, err
	}
	created := core.ToUTCISO(instant.Add(-time.Hour))
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		_, err := ops.Exec(ctx, "UPDATE proposition SET cree_le=? WHERE id=?", created, proposalID)
		return err
	}); err != nil {
		return 0, err
	}
	return proposalID, nil
}
