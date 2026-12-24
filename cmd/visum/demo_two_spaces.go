// The second space of `visum demo --two-spaces`: the fictional owner gets a work account on the rows of the plain
// trial database, a home space with its own account, people, chat and mail, and one open wake-up in each space, so
// that client keys limited to one space can be tried. The plain rows are added to, never renumbered.

//nolint:misspell // the SQL names and internal French values shared with Python are French, byte for byte
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const (
	demoWorkAccount = "work"
	demoHomeAccount = "home"
	demoHomeSpace   = "home"
	demoHomeAddress = "alex@morgan.example"
)

// demoHomePeople are the invented people of the home space; the owner is the one of the plain trial database.
var demoHomePeople = []demoPerson{
	{"nina-morgan", "Nina Morgan", "nina@morgan.example", "famille", "Architect", "Fernleaf Studio"},
	{"omar-said", "Omar Said", "omar.said@harbour-lettings.example", "externe", "Letting Agent", "Harbour Lettings"},
}

// demoHomeTopics are the topics of the home space; its messages are left to qualify.
var demoHomeTopics = []demoTopic{
	{"family", "Family", "assistant", "birthday,family"},
	{"flat-lease", "Flat lease", "assistant", "lease,flat,rent"},
}

// demoHomeChannel is one conversation of the home space.
type demoHomeChannel struct {
	ref, kind, title, member string
}

var demoHomeChannels = []demoHomeChannel{
	{"chat-nina", "chat_1a1", "Nina Morgan", "nina-morgan"},
	{"conv-lease", "conversation_mail", "Flat lease renewal", ""},
}

// demoHomeMessage is one message of the home space, under a fixed number so a guide can name it.
type demoHomeMessage struct {
	id                                  int64
	channel, author, subject, text, tag string
	age                                 time.Duration
}

var demoHomeMessages = []demoHomeMessage{
	{201, "chat-nina", "nina-morgan", "", "Are you coming to Dad's birthday on Saturday? " +
		"Tell me by tonight so I can book the table.", "a_repondre", 90 * time.Minute},
	{202, "conv-lease", "omar-said", "Flat lease renewal", "The lease of your flat ends in March. " +
		"Could you confirm that you want to renew it?", "a_repondre", 26 * time.Hour},
}

// demoWakeup is one open wake-up of the main path: the reason and the message it is about.
type demoWakeup struct {
	reason  string
	message int64
}

// demoWakeups is one wake-up in each space: the budget mail at work, the lease mail at home.
var demoWakeups = []demoWakeup{{core.WakeupUrgent, demoBudgetMessageID}, {core.WakeupIncoming, 202}}

// demoBudgetMessageID is the budget mail of the plain trial database, numbered after its request message.
const demoBudgetMessageID = 46

// demoKeyCommands are the commands that create the three keys of the trial: a work agent, a home agent, a reader.
func demoKeyCommands(prog, db string) []string {
	create := func(label, role, reach string) string {
		return fmt.Sprintf("%s --db %s client-key create --label %s --role %s%s", prog, db, label, role, reach)
	}
	return []string{
		create("work-agent", "sender", " --space larkspur"),
		create("home-agent", "sender", " --space "+demoHomeSpace),
		create("reader", "reader", ""),
	}
}

// fillDemoHome adds the two accounts, the home space and the wake-ups to a filled trial database.
func fillDemoHome(ctx context.Context, db *store.DB, instant time.Time) error {
	var workSpaceID, ownerID int64
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		var err error
		if workSpaceID, err = ops.QueryInt64(ctx, "SELECT id FROM espace WHERE slug='larkspur'"); err != nil {
			return err
		}
		ownerID, err = ops.QueryInt64(ctx, "SELECT id FROM personne WHERE est_titulaire=1")
		return err
	}); err != nil {
		return fmt.Errorf("read the plain trial rows: %w", err)
	}
	homeSpaceID, err := insertDemoRow(ctx, db, "espace",
		field("slug", demoHomeSpace), field("nom", "Home"), field("categorie", "perso"), field("actif", int64(1)))
	if err != nil {
		return err
	}
	account := func(slug, address string, spaceID int64) (int64, error) {
		return insertDemoRow(ctx, db, "compte", field("slug", slug), field("espace_id", spaceID),
			field("provider", demoSystem), field("identifiant", address), field("actif", int64(1)))
	}
	workID, err := account(demoWorkAccount, "alex.morgan@larkspur.example", workSpaceID)
	if err != nil {
		return err
	}
	homeID, err := account(demoHomeAccount, demoHomeAddress, homeSpaceID)
	if err != nil {
		return err
	}
	// Every conversation and meeting of the plain trial database belongs to the work account.
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		// the addresses too, as a collection notes the account it read them from
		for _, query := range []string{"UPDATE canal SET compte_id=?", "UPDATE evenement SET compte_id=?",
			"UPDATE identite SET compte_id=?"} {
			if _, err := ops.Exec(ctx, query, workID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("attach the work account: %w", err)
	}
	// every message of a human wakes, so that an arrival (`demo --receive`) raises a real wake-up
	if err := db.SetSetting(ctx, "reveil_message_entrant", "1", "code", 0); err != nil {
		return fmt.Errorf("wake on incoming messages: %w", err)
	}
	if err := demoHomeRows(ctx, db, instant, ownerID, homeSpaceID, homeID); err != nil {
		return err
	}
	return demoOpenWakeups(ctx, db, instant)
}

// demoHomeRows writes the people, the conversations and the messages of the home space.
func demoHomeRows(ctx context.Context, db *store.DB, instant time.Time, ownerID, spaceID, accountID int64) error {
	day := 24 * time.Hour
	ids := map[string]int64{}
	people := map[string]demoPerson{}
	identity := func(personID int64, mail string) error {
		_, err := insertDemoRow(ctx, db, "identite",
			field("personne_id", personID), field("systeme", demoSystem), field("type", "mail"),
			field("valeur", mail), field("valide_du", isoAt(instant, -90*day)), field("espace_id", spaceID),
			field("compte_id", accountID))
		return err
	}
	if err := identity(ownerID, demoHomeAddress); err != nil {
		return err
	}
	for _, person := range demoHomePeople {
		id, err := insertDemoRow(ctx, db, "personne", field("slug", person.slug), field("nom", person.name),
			field("categorie", person.category), field("est_titulaire", int64(0)))
		if err != nil {
			return err
		}
		ids[person.slug], people[person.slug] = id, person
		if err := identity(id, person.mail); err != nil {
			return err
		}
	}
	for _, topic := range demoHomeTopics {
		if _, err := insertDemoRow(ctx, db, "sujet", field("slug", topic.slug), field("libelle", topic.label),
			field("perimetre", topic.scope), field("mots_cles", topic.keywords)); err != nil {
			return err
		}
	}
	channels := map[string]int64{}
	for _, c := range demoHomeChannels {
		id, err := insertDemoRow(ctx, db, "canal",
			field("systeme", demoSystem), field("type", c.kind), field("ref_externe", c.ref),
			field("titre", c.title), field("espace_id", spaceID), field("compte_id", accountID),
			field("outil", demoSystem), field("cree_le", isoAt(instant, -90*day)))
		if err != nil {
			return err
		}
		channels[c.ref] = id
		if c.member == "" {
			continue
		}
		owner := demoPerson{name: demo.OwnerName, mail: demo.OwnerMail}
		for _, member := range []struct {
			id     int64
			person demoPerson
		}{{ownerID, owner}, {ids[c.member], people[c.member]}} {
			if _, err := insertDemoRow(ctx, db, "canal_membre", field("canal_id", id),
				field("personne_id", member.id), field("nom", member.person.name),
				field("mail", member.person.mail), field("vu_le", isoAt(instant, -30*day))); err != nil {
				return err
			}
		}
	}
	for _, m := range demoHomeMessages {
		author := people[m.author]
		if _, err := insertDemoRow(ctx, db, "message",
			field("id", m.id), field("canal_id", channels[m.channel]),
			field("ref_message", fmt.Sprintf("demo-home-%d", m.id)),
			field("auteur_personne_id", ids[m.author]), field("auteur_nom", author.name),
			field("auteur_mail", author.mail), field("de_titulaire", int64(0)), field("emetteur", "autrui"),
			field("recu_le", isoAt(instant, -m.age)), field("objet", nilString(m.subject)),
			field("corps_texte", m.text), field("statut", m.tag)); err != nil {
			return err
		}
	}
	return nil
}

// demoOpenWakeups leaves one wake-up of the main path open in each space.
func demoOpenWakeups(ctx context.Context, db *store.DB, instant time.Time) error {
	for _, wakeup := range demoWakeups {
		id, err := insertDemoRow(ctx, db, "reveil", field("le", isoAt(instant, -10*time.Minute)),
			field("agent", "assistant"), field("motif", wakeup.reason))
		if err != nil {
			return err
		}
		if _, err := insertDemoRow(ctx, db, "reveil_message",
			field("reveil_id", id), field("message_id", wakeup.message)); err != nil {
			return err
		}
	}
	return nil
}
