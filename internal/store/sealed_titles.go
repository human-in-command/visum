//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	shownTitleTable = "temp.visum_shown_title"
	shownTitleDDL   = "CREATE TEMP TABLE IF NOT EXISTS visum_shown_title (id INTEGER PRIMARY KEY, titre TEXT NOT NULL)"
	shownChannels   = "SELECT t.id, t.cree_le, t.systeme, t.type, t.ref_externe, " +
		"COALESCE((SELECT s.titre FROM " + shownTitleTable + " s WHERE s.id=t.id), t.titre) AS titre, " +
		"t.chaud_jusqu_a, t.reactif_jusqu_a, t.compte_id, t.espace_id, t.outil, t.droits FROM main.canal AS t"
)

type sealedCandidateState struct {
	channelType string
	hasSealed   bool
	hasOpen     bool
	hasBlank    bool
	unresolved  map[string]bool
}

func sealedCandidateParticipantsSQL() string {
	sealedNonOwner := sealedPersonIDsSQL + " AND COALESCE(est_titulaire,0)=0"
	candidates := "SELECT canal_id FROM main.canal_membre WHERE personne_id IN (SELECT id FROM sp) " +
		"UNION SELECT canal_id FROM main.message WHERE auteur_personne_id IN (SELECT id FROM sp) " +
		"UNION SELECT sm.canal_id FROM main.message_destinataire sd JOIN main.message sm ON sm.id=sd.message_id " +
		"WHERE sd." + addressedRoles + " AND sd.personne_id IN (SELECT id FROM sp)"
	sealedMember := "SELECT 1 FROM main.canal_membre cm WHERE cm.canal_id=cc.canal_id AND cm.personne_id IN (SELECT id FROM sp)"
	openMember := "SELECT 1 FROM main.canal_membre cm JOIN main.personne pe ON pe.id=cm.personne_id " +
		"WHERE cm.canal_id=cc.canal_id AND COALESCE(pe.est_titulaire,0)=0 AND pe.scelle_le IS NULL"
	return "WITH sp(id) AS MATERIALIZED (" + sealedNonOwner + "), " +
		"cand(canal_id) AS MATERIALIZED (" + candidates + "), " +
		"cand_conv(canal_id, type) AS MATERIALIZED (" +
		"SELECT pc.id, pc.type FROM cand JOIN main.canal pc ON pc.id=cand.canal_id " +
		"WHERE pc.type NOT IN ('" + core.ChannelNotes + "','" + core.ChannelAgenda + "')), " +
		"sealed_1a1(canal_id) AS MATERIALIZED (" +
		"SELECT cc.canal_id FROM cand_conv cc WHERE cc.type='" + core.ChannelTypeChat1a1 + "' AND EXISTS (" + sealedMember + ")), " +
		"rem(canal_id, type) AS MATERIALIZED (" +
		"SELECT cc.canal_id, cc.type FROM cand_conv cc " +
		"WHERE cc.canal_id NOT IN (SELECT canal_id FROM sealed_1a1) " +
		"AND NOT (cc.type<>'" + core.ChannelTypeChat1a1 + "' AND EXISTS (" + openMember + "))) " +
		"SELECT canal_id, '" + core.ChannelTypeChat1a1 + "', 1, 1, '' FROM sealed_1a1 " +
		"UNION ALL " +
		"SELECT DISTINCT p.canal_id, r.type, p.personne_id IS NOT NULL, pe.scelle_le IS NOT NULL, " +
		"CASE WHEN p.personne_id IS NULL THEN lower(COALESCE(p.mail,'')) ELSE '' END " +
		"FROM (" + channelParticipantsSQL("SELECT canal_id FROM rem") + ") p " +
		"JOIN rem r ON r.canal_id=p.canal_id LEFT JOIN main.personne pe ON pe.id=p.personne_id " +
		"WHERE COALESCE(pe.est_titulaire,0)=0"
}

func ownerMessageMailsOnConn(ctx context.Context, c *sql.Conn, batch []string, found map[string]bool) (err error) {
	args := make([]any, len(batch))
	for i, addr := range batch {
		args[i] = addr
	}
	query := "SELECT DISTINCT * FROM (" + ownerMessageMailsSQL + " AND lower(trim(om.auteur_mail)) IN (" +
		placeHolders(len(batch)) + "))"
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var addr string
		if err := rows.Scan(&addr); err != nil {
			return err
		}
		found[addr] = true
	}
	return rows.Err()
}

func ownerMailsForUnresolvedOnConn(ctx context.Context, c *sql.Conn, needed map[string]bool) (map[string]bool, error) {
	found := map[string]bool{}
	if err := eachRow(ctx, c, ownerKnownMailsSQL, func(scan scanFunc) error {
		var addr string
		if err := scan(&addr); err != nil {
			return err
		}
		found[addr] = true
		return nil
	}); err != nil {
		return nil, err
	}
	missing := make([]string, 0, len(needed))
	for addr := range needed {
		if !found[addr] {
			missing = append(missing, addr)
		}
	}
	for start := 0; start < len(missing); start += 500 {
		if err := ownerMessageMailsOnConn(ctx, c, missing[start:min(start+500, len(missing))], found); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func readSealedCandidatesOnConn(ctx context.Context, c *sql.Conn) (map[int64]*sealedCandidateState, error) {
	byChannel := map[int64]*sealedCandidateState{}
	err := eachRow(ctx, c, sealedCandidateParticipantsSQL(), func(scan scanFunc) error {
		var channelID int64
		var channelType, mail string
		var resolved, sealed bool
		if err := scan(&channelID, &channelType, &resolved, &sealed, &mail); err != nil {
			return err
		}
		st := byChannel[channelID]
		if st == nil {
			st = &sealedCandidateState{channelType: channelType}
			byChannel[channelID] = st
		}
		switch {
		case sealed:
			st.hasSealed = true
		case resolved:
			st.hasOpen = true
		case mail == "":
			st.hasBlank = true
		default:
			if st.unresolved == nil {
				st.unresolved = map[string]bool{}
			}
			st.unresolved[mail] = true
		}
		return nil
	})
	return byChannel, err
}

func candidateParticipants(st *sealedCandidateState, ownerMails map[string]bool) []sealedParticipant {
	participants := make([]sealedParticipant, 0, 2+len(st.unresolved))
	if st.hasSealed {
		participants = append(participants, sealedParticipant{Sealed: true})
	}
	if st.hasOpen || st.hasBlank {
		participants = append(participants, sealedParticipant{})
	}
	for addr := range st.unresolved {
		participants = append(participants, sealedParticipant{Owner: ownerMails[addr]})
	}
	return participants
}

func classifySealedCandidates(byChannel map[int64]*sealedCandidateState) (sealed []int64,
	ambiguous map[int64]*sealedCandidateState, needed map[string]bool) {
	ambiguous = map[int64]*sealedCandidateState{}
	needed = map[string]bool{}
	for id, st := range byChannel {
		withoutOwner := sealedConversation(st.channelType, candidateParticipants(st, nil))
		withOwner := sealedConversation(st.channelType, candidateParticipants(st, st.unresolved))
		if withoutOwner == withOwner {
			if withoutOwner {
				sealed = append(sealed, id)
			}
			continue
		}
		ambiguous[id] = st
		for addr := range st.unresolved {
			needed[addr] = true
		}
	}
	return sealed, ambiguous, needed
}

func resolveAmbiguousSealedChannels(ambiguous map[int64]*sealedCandidateState, ownerMails map[string]bool) []int64 {
	var sealed []int64
	for id, st := range ambiguous {
		if sealedConversation(st.channelType, candidateParticipants(st, ownerMails)) {
			sealed = append(sealed, id)
		}
	}
	return sealed
}

func fillSealedChannelsOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	byChannel, err := readSealedCandidatesOnConn(ctx, c)
	if err != nil {
		return false, fmt.Errorf("read the sealed conversations: %w", err)
	}
	sealed, ambiguous, needed := classifySealedCandidates(byChannel)
	if len(ambiguous) > 0 {
		ownerMails, err := ownerMailsForUnresolvedOnConn(ctx, c, needed)
		if err != nil {
			return false, fmt.Errorf("read the owner addresses of sealed conversations: %w", err)
		}
		sealed = append(sealed, resolveAmbiguousSealedChannels(ambiguous, ownerMails)...)
	}
	slices.Sort(sealed)
	for _, stmt := range idInserts("visum_sealed_channel", sealed) {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			return false, fmt.Errorf("keep the sealed conversations: %w", err)
		}
	}
	return len(sealed) > 0, nil
}

func sealedMailTitlesSQL() string {
	return "SELECT c.id, c.titre FROM " + sealedChannelsTable + " sc CROSS JOIN main.canal c ON c.id=sc.id " +
		"WHERE c.type='" + core.ChannelMail + "' AND c.titre<>'' AND c.titre<>? AND c.titre<>?"
}

func shownTitleCandidatesSQL(hasClosedEventMsgs, hasSealedChannels bool) string {
	unsealed := func(alias string) string {
		cond := "COALESCE(" + alias + ".auteur_personne_id,0) IN (SELECT id FROM sp) " +
			"OR (substr(" + alias + ".ref_message,1,4)='evt:' AND lower(COALESCE(" + alias + ".auteur_mail,'')) IN " +
			"(SELECT addr FROM sm))"
		if hasClosedEventMsgs {
			cond = "(" + cond + ") OR COALESCE(" + alias + ".id,0) IN (SELECT id FROM " +
				closedEventMessagesTable + ")"
		}
		return "NOT (" + cond + ")"
	}
	carried := "SELECT 1 FROM main.message x WHERE x.canal_id=c.id " +
		"AND x.objet IN (c.titre, 'RE: '||c.titre, 'Re: '||c.titre) AND " + unsealed("x")
	notSealed := ""
	if hasSealedChannels {
		notSealed = "AND c.id NOT IN (SELECT id FROM " + sealedChannelsTable + ") "
	}
	return "WITH sp(id) AS MATERIALIZED (" + sealedPersonIDsSQL + "), " +
		"sm(addr) AS MATERIALIZED (SELECT lower(valeur) FROM main.identite WHERE type='mail' AND personne_id IN " +
		"(SELECT id FROM sp)) " +
		"SELECT c.id, c.titre, m.objet FROM main.canal c " +
		"LEFT JOIN main.message m ON m.canal_id=c.id AND " + unsealed("m") +
		" WHERE c.type='" + core.ChannelMail + "' AND c.titre<>'' AND c.titre<>? " +
		notSealed + "AND NOT EXISTS (" + carried + ") " +
		"ORDER BY c.id, m.recu_le, m.id"
}

func hiddenSealedMailTitlesOnConn(ctx context.Context, c *sql.Conn, hidden map[int64]string) (err error) {
	rows, err := c.QueryContext(ctx, sealedMailTitlesSQL(), core.NewMailChannelTitle, core.NeutralMailTitle)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			return err
		}
		if core.NormalizeSubject(title) != "" {
			hidden[id] = core.NeutralMailTitle
		}
	}
	return rows.Err()
}

func hiddenTitlesOnConn(ctx context.Context, c *sql.Conn, hasClosedEventMsgs, hasSealedChannels bool) (hidden map[int64]string, err error) {
	hidden = map[int64]string{}
	if hasSealedChannels {
		if err := hiddenSealedMailTitlesOnConn(ctx, c, hidden); err != nil {
			return nil, err
		}
	}
	rows, err := c.QueryContext(ctx, shownTitleCandidatesSQL(hasClosedEventMsgs, hasSealedChannels), core.NewMailChannelTitle)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id int64
	var title string
	var readable []string
	keep := func() {
		if shown := core.ShownMailTitle(title, readable); shown != title {
			hidden[id] = shown
		}
		readable = readable[:0]
	}
	for rows.Next() {
		var next int64
		var nextTitle string
		var subject sql.NullString
		if err := rows.Scan(&next, &nextTitle, &subject); err != nil {
			return nil, err
		}
		if next != id && id != 0 {
			keep()
		}
		id, title = next, nextTitle
		readable = append(readable, subject.String)
	}
	if id != 0 {
		keep()
	}
	return hidden, rows.Err()
}

const shownTitleBatch = 450

type shownTitleInsert struct {
	query string
	args  []any
}

func shownTitleInserts(hidden map[int64]string) []shownTitleInsert {
	var out []shownTitleInsert
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(hidden)), shownTitleBatch) {
		args := make([]any, 0, 2*len(batch))
		for _, id := range batch {
			args = append(args, id, hidden[id])
		}
		out = append(out, shownTitleInsert{
			query: "INSERT INTO " + shownTitleTable + " (id, titre) VALUES " +
				strings.TrimSuffix(strings.Repeat("(?,?),", len(batch)), ","),
			args: args,
		})
	}
	return out
}

func listShownTitlesOnConn(ctx context.Context, c *sql.Conn, hasClosedEventMsgs, hasSealedChannels bool) error {
	hidden, err := hiddenTitlesOnConn(ctx, c, hasClosedEventMsgs, hasSealedChannels)
	if err != nil {
		return fmt.Errorf("read the titles of the mail conversations: %w", err)
	}
	for _, batch := range shownTitleInserts(hidden) {
		if _, err := c.ExecContext(ctx, batch.query, batch.args...); err != nil {
			return fmt.Errorf("hide the titles of the mail conversations: %w", err)
		}
	}
	if len(hidden) == 0 {
		return nil
	}
	// The view of a key's reach already shows these titles.
	var reached bool
	if err := c.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM temp.sqlite_master WHERE name=?)",
		reachMarkerTable).Scan(&reached); err != nil {
		return fmt.Errorf("check the reach of the call: %w", err)
	}
	if reached {
		return nil
	}
	if _, err := c.ExecContext(ctx, "CREATE TEMP VIEW IF NOT EXISTS canal AS "+shownChannels); err != nil {
		return fmt.Errorf("show the titles of the sealed conversations: %w", err)
	}
	return nil
}

func (d *DB) storedChannels() string {
	if d.reach != nil {
		return "canal"
	}
	return "main.canal"
}
