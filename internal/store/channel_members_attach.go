// Never destructive: an existing link is never replaced, and a dry run rolls everything back (#479).
// Identity links are exact, never by display name; group chats get no fallback and no person creation.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

var errChannelAttachDryRun = errors.New("channel attach dry-run rollback")

type ChannelAttachInput struct {
	DryRun bool
	Now    string
	Tr     *core.Translator
}

type ChannelAttachUnresolved struct {
	ChannelID     int64
	Title         string
	Mail          *string
	OwnerMessages *int64
	Reason        string
	Detail        string
}

type ChannelAttachResult struct {
	DryRun     bool
	Before     core.OrderedObject
	After      core.OrderedObject
	Linkings   core.OrderedObject
	Unresolved []ChannelAttachUnresolved
}

type channelMemberLine struct {
	id         int64
	canalID    int64
	mail       *string
	name       string
	accountRef string
	canalType  string
	title      string
}

func (d *DB) ChannelAttachMembers(ctx context.Context, in ChannelAttachInput) (ChannelAttachResult, error) {
	var out ChannelAttachResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		ownerAddresses, err := ownerAddressesOnConn(ctx, c)
		if err != nil {
			return err
		}
		ownerRow, err := oneRow(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
		if err != nil {
			return err
		}
		var ownerID *int64
		if ownerRow != nil {
			id := mustInt(ownerRow, "id")
			ownerID = &id
		}
		before, err := channelAttachCountsOnConn(ctx, c, ownerAddresses)
		if err != nil {
			return err
		}
		after, linkings, unresolved, err := d.channelAttachPlanOnConn(ctx, c, in, ownerAddresses, ownerID)
		if err != nil {
			return err
		}
		out = ChannelAttachResult{DryRun: in.DryRun, Before: before, After: after,
			Linkings: linkings, Unresolved: unresolved}
		if in.DryRun {
			return errChannelAttachDryRun
		}
		return nil
	})
	if errors.Is(err, errChannelAttachDryRun) {
		return out, nil
	}
	return out, err
}

func (d *DB) channelAttachPlanOnConn(ctx context.Context, c *sql.Conn, in ChannelAttachInput,
	ownerAddresses map[string]bool, ownerID *int64) (core.OrderedObject, core.OrderedObject,
	[]ChannelAttachUnresolved, error) {
	linkings := map[string]int64{
		core.AttachWayOwner: 0, core.AttachWayTeam: 0, core.AttachWayMail: 0,
		core.AttachWayAuthor: 0, "personnes_creees": 0, //nolint:misspell // internal key, translated at the boundary
	}
	batch := &ingestBatch{db: d, now: in.Now, tr: in.Tr,
		origins: map[int64]channelOrigin{}, created: map[int64]bool{}, authors: map[string]int64{}}
	rest, restOrder, err := channelAttachByIdentityOnConn(ctx, c, ownerAddresses, ownerID, linkings)
	if err != nil {
		return core.OrderedObject{}, core.OrderedObject{}, nil, err
	}
	unresolved, err := d.channelAttachFallbackOnConn(ctx, c, batch, ownerID, rest, restOrder, linkings, in.Tr)
	if err != nil {
		return core.OrderedObject{}, core.OrderedObject{}, nil, err
	}
	ownerUnresolved, err := channelAttachOwnerChatsOnConn(ctx, c, ownerID, in.Tr)
	if err != nil {
		return core.OrderedObject{}, core.OrderedObject{}, nil, err
	}
	unresolved = append(unresolved, ownerUnresolved...)
	after, err := channelAttachCountsOnConn(ctx, c, ownerAddresses)
	if err != nil {
		return core.OrderedObject{}, core.OrderedObject{}, nil, err
	}
	return after, attachLinkingsValue(linkings), unresolved, nil
}

// Exact identities only, never a display name.
func channelAttachByIdentityOnConn(ctx context.Context, c *sql.Conn, ownerAddresses map[string]bool,
	ownerID *int64, linkings map[string]int64) (map[int64][]channelMemberLine, []int64, error) {
	rows, err := rowMap(ctx, c,
		"SELECT cm.id, cm.canal_id, cm.mail, cm.nom, cm.ref_compte, c.type, c.titre FROM canal_membre cm "+
			"JOIN canal c ON c.id=cm.canal_id WHERE cm.personne_id IS NULL AND cm.parti_le IS NULL "+
			"AND c.type IN ('chat_1a1','chat_groupe','canal_equipe') ORDER BY cm.canal_id, cm.id")
	if err != nil {
		return nil, nil, err
	}
	rest := map[int64][]channelMemberLine{}
	restOrder := []int64{}
	for _, row := range rows {
		line := channelMemberLine{
			id: mustInt(row, "id"), canalID: mustInt(row, "canal_id"), mail: textPtr(row, "mail"),
			name: rowString(row, "nom"), accountRef: rowString(row, "ref_compte"),
			canalType: rowString(row, "type"), title: rowString(row, "titre"),
		}
		mail := strings.ToLower(strings.TrimSpace(derefString(line.mail)))
		var pid *int64
		way := core.MemberAttachWay(line.accountRef, mail, ownerAddresses, ownerID != nil)
		switch way {
		case core.AttachWayTeam: // the noted account alone is certain, and the ingest creates the missing person
			pid, err = personByIdentityOnConn(ctx, c, "compte_id", line.accountRef) //nolint:misspell // stored identity type
		case core.AttachWayOwner:
			pid = ownerID
		case core.AttachWayMail:
			pid, err = personByIdentityOnConn(ctx, c, "mail", mail)
		}
		if err != nil {
			return nil, nil, err
		}
		if pid != nil {
			if _, err := c.ExecContext(ctx, "UPDATE canal_membre SET personne_id=? WHERE id=?", *pid, line.id); err != nil {
				return nil, nil, err
			}
			linkings[way]++
		} else if line.canalType == "chat_1a1" && line.accountRef == "" {
			if _, seen := rest[line.canalID]; !seen {
				restOrder = append(restOrder, line.canalID)
			}
			rest[line.canalID] = append(rest[line.canalID], line)
		}
	}
	return rest, restOrder, nil
}

func (d *DB) channelAttachFallbackOnConn(ctx context.Context, c *sql.Conn, batch *ingestBatch,
	ownerID *int64, rest map[int64][]channelMemberLine, restOrder []int64,
	linkings map[string]int64, tr *core.Translator) ([]ChannelAttachUnresolved, error) {
	unresolved := []ChannelAttachUnresolved{}
	for _, canalID := range restOrder {
		lines := rest[canalID]
		attached, authors, err := channelAuthorsOnConn(ctx, c, canalID, ownerID)
		if err != nil {
			return nil, err
		}
		pid, reason := core.DecideOneToOneFallback(authors, ownerIDOrZero(ownerID), attached, len(lines))
		first := lines[0]
		if reason == "" {
			if _, err := c.ExecContext(ctx, "UPDATE canal_membre SET personne_id=? WHERE id=?", pid, first.id); err != nil {
				return nil, err
			}
			linkings[core.AttachWayAuthor]++
		} else if reason == "aucun_auteur_autrui" && len(lines) == 1 && //nolint:misspell // refusal code shared with Python
			strings.TrimSpace(derefString(first.mail)) != "" {
			idents := core.AuthorIdentifiers(derefString(first.mail), "", "", "", "", "")
			canal := canalID
			created, _, err := batch.createPerson(ctx, c,
				authorInput{Name: first.name, Mail: derefString(first.mail), ChannelID: &canal, Create: true}, idents)
			if err != nil {
				return nil, err
			}
			if _, err := c.ExecContext(ctx, "UPDATE canal_membre SET personne_id=? WHERE id=?", created, first.id); err != nil {
				return nil, err
			}
			linkings["personnes_creees"]++ //nolint:misspell // internal key, translated at the boundary
		} else {
			for _, line := range lines {
				unresolved = append(unresolved, channelUnresolvedOf(line, reason, tr))
			}
		}
	}
	return unresolved, nil
}

func channelAttachOwnerChatsOnConn(ctx context.Context, c *sql.Conn, ownerID *int64,
	tr *core.Translator) ([]ChannelAttachUnresolved, error) {
	chats, err := rowMap(ctx, c,
		"SELECT c.id, c.titre, COUNT(*) AS n FROM canal c JOIN message m ON m.canal_id=c.id "+
			"WHERE c.type='chat_1a1' AND m.emetteur='titulaire' AND NOT EXISTS (SELECT 1 FROM canal_membre cm "+
			"WHERE cm.canal_id=c.id AND cm.parti_le IS NULL AND cm.personne_id IS NOT NULL AND cm.personne_id<>?) "+
			"GROUP BY c.id", ownerIDOrZero(ownerID))
	if err != nil {
		return nil, err
	}
	unresolved := []ChannelAttachUnresolved{}
	for _, chat := range chats {
		canalID := mustInt(chat, "id")
		_, authors, err := channelAuthorsOnConn(ctx, c, canalID, ownerID)
		if err != nil {
			return nil, err
		}
		_, reason := core.DecideOneToOneFallback(authors, ownerIDOrZero(ownerID), nil, 1)
		if reason == "" {
			continue
		}
		if reason == "aucun_auteur_autrui" { //nolint:misspell // refusal code shared with Python
			reason = "aucun_membre_enregistre" //nolint:misspell // refusal code shared with Python
		}
		n := mapIntOr(chat, "n")
		unresolved = append(unresolved, ChannelAttachUnresolved{
			ChannelID: canalID, Title: rowString(chat, "titre"), Mail: nil, OwnerMessages: &n,
			Reason: reason, Detail: attachReasonText(reason, tr),
		})
	}
	return unresolved, nil
}

func channelUnresolvedOf(line channelMemberLine, reason string, tr *core.Translator) ChannelAttachUnresolved {
	return ChannelAttachUnresolved{ChannelID: line.canalID, Title: line.title, Mail: line.mail,
		Reason: reason, Detail: attachReasonText(reason, tr)}
}

func attachReasonText(reason string, tr *core.Translator) string {
	if tr == nil {
		return ""
	}
	return tr.T(core.MemberFallbackReasons[reason])
}

func attachLinkingsValue(linkings map[string]int64) core.OrderedObject {
	out := core.NewOrderedObject()
	for _, way := range []string{core.AttachWayOwner, core.AttachWayTeam, core.AttachWayMail,
		core.AttachWayAuthor, "personnes_creees"} { //nolint:misspell // internal key, translated at the boundary
		out.Set(way, core.IntValue(linkings[way]))
	}
	return out
}

func ownerAddressesOnConn(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	identities, err := rowMap(ctx, c,
		"SELECT i.valeur FROM identite i JOIN personne p ON p.id=i.personne_id "+
			"WHERE p.est_titulaire=1 AND i.type='mail' AND i.valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	mails, err := rowMap(ctx, c,
		"SELECT DISTINCT auteur_mail FROM message WHERE emetteur='titulaire' AND auteur_mail IS NOT NULL")
	if err != nil {
		return nil, err
	}
	addresses := make(map[string]bool, len(identities)+len(mails))
	for _, row := range identities {
		addresses[strings.ToLower(rowString(row, "valeur"))] = true
	}
	for _, row := range mails {
		addresses[strings.ToLower(rowString(row, "auteur_mail"))] = true
	}
	return addresses, nil
}

func channelAttachCountsOnConn(ctx context.Context, c *sql.Conn, ownerAddresses map[string]bool) (core.OrderedObject, error) {
	base := "FROM canal_membre cm JOIN canal c ON c.id=cm.canal_id WHERE c.type='chat_1a1' AND cm.parti_le IS NULL"
	free, err := rowMap(ctx, c,
		"SELECT cm.canal_id, cm.mail FROM canal_membre cm JOIN canal c ON c.id=cm.canal_id "+
			"WHERE c.type='chat_1a1' AND cm.personne_id IS NULL AND cm.parti_le IS NULL")
	if err != nil {
		return core.OrderedObject{}, err
	}
	freePerCanal := map[int64]int64{}
	for _, row := range free {
		mail := strings.ToLower(derefString(textPtr(row, "mail")))
		if !ownerAddresses[mail] {
			freePerCanal[mustInt(row, "canal_id")]++
		}
	}
	var unattached int64
	for _, n := range freePerCanal {
		unattached += n
	}
	owners, err := rowMap(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1")
	if err != nil {
		return core.OrderedObject{}, err
	}
	// NULL when no owner exists: NOT IN (NULL) matches nothing.
	marks := "NULL"
	if len(owners) > 0 {
		ids := make([]string, 0, len(owners))
		for _, row := range owners {
			ids = append(ids, fmt.Sprintf("%d", mustInt(row, "id")))
		}
		marks = strings.Join(ids, ",")
	}
	count := func(query string) (int64, error) {
		rows, err := rowMap(ctx, c, query)
		if err != nil {
			return 0, err
		}
		if len(rows) == 0 {
			return 0, nil
		}
		return mapIntOr(rows[0], "n"), nil
	}
	members, err := count("SELECT COUNT(*) AS n " + base)
	if err != nil {
		return core.OrderedObject{}, err
	}
	linked, err := count("SELECT COUNT(*) AS n " + base + " AND cm.personne_id IS NOT NULL")
	if err != nil {
		return core.OrderedObject{}, err
	}
	ownerMessages, err := count("SELECT COUNT(*) AS n FROM message m JOIN canal c ON c.id=m.canal_id " +
		"WHERE c.type='chat_1a1' AND m.emetteur='titulaire'")
	if err != nil {
		return core.OrderedObject{}, err
	}
	ownerWithContact, err := count("SELECT COUNT(*) AS n FROM message m JOIN canal c ON c.id=m.canal_id " +
		"WHERE c.type='chat_1a1' AND m.emetteur='titulaire' " +
		"AND EXISTS (SELECT 1 FROM canal_membre cm WHERE cm.canal_id=c.id AND cm.parti_le IS NULL " +
		"AND cm.personne_id IS NOT NULL AND cm.personne_id NOT IN (" + marks + "))")
	if err != nil {
		return core.OrderedObject{}, err
	}
	groupFree, err := count("SELECT COUNT(*) AS n FROM canal_membre cm JOIN canal c ON c.id=cm.canal_id " +
		"WHERE c.type IN ('chat_groupe','canal_equipe') AND cm.personne_id IS NULL AND cm.parti_le IS NULL")
	if err != nil {
		return core.OrderedObject{}, err
	}
	out := core.NewOrderedObject()
	out.Set("membres_1a1", core.IntValue(members))                                        //nolint:misspell // internal key, translated at the boundary
	out.Set("membres_1a1_rattaches", core.IntValue(linked))                               //nolint:misspell // internal key, translated at the boundary
	out.Set("interlocuteurs_non_rattaches", core.IntValue(unattached))                    //nolint:misspell // internal key, translated at the boundary
	out.Set("messages_titulaire_1a1", core.IntValue(ownerMessages))                       //nolint:misspell // internal key, translated at the boundary
	out.Set("messages_titulaire_1a1_avec_interlocuteur", core.IntValue(ownerWithContact)) //nolint:misspell // internal key, translated at the boundary
	out.Set("groupes_membres_non_rattaches", core.IntValue(groupFree))                    //nolint:misspell // internal key, translated at the boundary
	return out, nil
}

func channelAuthorsOnConn(ctx context.Context, c *sql.Conn, canalID int64,
	ownerID *int64) ([]int64, []int64, error) {
	linkedRows, err := rowMap(ctx, c,
		"SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL",
		canalID)
	if err != nil {
		return nil, nil, err
	}
	linked := []int64{}
	for _, row := range linkedRows {
		pid := mustInt(row, "personne_id")
		if ownerID == nil || pid != *ownerID {
			linked = append(linked, pid)
		}
	}
	authorRows, err := rowMap(ctx, c,
		"SELECT DISTINCT auteur_personne_id FROM message WHERE canal_id=? AND emetteur='autrui'", canalID)
	if err != nil {
		return nil, nil, err
	}
	authors := []int64{}
	for _, row := range authorRows {
		if pid, ok := mapInt(row, "auteur_personne_id"); ok {
			authors = append(authors, pid)
		}
	}
	return linked, authors, nil
}

func ownerIDOrZero(ownerID *int64) int64 {
	if ownerID == nil {
		return 0
	}
	return *ownerID
}
