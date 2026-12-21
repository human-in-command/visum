// `person inventory` (ported from `assistant/services_inventaire.py`): every contact of the
// owner, their volumes both ways, and what is known of them. Strictly read-only. The owner
// is identified only by `emetteur` / `de_titulaire` / `est_titulaire`, never by name; the
// aggregation itself is the pure core (`core.AggregateInventory`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// InventoryOptions is the read of `person inventory`.
type InventoryOptions struct {
	Sort        string // volume | recent | nom ("" reads volume)
	Status      string // one of core.InventoryStatusTags, "" for every contact
	Nature      string // one of core.PersonNatures ("" reads humain, the collection default)
	MinMessages *int   // nil reads 1; 0 reads every known human
	Limit       *int   // nil reads 100; 0 lists all
	SummaryOnly bool   // counts by status only
	Location    *time.Location
}

// InventoryNatureWhere is the pure SQL condition on `personne.nature` of the inventory read
// (`person inventory --nature`): "" keeps the collection default (every new sender is created
// `humain`), a known nature filters on it, anything else is refused. The tool never sorts senders
// by itself (#355): the agent lists the candidates, the owner decides with `person nature`.
func InventoryNatureWhere(nature string) (string, error) {
	if nature == "" {
		return "nature='humain'", nil
	}
	if !containsString(core.PersonNatures, nature) {
		return "", fmt.Errorf("%w: --nature: %s", ErrInvalidInventoryNature, strings.Join(core.PersonNatures, ", "))
	}
	return "nature='" + nature + "'", nil
}

// InventoryReceived counts what a contact received, per family plus the total.
type InventoryReceived struct {
	Mail    int `json:"mail"`
	Chat1a1 int `json:"chat_1a1"`
	Group   int `json:"groupe"`
	Total   int `json:"total"`
}

// InventorySent counts what the owner sent a contact directly, per family plus the total.
type InventorySent struct {
	Mail    int `json:"mail"`
	Chat1a1 int `json:"chat_1a1"`
	Total   int `json:"total"`
}

// MandateRef is one mode-matrix row about the contact (`v_matrice`).
type MandateRef struct {
	Rule    int64  `json:"rule"`
	Send    string `json:"send"`
	Mark    string `json:"mark"`
	Mandate *int64 `json:"mandate"`
}

// FollowRef is one follow-up rule on the contact.
type FollowRef struct {
	Rule  int64  `json:"rule"`
	Level string `json:"level"`
}

// InventoryLine is one contact of the inventory, as `person inventory` shows it.
type InventoryLine struct {
	ID                  int64             `json:"id"`
	Slug                string            `json:"slug"`
	Name                string            `json:"name"`
	Received            InventoryReceived `json:"received"`
	Sent                InventorySent     `json:"sent"`
	SentGroups          int               `json:"sent_groups"`
	Volume              int               `json:"volume"`
	First               *string           `json:"first"`
	Last                *string           `json:"last"`
	Channels            map[string]int    `json:"channels"`
	ChannelTitles       []string          `json:"channel_titles"`
	Topics              []string          `json:"topics"`
	Links               []string          `json:"links"`
	Card                bool              `json:"card"`
	Trust               *string           `json:"trust"`
	Style               string            `json:"style"`
	OwnStyle            bool              `json:"own_style"`
	Mandate             []MandateRef      `json:"mandate"`
	FollowUp            []FollowRef       `json:"follow"`
	PresentedToOwner    bool              `json:"presented_to_owner"`
	PresentationReasons []string          `json:"presentation_reasons"`
	Statuses            []string          `json:"statuses"`
}

// UnattachedInfo counts the one-to-one chats where the owner wrote with no interlocutor.
type UnattachedInfo struct {
	Channels      int                `json:"channels"`
	OwnerMessages int                `json:"owner_messages"`
	Detail        []UnattachedDetail `json:"detail"`
}

// UnattachedDetail is one such channel.
type UnattachedDetail struct {
	Channel       int64   `json:"channel"`
	Title         *string `json:"title"`
	OwnerMessages int     `json:"owner_messages"`
	Reason        string  `json:"reason"`
}

// InventoryResult is the answer of `person inventory`.
type InventoryResult struct {
	Total       int                    `json:"total"`
	Shown       int                    `json:"shown"`
	Sort        string                 `json:"sort"`
	Status      *string                `json:"status"`
	Nature      *string                `json:"nature"`
	MinMessages int                    `json:"min_messages"`
	Summary     *core.InventorySummary `json:"summary,omitempty"`
	Unattached  UnattachedInfo         `json:"unattached"`
	Lines       []InventoryLine        `json:"contacts"`
}

func int64SetFromRows(rows []map[string]any, key string) map[int64]bool {
	set := map[int64]bool{}
	for _, row := range rows {
		if value, ok := mapInt(row, key); ok && value != 0 {
			set[value] = true
		}
	}
	return set
}

// PersonInventory is `person inventory` (services_inventaire.cmd_inventaire).
func (d *DB) PersonInventory(ctx context.Context, opts InventoryOptions) (InventoryResult, error) {
	sortBy := opts.Sort
	if sortBy == "" {
		sortBy = "volume"
	}
	if !containsString(core.InventorySorts, sortBy) {
		return InventoryResult{}, fmt.Errorf("%w: --sort: %s", ErrInvalidInventorySort, strings.Join(core.InventorySorts, ", "))
	}
	if opts.Status != "" && !containsString(core.InventoryStatusTags, opts.Status) {
		return InventoryResult{}, fmt.Errorf("%w: --status: %s", ErrInvalidInventoryStatus, strings.Join(core.InventoryStatusTags, ", "))
	}
	natureWhere, err := InventoryNatureWhere(opts.Nature)
	if err != nil {
		return InventoryResult{}, err
	}
	minMessages := 1
	if opts.MinMessages != nil {
		minMessages = *opts.MinMessages
	}
	loc := opts.Location

	result := InventoryResult{Sort: sortBy, MinMessages: minMessages, Lines: []InventoryLine{}}
	if opts.Status != "" {
		status := opts.Status
		result.Status = &status
	}
	if opts.Nature != "" {
		nature := opts.Nature
		result.Nature = &nature
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		ownerRow, err := oneRow(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
		if err != nil {
			return err
		}
		var ownerID int64
		if ownerRow != nil {
			ownerID, _ = mapInt(ownerRow, "id")
		}
		messageRows, err := rowMap(ctx, c, `SELECT m.id, m.canal_id, c.type AS canal_type, m.auteur_personne_id,
			m.emetteur, m.de_titulaire, m.recu_le, m.sujet_id, m.dossier_id
			FROM message m JOIN canal c ON c.id=m.canal_id
			WHERE c.type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe')`)
		if err != nil {
			return err
		}
		messages := make([]core.InventoryMessage, 0, len(messageRows))
		for _, row := range messageRows {
			author, _ := mapInt(row, "auteur_personne_id")
			sender := ""
			senderKnown := false
			if value, ok := mapText(row, "emetteur"); ok {
				sender, senderKnown = value, true
			}
			msg := core.InventoryMessage{
				ID: mustInt(row, "id"), ChannelID: mustInt(row, "canal_id"), ChannelType: rowString(row, "canal_type"),
				AuthorPersonID: author, Sender: sender, SenderKnown: senderKnown,
				FromOwner:  mustInt(row, "de_titulaire") != 0,
				ReceivedAt: rowString(row, "recu_le"),
			}
			if value, ok := mapInt(row, "sujet_id"); ok {
				msg.TopicID, msg.TopicKnown = value, true
			}
			if value, ok := mapInt(row, "dossier_id"); ok {
				msg.CaseID, msg.CaseKnown = value, true
			}
			messages = append(messages, msg)
		}
		destRows, err := rowMap(ctx, c, "SELECT message_id, personne_id FROM message_destinataire WHERE personne_id IS NOT NULL")
		if err != nil {
			return err
		}
		recipients := map[int64][]int64{}
		for _, row := range destRows {
			if mid, ok := mapInt(row, "message_id"); ok {
				if pid, ok := mapInt(row, "personne_id"); ok {
					recipients[mid] = append(recipients[mid], pid)
				}
			}
		}
		memberRows, err := rowMap(ctx, c, "SELECT canal_id, personne_id FROM canal_membre WHERE personne_id IS NOT NULL AND parti_le IS NULL")
		if err != nil {
			return err
		}
		members := map[int64][]int64{}
		for _, row := range memberRows {
			if cid, ok := mapInt(row, "canal_id"); ok {
				if pid, ok := mapInt(row, "personne_id"); ok {
					members[cid] = append(members[cid], pid)
				}
			}
		}
		addresses, err := ownerAddresses(ctx, c)
		if err != nil {
			return err
		}
		freeMembers, err := freeMembersByChannel(ctx, c, addresses)
		if err != nil {
			return err
		}
		unattached := map[int64]*core.UnattachedChannel{}
		agg := core.AggregateInventory(messages, recipients, members, ownerID, freeMembers, unattached)

		peopleRows, err := rowMap(ctx, c, "SELECT * FROM personne WHERE "+natureWhere+" AND est_titulaire=0 AND archive_le IS NULL")
		if err != nil {
			return err
		}
		topicLabels, err := labelMap(ctx, c, "SELECT id, libelle FROM sujet")
		if err != nil {
			return err
		}
		caseTitles, err := labelMap(ctx, c, "SELECT id, titre FROM dossier")
		if err != nil {
			return err
		}
		channelTitles, err := labelMap(ctx, c, "SELECT id, titre FROM canal")
		if err != nil {
			return err
		}
		faitRows, err := rowMap(ctx, c, "SELECT personne_id FROM fait_personne WHERE valide_au IS NULL")
		if err != nil {
			return err
		}
		hasFacts := int64SetFromRows(faitRows, "personne_id")
		confRows, err := rowMap(ctx, c, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL ORDER BY id")
		if err != nil {
			return err
		}
		trustByPerson := map[int64]string{}
		for _, row := range confRows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				trustByPerson[pid] = rowString(row, "niveau")
			}
		}
		matrixRows, err := rowMap(ctx, c, "SELECT id, personne_id, envoi, marque, mandat_id FROM v_matrice WHERE personne_id IS NOT NULL")
		if err != nil {
			return err
		}
		mandates := map[int64][]MandateRef{}
		for _, row := range matrixRows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				mandates[pid] = append(mandates[pid], MandateRef{
					Rule: mustInt(row, "id"), Send: rowString(row, "envoi"), Mark: rowString(row, "marque"),
					Mandate: intPtr(row, "mandat_id"),
				})
			}
		}
		followRows, err := rowMap(ctx, c, "SELECT id, personne_id, niveau FROM follow_rule WHERE valide_au IS NULL AND axe='sender' AND personne_id IS NOT NULL")
		if err != nil {
			return err
		}
		followUp := map[int64][]FollowRef{}
		for _, row := range followRows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				followUp[pid] = append(followUp[pid], FollowRef{Rule: mustInt(row, "id"), Level: rowString(row, "niveau")})
			}
		}
		personTopics, err := multiLabelMap(ctx, c,
			"SELECT ps.personne_id, s.libelle AS label FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id WHERE ps.valide_au IS NULL", "personne_id", "label")
		if err != nil {
			return err
		}
		personCases, err := multiLabelMap(ctx, c,
			"SELECT dp.personne_id, d.titre AS label FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id", "personne_id", "label")
		if err != nil {
			return err
		}
		personLinks, err := multiLabelMap(ctx, c,
			"SELECT objet_id, libelle AS label FROM lien WHERE objet_table='personne' AND libelle IS NOT NULL", "objet_id", "label")
		if err != nil {
			return err
		}
		presentations, err := presentationReasons(ctx, c)
		if err != nil {
			return err
		}
		styleRowsRaw, err := rowMap(ctx, c,
			"SELECT id, personne_id, groupe_id, canal_type, canal_id, sujet_id, statut, tutoiement, registre, longueur, emojis, ouverture, cloture, langue, notes, exemples "+
				"FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse'")
		if err != nil {
			return err
		}
		styles := make([]styleRow, 0, len(styleRowsRaw))
		for _, row := range styleRowsRaw {
			sr := styleRow{id: mustInt(row, "id"), status: rowString(row, "statut"), informative: styleInformative(row)}
			if value, ok := mapInt(row, "personne_id"); ok {
				sr.personID, sr.hasPerson = value, true
			}
			if value, ok := mapInt(row, "groupe_id"); ok {
				sr.groupID, sr.hasGroup = value, true
			}
			if value, ok := mapText(row, "canal_type"); ok {
				sr.channelType, sr.hasChannelType = value, true
			}
			if value, ok := mapInt(row, "canal_id"); ok {
				sr.channelID, sr.hasChannel = value, true
			}
			if value, ok := mapInt(row, "sujet_id"); ok {
				sr.topicID, sr.hasTopic = value, true
			}
			styles = append(styles, sr)
		}
		groupRows, err := rowMap(ctx, c, "SELECT personne_id, groupe_id FROM groupe_membre WHERE valide_au IS NULL")
		if err != nil {
			return err
		}
		groupsOf := map[int64]map[int64]bool{}
		for _, row := range groupRows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				if groupsOf[pid] == nil {
					groupsOf[pid] = map[int64]bool{}
				}
				if gid, ok := mapInt(row, "groupe_id"); ok {
					groupsOf[pid][gid] = true
				}
			}
		}

		rows := []core.InventoryRow{}
		lineOf := map[int64]InventoryLine{}
		for _, person := range peopleRows {
			pid := mustInt(person, "id")
			entry := agg[pid]
			if entry == nil {
				entry = core.NewInventoryEntry()
			}
			channelTypes := []string{}
			for _, pair := range []struct {
				kind, fam string
			}{{"conversation_mail", core.FamilyMail}, {"chat_1a1", core.FamilyChat1a1}, {"chat_groupe", core.FamilyGroup}} {
				if len(entry.ChannelIDs[pair.fam]) > 0 {
					channelTypes = append(channelTypes, pair.kind)
				}
			}
			_, trustKnown := trustByPerson[pid]
			trust := trustByPerson[pid]
			hasCard := hasFacts[pid] || (trustKnown && trust != "" && trust != "a_qualifier")
			validation, own := inventoryStyleValidation(styles, pid, groupsOf[pid], channelTypes)
			styleArg := validation
			if validation == "valide" && !own {
				styleArg = "valide_par_defaut"
			}
			mandateRefs := mandates[pid]
			if mandateRefs == nil {
				mandateRefs = []MandateRef{}
			}
			reasons := presentations[pid]
			presentedReasons := reasons
			if len(presentedReasons) == 0 {
				presentedReasons = []string{"never presented"}
			}
			statuses := core.InventoryStatuses(hasCard, trust, trustKnown, styleArg, len(mandateRefs) > 0, len(reasons) > 0)

			counts := map[string]int{}
			for sid, n := range entry.TopicCounts {
				if label, ok := topicLabels[sid]; ok {
					counts[label] += n
				}
			}
			for did, n := range entry.CaseCounts {
				if title, ok := caseTitles[did]; ok {
					label := fmt.Sprintf("case: %s", title)
					counts[label] += n
				}
			}
			for _, label := range personTopics[pid] {
				if _, ok := counts[label]; !ok {
					counts[label] = 0
				}
			}
			for _, title := range personCases[pid] {
				label := fmt.Sprintf("case: %s", title)
				if _, ok := counts[label]; !ok {
					counts[label] = 0
				}
			}
			type labelCount struct {
				label string
				n     int
			}
			pairs := []labelCount{}
			for label, n := range counts {
				pairs = append(pairs, labelCount{label, n})
			}
			sort.Slice(pairs, func(i, j int) bool {
				if pairs[i].n != pairs[j].n {
					return pairs[i].n > pairs[j].n
				}
				return pairs[i].label < pairs[j].label
			})
			topics := []string{}
			for i, pair := range pairs {
				if i == 6 {
					break
				}
				topics = append(topics, pair.label)
			}
			titleSet := map[string]bool{}
			for _, fam := range []string{core.FamilyMail, core.FamilyChat1a1, core.FamilyGroup} {
				for cid := range entry.ChannelIDs[fam] {
					if title, ok := channelTitles[cid]; ok && title != "" {
						titleSet[title] = true
					}
				}
			}
			titles := []string{}
			for title := range titleSet {
				titles = append(titles, title)
			}
			sort.Strings(titles)
			channelTitlesShown := []string{}
			for i, title := range titles {
				if i == 5 {
					break
				}
				channelTitlesShown = append(channelTitlesShown, core.PreviewText(title, 60))
			}
			links := []string{}
			for i, label := range personLinks[pid] {
				if i == 3 {
					break
				}
				links = append(links, core.PreviewText(label, 60))
			}
			followRefs := followUp[pid]
			if followRefs == nil {
				followRefs = []FollowRef{}
			}
			var trustPtr *string
			if trustKnown {
				value := trust
				trustPtr = &value
			}
			lastISO := ""
			if entry.HasLast {
				lastISO = entry.Last
			}
			rows = append(rows, core.InventoryRow{
				PersonID: pid, Name: rowString(person, "nom"), Volume: entry.Volume(),
				LastISO: lastISO, ReceivedTotal: entry.ReceivedTotal(), SentTotal: entry.SentTotal(),
				Statuses: statuses,
			})
			lineOf[pid] = InventoryLine{
				ID: pid, Slug: rowString(person, "slug"), Name: rowString(person, "nom"),
				Received:   InventoryReceived{Mail: entry.ReceivedMail, Chat1a1: entry.ReceivedChat, Group: entry.ReceivedGroup, Total: entry.ReceivedTotal()},
				Sent:       InventorySent{Mail: entry.SentMail, Chat1a1: entry.SentChat, Total: entry.SentTotal()},
				SentGroups: entry.SentGroups,
				Volume:     entry.Volume(),
				First:      localPtr(entry.First, loc), Last: localPtr(entry.Last, loc),
				Channels: map[string]int{
					core.FamilyMail:    len(entry.ChannelIDs[core.FamilyMail]),
					core.FamilyChat1a1: len(entry.ChannelIDs[core.FamilyChat1a1]),
					core.FamilyGroup:   len(entry.ChannelIDs[core.FamilyGroup]),
				},
				ChannelTitles: channelTitlesShown, Topics: topics, Links: links,
				Card: hasCard, Trust: trustPtr, Style: validation, OwnStyle: own,
				Mandate: mandateRefs, FollowUp: followRefs,
				PresentedToOwner: len(reasons) > 0, PresentationReasons: presentedReasons,
				Statuses: statuses,
			}
		}

		filtered := core.FilterInventoryRows(rows, "", minMessages)
		// unattached detail, with channel titles
		detail := []UnattachedDetail{}
		ownerMessages := 0
		ids := []int64{}
		for cid := range unattached {
			ids = append(ids, cid)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, cid := range ids {
			line := unattached[cid]
			ownerMessages += line.Messages
			var title *string
			if t, ok := channelTitles[cid]; ok && t != "" {
				preview := core.PreviewText(t, 60)
				title = &preview
			}
			detail = append(detail, UnattachedDetail{Channel: cid, Title: title, OwnerMessages: line.Messages, Reason: line.Reason})
		}
		result.Unattached = UnattachedInfo{Channels: len(unattached), OwnerMessages: ownerMessages, Detail: detail}
		if opts.SummaryOnly {
			summary := core.SummarizeInventory(filtered)
			result.Summary = &summary
			result.Total = len(filtered)
			result.Shown = 0
			return nil
		}
		chosen := core.SortInventoryRows(core.FilterInventoryRows(filtered, opts.Status, 0), sortBy)
		result.Total = len(chosen)
		limit := 100
		if opts.Limit != nil {
			limit = *opts.Limit
		}
		if limit > 0 && len(chosen) > limit {
			chosen = chosen[:limit]
		}
		for _, row := range chosen {
			result.Lines = append(result.Lines, lineOf[row.PersonID])
		}
		result.Shown = len(result.Lines)
		return nil
	})
	if err != nil {
		return InventoryResult{}, err
	}
	return result, nil
}
