// SQLite helpers for opening a new chat or group chat in `preflight open` (ported from `chats_connus`,
// `membre_inconnu`, `adresses_titulaire_en_base`, `identites`, `groupes_connus`, `canal_pseudo`,
// `canal_pseudo_groupe`, `chat_cree_sans_message` and `collecte.compte_lu` of `assistant/services_chat.py`,
// `assistant/services_canal_membres.py` and `assistant/collecte.py`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// unknownChatMemberID is the placeholder member id (`INCONNU = 0`) added when a chat has an unattached non-owner member.
const unknownChatMemberID int64 = 0

// KnownPairChats reads one-to-one chats of `system` (and optionally `accountID`) where `personID` is a known member
// or message author, along with their known members and latest message timestamp (`chats_connus`).
func (d *DB) KnownPairChats(ctx context.Context, personID int64, system string, accountID *int64) ([]core.KnownChat, error) {
	var out []core.KnownChat
	err := d.readConn(ctx, func(c *sql.Conn) error {
		query := "SELECT c.id, c.type, c.ref_externe, " +
			"(SELECT MAX(recu_le) FROM message m WHERE m.canal_id=c.id) AS dernier, " +
			"EXISTS (SELECT 1 FROM message m WHERE m.canal_id=c.id AND m.de_titulaire=0) AS autrui " +
			"FROM canal c WHERE c.systeme=? AND c.type='chat_1a1'"
		params := []any{system}
		if accountID != nil {
			query += " AND (c.compte_id=? OR c.compte_id IS NULL)"
			params = append(params, *accountID)
		}
		query += " AND (c.id IN (SELECT canal_id FROM canal_membre WHERE personne_id=? AND parti_le IS NULL) " +
			"OR c.id IN (SELECT canal_id FROM message WHERE auteur_personne_id=?))"
		params = append(params, personID, personID)
		rows, err := rowMap(ctx, c, query, params...)
		if err != nil {
			return err
		}
		ownerMails, err := ownerAddressesInDBOnConn(ctx, c)
		if err != nil {
			return err
		}
		for _, r := range rows {
			cid := mustInt(r, "id")
			members, err := chatKnownMembersOnConn(ctx, c, cid)
			if err != nil {
				return err
			}
			hasUnknown, err := hasUnknownMemberOnConn(ctx, c, cid, ownerMails)
			if err != nil {
				return err
			}
			if hasUnknown {
				members = append(members, unknownChatMemberID)
			}
			out = append(out, core.KnownChat{
				ID: cid, Type: rowString(r, "type"), Ref: rowString(r, "ref_externe"),
				Members: members, LastActivity: rowString(r, "dernier"),
				HasNonOwnerMessage: mustInt(r, "autrui") != 0,
			})
		}
		return nil
	})
	return out, err
}

func chatKnownMembersOnConn(ctx context.Context, c *sql.Conn, channelID int64) ([]int64, error) {
	rows, err := rowMap(ctx, c,
		"SELECT personne_id AS pid FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL "+
			"UNION SELECT DISTINCT auteur_personne_id FROM message WHERE canal_id=? AND auteur_personne_id IS NOT NULL",
		channelID, channelID)
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	var ids []int64
	for _, r := range rows {
		if pid, ok := mapInt(r, "pid"); ok && !seen[pid] {
			seen[pid] = true
			ids = append(ids, pid)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func ownerAddressesInDBOnConn(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	addrs := map[string]bool{}
	rows, err := rowMap(ctx, c,
		"SELECT i.valeur FROM identite i JOIN personne p ON p.id=i.personne_id "+
			"WHERE p.est_titulaire=1 AND i.type='mail' AND i.valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if v := strings.ToLower(rowString(r, "valeur")); v != "" {
			addrs[v] = true
		}
	}
	msgRows, err := rowMap(ctx, c,
		"SELECT DISTINCT auteur_mail FROM message WHERE emetteur='titulaire' AND auteur_mail IS NOT NULL")
	if err != nil {
		return nil, err
	}
	for _, r := range msgRows {
		if v := strings.ToLower(rowString(r, "auteur_mail")); v != "" {
			addrs[v] = true
		}
	}
	return addrs, nil
}

func hasUnknownMemberOnConn(ctx context.Context, c *sql.Conn, channelID int64, ownerMails map[string]bool) (bool, error) {
	rows, err := rowMap(ctx, c,
		"SELECT mail FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NULL",
		channelID)
	if err != nil {
		return false, err
	}
	mails := make([]string, len(rows))
	for i, r := range rows {
		mails[i] = rowString(r, "mail")
	}
	return anyNonOwnerMail(mails, ownerMails), nil
}

// anyNonOwnerMail reports whether one of the unattached members, given by their mail ("" when they have none), is not
// the owner: only a mail address of the owner proves it is them.
func anyNonOwnerMail(mails []string, ownerMails map[string]bool) bool {
	return slices.ContainsFunc(mails, func(mail string) bool { return mail == "" || !ownerMails[strings.ToLower(mail)] })
}

// KnownGroupChats returns existing group chats of `system` whose non-owner known members are exactly `personIDs`
// (`groupes_connus`).
func (d *DB) KnownGroupChats(ctx context.Context, personIDs []int64, system string) ([]core.KnownGroupRef, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	owners, err := d.OwnerPersonIDs(ctx)
	if err != nil {
		return nil, err
	}
	var out []core.KnownGroupRef
	err = d.readConn(ctx, func(c *sql.Conn) error {
		params := append([]any{system}, intArgs(personIDs)...)
		rows, err := rowMap(ctx, c,
			"SELECT c.id, c.type, c.ref_externe, c.titre FROM canal c WHERE c.systeme=? AND c.type='chat_groupe' "+
				"AND c.id IN (SELECT canal_id FROM canal_membre WHERE parti_le IS NULL AND personne_id IN ("+
				placeHolders(len(personIDs))+"))", params...)
		if err != nil {
			return err
		}
		chats := make([]core.KnownChat, 0, len(rows))
		titles := map[int64]string{}
		for _, r := range rows {
			cid := mustInt(r, "id")
			members, err := chatKnownMembersOnConn(ctx, c, cid)
			if err != nil {
				return err
			}
			chats = append(chats, core.KnownChat{
				ID: cid, Type: rowString(r, "type"), Ref: rowString(r, "ref_externe"), Members: members,
			})
			titles[cid] = rowString(r, "titre")
		}
		matched := core.ExistingGroups(chats, personIDs, owners)
		for _, chat := range chats {
			if slices.Contains(matched, chat.ID) {
				out = append(out, core.KnownGroupRef{ChannelID: chat.ID, Title: titles[chat.ID]})
			}
		}
		return nil
	})
	return out, err
}

// PersonIdentitiesOf reads all current identities of a person (`identites`).
func (d *DB) PersonIdentitiesOf(ctx context.Context, personID int64) ([]core.PersonIdentity, error) {
	var out []core.PersonIdentity
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT type, valeur FROM identite WHERE personne_id=? AND valide_au IS NULL", personID)
		if err != nil {
			return err
		}
		out = make([]core.PersonIdentity, 0, len(rows))
		for _, r := range rows {
			out = append(out, core.PersonIdentity{Type: rowString(r, "type"), Value: rowString(r, "valeur")})
		}
		return nil
	})
	return out, err
}

// AccountBySlug reads `(compte.id, compte.espace_id)` for an account slug.
func (d *DB) AccountBySlug(ctx context.Context, slug string) (accountID, spaceID *int64, found bool, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, espace_id FROM compte WHERE slug=?", slug)
		if err != nil || row == nil {
			return err
		}
		accountID = intPtr(row, "id")
		spaceID = intPtr(row, "espace_id")
		found = true
		return nil
	})
	return accountID, spaceID, found, err
}

func findPseudoPairChannelOnConn(ctx context.Context, c *sql.Conn, ref, system string,
	accountID *int64) (map[string]any, error) {
	if accountID != nil {
		row, err := oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
			system, *accountID, ref)
		if err != nil || row != nil {
			return row, err
		}
		return oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND compte_id IS NULL AND ref_externe=?",
			system, ref)
	}
	return oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
		system, ref)
}

func findPseudoGroupChannelOnConn(ctx context.Context, c *sql.Conn, ref, system string) (map[string]any, error) {
	return oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND ref_externe=?", system, ref)
}

// FindPseudoPairChannel looks up the pseudo one-to-one chat channel without creating it (`canal_pseudo` read-only).
func (d *DB) FindPseudoPairChannel(ctx context.Context, personID int64, system string,
	accountID *int64) (map[string]any, error) {
	ref, err := core.NewChatRef(personID)
	if err != nil {
		return nil, err
	}
	var row map[string]any
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		row, qerr = findPseudoPairChannelOnConn(ctx, c, ref, system, accountID)
		return qerr
	})
	return row, err
}

// FindPseudoGroupChannel looks up the pseudo group chat channel without creating it (`canal_pseudo_groupe` read-only).
func (d *DB) FindPseudoGroupChannel(ctx context.Context, personIDs []int64, system string) (map[string]any, error) {
	ref, err := core.NewGroupRef(personIDs)
	if err != nil {
		return nil, err
	}
	var row map[string]any
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		row, qerr = findPseudoGroupChannelOnConn(ctx, c, ref, system)
		return qerr
	})
	return row, err
}

// ChannelRowByID reads one channel row by id, nil when absent.
func (d *DB) ChannelRowByID(ctx context.Context, id int64) (map[string]any, error) {
	var row map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", id)
		return qerr
	})
	return row, err
}

// EnsurePseudoPairChannel looks up or creates the pseudo one-to-one chat channel (`canal_pseudo`).
func (d *DB) EnsurePseudoPairChannel(ctx context.Context, person PreflightPersonRow, system string,
	accountID, spaceID *int64, tr *core.Translator) (*PreflightChannelFull, error) {
	ref, err := core.NewChatRef(person.ID)
	if err != nil {
		return nil, err
	}
	var existing *PreflightChannelFull
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, qerr := findPseudoPairChannelOnConn(ctx, c, ref, system, accountID)
		if qerr != nil || row == nil {
			return qerr
		}
		existing = channelFullFromRow(row)
		return nil
	})
	if err != nil || existing != nil {
		return existing, err
	}
	var cid int64
	title := tr.T("msg.services_chat.pseudo_title", core.StringParam("nom", person.Name))
	err = d.tx(ctx, func(c *sql.Conn) error {
		var ierr error
		cid, ierr = d.insertOnConn(ctx, c, "canal", "code", 0, true,
			Field{Name: "systeme", Value: system},
			Field{Name: "type", Value: core.ChannelTypeChat1a1},
			Field{Name: "ref_externe", Value: ref},
			Field{Name: "titre", Value: title},
			Field{Name: "outil", Value: core.ToolFor(system, core.ChannelTypeChat1a1)},
			Field{Name: "compte_id", Value: nullInt64Ptr(accountID)},
			Field{Name: "espace_id", Value: nullInt64Ptr(spaceID)},
		)
		return ierr
	})
	if err != nil {
		return nil, err
	}
	return d.PreflightChannelFullOf(ctx, cid)
}

// EnsurePseudoGroupChannel looks up or creates the pseudo group chat channel (`canal_pseudo_groupe`).
func (d *DB) EnsurePseudoGroupChannel(ctx context.Context, people []PreflightPersonRow, system string,
	accountID, spaceID *int64, tr *core.Translator) (*PreflightChannelFull, error) {
	ids := make([]int64, len(people))
	names := make([]string, len(people))
	for i, p := range people {
		ids[i] = p.ID
		names[i] = p.Name
	}
	ref, err := core.NewGroupRef(ids)
	if err != nil {
		return nil, err
	}
	var existing *PreflightChannelFull
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, qerr := findPseudoGroupChannelOnConn(ctx, c, ref, system)
		if qerr != nil || row == nil {
			return qerr
		}
		existing = channelFullFromRow(row)
		return nil
	})
	if err != nil || existing != nil {
		return existing, err
	}
	var cid int64
	title := tr.T("msg.services_chat.group_title", core.StringParam("noms", strings.Join(names, ", ")))
	err = d.tx(ctx, func(c *sql.Conn) error {
		var ierr error
		cid, ierr = d.insertOnConn(ctx, c, "canal", "code", 0, true,
			Field{Name: "systeme", Value: system},
			Field{Name: "type", Value: core.ChannelTypeGroupChat},
			Field{Name: "ref_externe", Value: ref},
			Field{Name: "titre", Value: title},
			Field{Name: "outil", Value: core.ToolFor(system, core.ChannelTypeGroupChat)},
			Field{Name: "compte_id", Value: nullInt64Ptr(accountID)},
			Field{Name: "espace_id", Value: nullInt64Ptr(spaceID)},
		)
		return ierr
	})
	if err != nil {
		return nil, err
	}
	return d.PreflightChannelFullOf(ctx, cid)
}

// CreatedGroupChatRef returns the remote chat id stored on a pseudo group channel when a previous creation attempt
// left the group without a message (`chat_cree_sans_message`).
func (d *DB) CreatedGroupChatRef(ctx context.Context, channelID int64, system string) (string, error) {
	var ref string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT valeur FROM lien WHERE objet_table='canal' AND objet_id=? AND systeme=? AND type='chat_cree' "+
				"ORDER BY id DESC LIMIT 1", channelID, system)
		if err == nil && row != nil {
			ref = rowString(row, "valeur")
		}
		return err
	})
	return ref, err
}
