// Collection pass lifecycle, non-blocking lock, pass purge, hot/reactive chat tracking, answered
// message detection, repeated-warning streaks and owner-setting sync (ported from
// `assistant/collecte.py` and `assistant/services_collecte.py`).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

const (
	sqlPurgePasses = `DELETE FROM passe WHERE id IN (
    SELECT id FROM passe WHERE debut<? AND id<>(SELECT MIN(id) FROM passe)
      AND id NOT IN (SELECT passe_id FROM message WHERE passe_id IS NOT NULL)
      AND id NOT IN (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (
              PARTITION BY connecteur, compte_id ORDER BY id DESC) AS rang FROM passe WHERE mode<>'a_sec') WHERE rang<=?)
      AND id NOT IN (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (
              PARTITION BY connecteur, compte_id ORDER BY debut DESC) AS rang FROM passe WHERE mode<>'a_sec'
              AND fin IS NOT NULL AND (erreurs IS NULL OR erreurs NOT LIKE 'ECHEC%')) WHERE rang=1)
    ORDER BY id LIMIT ?)`
)

// RepeatedWarningAlert describes one warning streak that reached the alert threshold and has not
// been alerted yet in its current unbroken run (`_avertissements_a_alerter`, visum#127).
type RepeatedWarningAlert struct {
	Key   string
	Text  string
	Count int
}

// NewCollectionLock returns a non-blocking exclusive lock next to the canonical database file
// reported by SQLite (`PRAGMA database_list`, symlinks resolved so Python and Go share the exact
// same lock file). For an in-memory database, Acquire succeeds immediately without touching disk.
func (d *DB) NewCollectionLock(ctx context.Context, name string) (*platform.FileLock, error) {
	dbPath, err := d.mainDatabasePath(ctx)
	if err != nil {
		return nil, err
	}
	return platform.NewFileLock(core.CollectionLockPath(dbPath, name), false), nil
}

func (d *DB) mainDatabasePath(ctx context.Context) (string, error) {
	if d.db == nil {
		return resolveLockDBPath(d.path), nil
	}
	var dbPath string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, rerr := rowMap(ctx, c, "PRAGMA database_list")
		if rerr != nil {
			return rerr
		}
		for _, r := range rows {
			if rowString(r, "name") == "main" {
				dbPath = rowString(r, "file")
				break
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read database path for collection lock: %w", err)
	}
	return resolveLockDBPath(dbPath), nil
}

func resolveLockDBPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(trimmed, "file::memory:") {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		return resolved
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		return abs
	}
	return trimmed
}

// BeginPass inserts a new `passe` row and returns its id.
func (d *DB) BeginPass(ctx context.Context, startISO, label string,
	accountID *int64, mode string) (int64, error) {
	if startISO == "" {
		startISO = d.nowISO()
	}
	var passID int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var berr error
		passID, berr = d.beginPassOnConn(ctx, c, startISO, label, accountID, mode)
		return berr
	})
	return passID, err
}

func (d *DB) beginPassOnConn(ctx context.Context, c *sql.Conn, startISO, label string,
	accountID *int64, mode string) (int64, error) {
	return d.insertOnConn(ctx, c, "passe", "code", 0, false,
		Field{Name: "debut", Value: startISO},
		Field{Name: "connecteur", Value: label},
		Field{Name: "compte_id", Value: int64PtrOrNil(accountID)},
		Field{Name: "mode", Value: mode},
	)
}

// FinishPass updates `fin`, increments `nouveaux` and appends errText (separated by " // ") on
// passID.
func (d *DB) FinishPass(ctx context.Context, passID int64, endISO string,
	newCount int, errText string) error {
	if endISO == "" {
		endISO = d.nowISO()
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		return finishPassOnConn(ctx, c, passID, endISO, newCount, errText)
	})
}

func finishPassOnConn(ctx context.Context, c *sql.Conn, passID int64, endISO string,
	newCount int, errText string) error {
	var errVal any
	if errText != "" {
		errVal = errText
	}
	if _, err := c.ExecContext(ctx,
		"UPDATE passe SET fin=?, nouveaux=nouveaux+?, "+
			"erreurs=CASE WHEN ? IS NULL THEN erreurs WHEN erreurs IS NULL THEN ? ELSE erreurs || ' // ' || ? END "+
			"WHERE id=?",
		endISO, newCount, errVal, errVal, errVal, passID); err != nil {
		return fmt.Errorf("finish pass #%d: %w", passID, err)
	}
	return nil
}

// PurgeOldPasses deletes expired `passe` rows while preserving the first pass, passes referenced
// by stored messages, the last PassHistoryKeptPerReader passes per (connector, account), and each
// reader's latest successful pass (`purger_passes`, visum#136).
func (d *DB) PurgeOldPasses(ctx context.Context, nowISO string) (int64, error) {
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return 0, fmt.Errorf("purge old passes: %w", err)
	}
	cutoff := core.ToUTCISO(now.Add(-time.Duration(core.PassHistoryDays) * 24 * time.Hour))
	var deleted int64
	err = d.tx(ctx, func(c *sql.Conn) error {
		res, execErr := c.ExecContext(ctx, sqlPurgePasses,
			cutoff, core.PassHistoryKeptPerReader, core.PassPurgeBatchLimit)
		if execErr != nil {
			return fmt.Errorf("purge old passes: %w", execErr)
		}
		deleted, _ = res.RowsAffected()
		return nil
	})
	return deleted, err
}

// AnsweredMessageIDs returns the subset of ids that the owner already answered directly soon after
// (`repondus` / `ids_repondus`, visum#132 & #416). Strictly read-only.
func (d *DB) AnsweredMessageIDs(ctx context.Context, ids []int64) (map[int64]bool, error) {
	if len(ids) == 0 {
		return map[int64]bool{}, nil
	}
	var out map[int64]bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		out, rerr = answeredMessageIDsOnConn(ctx, c, ids)
		return rerr
	})
	return out, err
}

func answeredMessageIDsOnConn(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]bool, error) {
	unique := uniqueInt64s(ids)
	if len(unique) == 0 {
		return map[int64]bool{}, nil
	}
	ph := placeHolders(len(unique))
	args := make([]any, 0, 2*len(unique))
	for _, id := range unique {
		args = append(args, id)
	}
	for _, id := range unique {
		args = append(args, id)
	}
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.canal_id, c.type AS canal_type, m.recu_le, m.emetteur, m.de_titulaire, "+
			"m.statut, m.auteur_personne_id, s.par AS statut_par, s.le AS statut_le "+
			"FROM message m JOIN canal c ON c.id=m.canal_id "+
			"LEFT JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 "+
			"WHERE s2.message_id=m.id ORDER BY s2.le DESC, s2.id DESC LIMIT 1) "+
			"WHERE m.canal_id IN (SELECT canal_id FROM message WHERE id IN ("+ph+")) "+
			"AND m.recu_le>=(SELECT MIN(recu_le) FROM message WHERE id IN ("+ph+"))",
		args...)
	if err != nil {
		return nil, err
	}
	return answeredIDsFromDiscussionRows(rows, unique), nil
}

func answeredIDsFromDiscussionRows(rows []map[string]any, targetIDs []int64) map[int64]bool {
	targets := make(map[int64]bool, len(targetIDs))
	for _, id := range targetIDs {
		targets[id] = true
	}
	byChannel := map[int64][]core.TriageMessage{}
	channelTypes := map[int64]string{}
	for _, r := range rows {
		cid := mustInt(r, "canal_id")
		channelTypes[cid] = rowString(r, "canal_type")
		byChannel[cid] = append(byChannel[cid], core.TriageMessage{
			ID:             mustInt(r, "id"),
			ReceivedAt:     rowString(r, "recu_le"),
			Sender:         rowString(r, "emetteur"),
			HasSender:      r["emetteur"] != nil,
			FromOwner:      rowBool(r, "de_titulaire"),
			Status:         rowString(r, "statut"),
			AuthorPersonID: intPtr(r, "auteur_personne_id"),
			StatusBy:       rowTextPtr(r, "statut_par"),
			StatusAt:       rowString(r, "statut_le"),
		})
	}
	out := map[int64]bool{}
	for cid, msgs := range byChannel {
		ctype := channelTypes[cid]
		for _, m := range msgs {
			if !targets[m.ID] {
				continue
			}
			if cov, ok := core.Coverage(m, msgs, ctype); ok && cov.Cause == core.CoverageOwnerReply {
				out[m.ID] = true
			}
		}
	}
	return out
}

// ChatsToReread returns deduplicated hot and reactive chat refs belonging to (system, accountID)
// at nowISO (`chats_a_relire`). Strictly read-only.
func (d *DB) ChatsToReread(ctx context.Context, nowISO, system string, accountID *int64) ([]string, error) {
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	var channels []core.ChannelWindowRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, rerr := rowMap(ctx, c,
			"SELECT id, systeme, compte_id, type, ref_externe, chaud_jusqu_a, reactif_jusqu_a "+
				"FROM canal WHERE (chaud_jusqu_a IS NOT NULL AND chaud_jusqu_a>?) "+
				"OR (reactif_jusqu_a IS NOT NULL AND reactif_jusqu_a>?)",
			nowISO, nowISO)
		if rerr != nil {
			return rerr
		}
		channels = make([]core.ChannelWindowRow, 0, len(rows))
		for _, r := range rows {
			channels = append(channels, core.ChannelWindowRow{
				ID:            mustInt(r, "id"),
				System:        rowString(r, "systeme"),
				AccountID:     intPtr(r, "compte_id"),
				Type:          rowString(r, "type"),
				ExternalRef:   rowString(r, "ref_externe"),
				HotUntil:      rowString(r, "chaud_jusqu_a"),
				ReactiveUntil: rowString(r, "reactif_jusqu_a"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	mine := core.ChannelsOfAccount(channels, system, accountID)
	return core.LoopRefs(core.HotChatRefs(mine, nowISO), core.ReactiveChatRefs(mine, nowISO)), nil
}

// ConfiguredNoteChats returns configured notes chat refs that are already known as `type='notes'`
// in SQLite AND whose "notes" section has already been seeded in the account's cursors
// (`canaux_notes`). Strictly read-only.
func (d *DB) ConfiguredNoteChats(ctx context.Context, system string, accountID int64,
	configuredRaw string) ([]string, error) {
	refs := core.ConfiguredNoteRefs(configuredRaw)
	if len(refs) == 0 {
		return []string{}, nil
	}
	cursors, _, err := d.ReadCursors(ctx, system, accountID)
	if err != nil {
		return nil, err
	}
	if _, seeded := cursors["notes"]; !seeded {
		return []string{}, nil
	}
	known := map[string]bool{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, rerr := rowMap(ctx, c,
			"SELECT ref_externe FROM canal WHERE systeme=? AND type='notes'", system)
		if rerr != nil {
			return rerr
		}
		for _, r := range rows {
			known[rowString(r, "ref_externe")] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if known[ref] {
			out = append(out, ref)
		}
	}
	return out, nil
}

// UpdateHotChats updates `canal.chaud_jusqu_a` on touched chats (`mettre_a_jour_chauds`) and
// returns the total number of currently hot chats.
func (d *DB) UpdateHotChats(ctx context.Context, channelIDs []int64, nowISO string) (int, error) {
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	var count int
	err := d.tx(ctx, func(c *sql.Conn) error {
		matrix, merr := collectionModeRulesOnConn(ctx, c, nowISO)
		if merr != nil {
			return fmt.Errorf("load send matrix: %w", merr)
		}
		batch := &ingestBatch{
			db:     d,
			now:    nowISO,
			matrix: matrix,
			groups: map[int64][]int64{},
		}
		var uerr error
		count, uerr = batch.updateHotChatsOnConn(ctx, c, channelIDs)
		return uerr
	})
	return count, err
}

// updateHotChatsOnConn updates `canal.chaud_jusqu_a` on touched chats inside the open pass
// transaction (`mettre_a_jour_chauds`) and returns the total number of currently hot chats.
func (b *ingestBatch) updateHotChatsOnConn(ctx context.Context, c *sql.Conn, channelIDs []int64) (int, error) {
	for _, cid := range channelIDs {
		ch, err := oneRow(ctx, c, "SELECT id, type, chaud_jusqu_a FROM canal WHERE id=?", cid)
		if err != nil {
			return 0, err
		}
		if ch == nil {
			continue
		}
		ctype := rowString(ch, "type")
		if ctype != core.ChannelTypeChat1a1 && ctype != core.ChannelTypeGroupChat {
			continue
		}
		if err := b.refreshOneHotChatOnConn(ctx, c, cid, ctype, rowString(ch, "chaud_jusqu_a")); err != nil {
			return 0, err
		}
	}
	row, err := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM canal WHERE chaud_jusqu_a>?", b.now)
	if err != nil || row == nil {
		return 0, err
	}
	return int(rowIntValue(row, "n")), nil
}

func (b *ingestBatch) refreshOneHotChatOnConn(ctx context.Context, c *sql.Conn,
	cid int64, ctype, currentUntil string) error {
	rows, err := rowMap(ctx, c,
		"SELECT recu_le, de_titulaire, auteur_personne_id FROM message WHERE canal_id=? "+
			"ORDER BY recu_le DESC LIMIT 20", cid)
	if err != nil {
		return err
	}
	recent := make([]core.HotMessage, 0, len(rows))
	authors := make([]core.HotChatAuthorRow, 0, len(rows))
	for _, r := range rows {
		fromOwner := rowBool(r, "de_titulaire")
		recent = append(recent, core.HotMessage{
			ReceivedAt: rowString(r, "recu_le"),
			FromOwner:  fromOwner,
		})
		authors = append(authors, core.HotChatAuthorRow{
			FromOwner:      fromOwner,
			AuthorPersonID: intPtr(r, "auteur_personne_id"),
		})
	}
	otherPID := core.HotChatInterlocutor(authors)
	covered, _, err := b.autoMandateCoverage(ctx, c, cid, ctype, otherPID, nil)
	if err != nil {
		return err
	}
	nextUntil, err := core.HotUntil(ctype, covered, recent, b.now)
	if err != nil {
		return err
	}
	if nextUntil == currentUntil {
		return nil
	}
	_, err = c.ExecContext(ctx, "UPDATE canal SET chaud_jusqu_a=? WHERE id=?", nullString(nextUntil), cid)
	return err
}

// RecentPassErrors returns up to limit most recent `passe.erreurs` values for the same
// (connecteur, compte_id) as passID (excluding dry-run passes other than passID). Strictly read-only.
func (d *DB) RecentPassErrors(ctx context.Context, passID int64, label string, limit int) ([]string, error) {
	var out []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		out, rerr = recentPassErrorsOnConn(ctx, c, passID, label, limit)
		return rerr
	})
	return out, err
}

func recentPassErrorsOnConn(ctx context.Context, c *sql.Conn, passID int64, label string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := rowMap(ctx, c,
		"SELECT erreurs FROM passe WHERE (mode<>'a_sec' OR id=?) AND connecteur=? "+
			"AND compte_id IS (SELECT compte_id FROM passe WHERE id=?) ORDER BY id DESC LIMIT ?",
		passID, label, passID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, rowString(r, "erreurs"))
	}
	return out, nil
}

// RepeatedWarningsToAlert returns warnings that reached the repeated-warning threshold and have
// not been alerted yet in their current unbroken streak (`_avertissements_a_alerter`). Strictly read-only.
func (d *DB) RepeatedWarningsToAlert(ctx context.Context, family, label string,
	passID int64, statuses []string) ([]RepeatedWarningAlert, error) {
	var out []RepeatedWarningAlert
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		out, rerr = repeatedWarningsToAlertOnConn(ctx, c, family, label, passID, statuses)
		return rerr
	})
	return out, err
}

func repeatedWarningsToAlertOnConn(ctx context.Context, c *sql.Conn, family, label string,
	passID int64, statuses []string) ([]RepeatedWarningAlert, error) {
	repeated := core.RepeatedWarnings(statuses, core.RepeatedWarningThreshold)
	if len(repeated) == 0 {
		return []RepeatedWarningAlert{}, nil
	}
	out := []RepeatedWarningAlert{}
	for _, w := range repeated {
		mark := label + " : " + w.Key
		prev, err := oneRow(ctx, c,
			"SELECT le FROM historique WHERE table_nom='reveil' AND champ='avertissement' "+
				"AND avant=? AND apres=? ORDER BY id DESC LIMIT 1", family, mark)
		if err != nil {
			return nil, err
		}
		if prev != nil {
			sinceRows, err := rowMap(ctx, c,
				"SELECT DISTINCT erreurs FROM passe WHERE connecteur=? AND mode<>'a_sec' AND fin>? "+
					"AND compte_id IS (SELECT compte_id FROM passe WHERE id=?)",
				label, rowString(prev, "le"), passID)
			if err != nil {
				return nil, err
			}
			since := make([]string, 0, len(sinceRows))
			for _, r := range sinceRows {
				since = append(since, rowString(r, "erreurs"))
			}
			if !core.WarningStreakBroken(w.Key, since) {
				continue
			}
		}
		out = append(out, RepeatedWarningAlert{
			Key:   mark,
			Text:  w.Text,
			Count: core.RepeatedWarningThreshold,
		})
	}
	return out, nil
}

// SyncOwnerSettings unions ownerAddresses into `reglage.adresses_titulaire` and refreshes
// `reglage.titulaire_nom` (lot N10).
func (d *DB) SyncOwnerSettings(ctx context.Context, ownerAddresses []string, ownerName string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return d.syncOwnerSettingsOnConn(ctx, c, ownerAddresses, ownerName)
	})
}

// syncOwnerSettingsOnConn unions ownerAddresses into `reglage.adresses_titulaire` and refreshes
// `reglage.titulaire_nom` inside the open pass transaction (lot N10).
func (d *DB) syncOwnerSettingsOnConn(ctx context.Context, c *sql.Conn,
	ownerAddresses []string, ownerName string) error {
	if len(ownerAddresses) > 0 {
		existingVal, err := settingOnConn(ctx, c, "adresses_titulaire")
		if err != nil {
			return err
		}
		existingRaw := ""
		if existingVal != nil {
			existingRaw = valueText(existingVal)
		}
		merged := mergeSortedOwnerAddresses(existingRaw, ownerAddresses)
		if existingVal == nil || merged != existingRaw {
			if err := d.setSettingOnConn(ctx, c, "adresses_titulaire", merged, "code", 0); err != nil {
				return err
			}
		}
	}
	trimmedName := strings.TrimSpace(ownerName)
	if trimmedName != "" {
		currentName, err := settingOnConn(ctx, c, "titulaire_nom")
		if err != nil {
			return err
		}
		if currentName == nil || valueText(currentName) != trimmedName {
			if err := d.setSettingOnConn(ctx, c, "titulaire_nom", trimmedName, "code", 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeSortedOwnerAddresses(existingCSV string, incoming []string) string {
	set := map[string]bool{}
	for _, a := range strings.Split(existingCSV, ",") {
		if trimmed := strings.ToLower(strings.TrimSpace(a)); trimmed != "" {
			set[trimmed] = true
		}
	}
	for _, a := range incoming {
		if trimmed := strings.ToLower(strings.TrimSpace(a)); trimmed != "" {
			set[trimmed] = true
		}
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func uniqueInt64s(in []int64) []int64 {
	seen := make(map[int64]bool, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
