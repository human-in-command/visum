// Local context reading for `preflight open` (ported from `_personne`, `historique_style`, `dossiers`, `garde`,
// `reactions_titulaire`, `ligne_images` and `_evaluer_qualification` metadata of `assistant/services_preflight.py`).
// Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PreflightContextBundle holds all SQLite-read context needed to assemble alerts, styles, qualification, and activity.
type PreflightContextBundle struct {
	ExtraRecipients   []string
	MissingRecipients []string
	Cases             []core.PreflightCase
	AlertPeople       []core.PreflightPerson
	QualCards         []core.PersonCard
	Styles            []core.Value
	GuardTypes        []string
	AutoSuspended     bool
	OwnerReactions    []core.OwnerReaction
	MessageImageIDs   []int64
	SpaceSlug         string
	SpaceCategory     string
	OwnerAddresses    []string
	OwnerName         string
	ActivityPreview   *core.ActivityPreview
	FreshnessReport   *core.FreshnessReport
	ActivityMaxID     *int64
}

// PreflightContextInput is what `PreflightContextData` reads local context from for `preflight open`.
type PreflightContextInput struct {
	Channel        PreflightChannelFull
	People         []PreflightPersonRow
	PersonIDs      []int64
	TopicID        *int64
	Message        *PreflightMessageRow
	Action         string
	IsMail         bool
	MailRecipients []core.MailRecipientDetail
	Now            string
	FreshnessMin   int
	SupportsChats  func(provider string) bool
	Location       *time.Location
	Translator     *core.Translator
}

// PreflightContextData reads all local context for `preflight open` in read-only queries.
func (d *DB) PreflightContextData(ctx context.Context, in PreflightContextInput) (PreflightContextBundle, error) {
	var out PreflightContextBundle
	err := d.readConn(ctx, func(c *sql.Conn) error {
		if err := readRecipientsAndCasesOnConn(ctx, c, in.Channel, in.PersonIDs, in.TopicID, in.Message, in.IsMail, &out); err != nil {
			return err
		}
		if err := readPeopleAndStylesOnConn(ctx, c, in.Channel, in.People, in.TopicID, in.Translator, &out); err != nil {
			return err
		}
		if err := readGuardsAndMessageExtrasOnConn(ctx, c, in.Channel, in.Message, in.Action, &out); err != nil {
			return err
		}
		return readQualMetaOnConn(ctx, c, in.Channel, &out)
	})
	if err != nil {
		return out, err
	}
	out.QualCards = appendMailQualCards(out.QualCards, in.MailRecipients)
	if in.Action != core.PreflightActionAgenda && !slices.Contains(core.ActivityExcludedChannelTypes, in.Channel.Type) {
		if err := d.readOpenActivity(ctx, in, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

// appendMailQualCards adds mail recipient cards not already present in the qualification card list.
func appendMailQualCards(cards []core.PersonCard, mailRecipients []core.MailRecipientDetail) []core.PersonCard {
	if len(mailRecipients) == 0 {
		return cards
	}
	seenPIDs := map[int64]bool{}
	for _, card := range cards {
		if card.ID != nil {
			seenPIDs[*card.ID] = true
		}
	}
	for _, rec := range mailRecipients {
		if rec.PersonID != nil && seenPIDs[*rec.PersonID] {
			continue
		}
		name := rec.Name
		if name == "" {
			name = rec.Address
		}
		cards = append(cards, core.PersonCard{
			ID: rec.PersonID, Slug: rec.Address, Name: name, Address: rec.Address,
			Addresses: []string{rec.Address}, Nature: "humain",
		})
	}
	return cards
}

func readRecipientsAndCasesOnConn(ctx context.Context, c *sql.Conn, channel PreflightChannelFull, pids []int64,
	topicID *int64, msg *PreflightMessageRow, isMail bool, out *PreflightContextBundle) error {
	if !isMail {
		if err := readRecipientDeltaOnConn(ctx, c, channel, pids, msg, out); err != nil {
			return err
		}
	}
	return readOpenCasesOnConn(ctx, c, pids, topicID, out)
}

func readRecipientDeltaOnConn(ctx context.Context, c *sql.Conn, channel PreflightChannelFull, pids []int64,
	msg *PreflightMessageRow, out *PreflightContextBundle) error {
	chMap := map[string]any{"id": channel.ID, "type": channel.Type}
	var authorID *int64
	if msg != nil {
		authorID = msg.AuthorPersonID
	}
	inter, err := governanceInterlocutors(ctx, c, chMap, authorID)
	if err != nil {
		return err
	}
	var realIDs []int64
	for _, who := range inter {
		if who.PersonID != nil {
			realIDs = append(realIDs, *who.PersonID)
		}
	}
	if len(realIDs) == 0 {
		return nil
	}
	extra, err := missingPersonNamesOnConn(ctx, c, pids, realIDs)
	if err != nil {
		return err
	}
	missing, err := missingPersonNamesOnConn(ctx, c, realIDs, pids)
	if err != nil {
		return err
	}
	out.ExtraRecipients = append(out.ExtraRecipients, extra...)
	out.MissingRecipients = append(out.MissingRecipients, missing...)
	return nil
}

func missingPersonNamesOnConn(ctx context.Context, c *sql.Conn, wanted, present []int64) ([]string, error) {
	var names []string
	for _, id := range wanted {
		if slices.Contains(present, id) {
			continue
		}
		r, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		name := ""
		if r != nil {
			name = rowString(r, "nom")
		}
		names = append(names, name)
	}
	return names, nil
}

// preflightOpenCasesSQL is the open-case query of `preflight open`, sealed-only cases hidden (#695): they
// exist solely for sealed persons. Pure SQL text.
func preflightOpenCasesSQL(inClause string) string {
	return "SELECT DISTINCT d.id, d.titre, d.etat, d.ne_jamais_relancer FROM dossier d " +
		"LEFT JOIN dossier_personne dp ON dp.dossier_id=d.id WHERE d.etat NOT IN ('clos','abandonne') AND " +
		"(dp.personne_id IN (" + inClause + ") OR d.sujet_id IS ?) AND " + unsealedCaseCondition("d") + " ORDER BY d.id"
}

// preflightStyleLinesSQL is the style query of `preflight open`, styles scoped to a sealed person or a
// sealed conversation hidden (#695): their notes and quoted examples stay out of the resolution. Pure SQL
// text.
func preflightStyleLinesSQL() string {
	return "SELECT * FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse' AND " +
		unsealedStyleCondition("style_titulaire") + " ORDER BY id"
}

func readOpenCasesOnConn(ctx context.Context, c *sql.Conn, pids []int64, topicID *int64,
	out *PreflightContextBundle) error {
	inClause := "NULL"
	params := []any{}
	if len(pids) > 0 {
		inClause = placeHolders(len(pids))
		params = append(params, intArgs(pids)...)
	}
	tid := int64(-1)
	if topicID != nil {
		tid = *topicID
	}
	params = append(params, tid)
	rows, err := rowMap(ctx, c, preflightOpenCasesSQL(inClause), params...)
	if err != nil {
		return err
	}
	for _, r := range rows {
		out.Cases = append(out.Cases, core.PreflightCase{
			ID: mustInt(r, "id"), Title: rowString(r, "titre"), State: rowString(r, "etat"),
			NeverFollowUp: mustInt(r, "ne_jamais_relancer") != 0,
		})
	}
	return nil
}

func readPeopleAndStylesOnConn(ctx context.Context, c *sql.Conn, channel PreflightChannelFull,
	people []PreflightPersonRow, topicID *int64, tr *core.Translator, out *PreflightContextBundle) error {
	styleRows, err := rowMap(ctx, c, preflightStyleLinesSQL())
	if err != nil {
		return err
	}
	styleLines := make([]core.StyleLine, len(styleRows))
	for i, r := range styleRows {
		styleLines[i] = styleLineOf(r)
	}
	allStyles, err := rowMap(ctx, c, "SELECT id, tutoiement, registre, longueur, emojis, ouverture, cloture, langue, notes, statut, remplace_id FROM style_titulaire")
	if err != nil {
		return err
	}
	styleByID := make(map[int64]core.VersionRow, len(allStyles))
	for _, r := range allStyles {
		id := mustInt(r, "id")
		styleByID[id] = core.VersionRow{
			ID: id, ReplacesID: mustInt(r, "remplace_id"),
			Value: core.StyleSummary(core.StyleRow{
				Tutoiement: rowString(r, "tutoiement"), Registre: rowString(r, "registre"),
				Longueur: rowString(r, "longueur"), Emojis: rowString(r, "emojis"),
				Langue: rowString(r, "langue"), Opening: rowString(r, "ouverture"),
				Closing: rowString(r, "cloture"), Notes: rowString(r, "notes"), Status: rowString(r, "statut"),
			}),
		}
	}
	for _, pe := range people {
		styleVal := ""
		if !pe.IsOwner {
			pid := pe.ID
			groups, err := governanceGroupIDs(ctx, c, &pid)
			if err != nil {
				return err
			}
			cid := channel.ID
			res := core.ResolveStyle(styleLines, core.StyleContext{PersonID: &pid, Groups: groups,
				ChannelID: &cid, ChannelType: channel.Type, TopicID: topicID}, tr)
			styleVal = res.Validation
			hist := styleHistoryMarker(res.UsedLines, styleByID)
			out.Styles = append(out.Styles, core.PreflightStyleValue(pe.Name, res, hist, tr))
		}
		if err := appendPersonCardOnConn(ctx, c, pe, styleVal, out); err != nil {
			return err
		}
	}
	return nil
}

func styleHistoryMarker(lineIDs []int64, byID map[int64]core.VersionRow) string {
	var markers []core.StyleMarkerLine
	for _, lid := range lineIDs {
		cur, ok := byID[lid]
		if !ok || cur.ReplacesID == 0 {
			continue
		}
		if marker, ok := core.VersionMarker(core.ReplaceChain(lid, byID), core.MaxVersionValue); ok {
			markers = append(markers, core.StyleMarkerLine{ID: lid, Marker: marker})
		}
	}
	out, _ := core.StyleMarker(markers)
	return out
}

func appendPersonCardOnConn(ctx context.Context, c *sql.Conn, pe PreflightPersonRow, styleValidation string,
	out *PreflightContextBundle) error {
	v, err := oneRow(ctx, c, "SELECT fonction, organisation FROM v_index WHERE personne_id=?", pe.ID)
	if err != nil {
		return err
	}
	conf, err := oneRow(ctx, c, "SELECT niveau FROM confiance WHERE personne_id=? AND valide_au IS NULL ORDER BY id DESC LIMIT 1", pe.ID)
	if err != nil {
		return err
	}
	trust := ""
	if conf != nil {
		trust = rowString(conf, "niveau")
	}
	uncertainRows, err := rowMap(ctx, c, "SELECT attribut, valeur, source FROM fait_personne WHERE personne_id=? AND "+
		"valide_au IS NULL AND source IN ('suppose','deduit') ORDER BY attribut", pe.ID)
	if err != nil {
		return err
	}
	uncertain := make([]string, len(uncertainRows))
	for i, f := range uncertainRows {
		uncertain[i] = fmt.Sprintf("%s=%s (%s)", rowString(f, "attribut"), rowString(f, "valeur"), rowString(f, "source"))
	}
	out.AlertPeople = append(out.AlertPeople, core.PreflightPerson{
		Name: pe.Name, IsOwner: pe.IsOwner, Trust: trust, StyleValidation: styleValidation, UncertainFacts: uncertain,
	})
	factRows, err := rowMap(ctx, c, "SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL", pe.ID)
	if err != nil {
		return err
	}
	facts := make([]core.QualificationFact, len(factRows))
	for i, f := range factRows {
		facts[i] = core.QualificationFact{Attribute: rowString(f, "attribut"), Value: rowString(f, "valeur")}
	}
	mailRows, err := rowMap(ctx, c, "SELECT valeur FROM identite WHERE personne_id=? AND type='mail' AND valide_au IS NULL", pe.ID)
	if err != nil {
		return err
	}
	mails := make([]string, len(mailRows))
	for i, m := range mailRows {
		mails[i] = rowString(m, "valeur")
	}
	pid := pe.ID
	fn, org := "", ""
	if v != nil {
		fn, org = rowString(v, "fonction"), rowString(v, "organisation")
	}
	out.QualCards = append(out.QualCards, core.PersonCard{
		ID: &pid, Slug: pe.Slug, Name: pe.Name, Addresses: mails, IsOwner: pe.IsOwner,
		Nature: pe.Nature, Trust: trust, Function: fn, Organization: org, Facts: facts, StyleValidation: styleValidation,
	})
	return nil
}

func readGuardsAndMessageExtrasOnConn(ctx context.Context, c *sql.Conn, channel PreflightChannelFull,
	msg *PreflightMessageRow, action string, out *PreflightContextBundle) error {
	guards, err := rowMap(ctx, c, "SELECT type FROM canal_garde WHERE canal_id=? AND valide_au IS NULL", channel.ID)
	if err != nil {
		return err
	}
	for _, g := range guards {
		if t := rowString(g, "type"); t != "" && !slices.Contains(out.GuardTypes, t) {
			out.GuardTypes = append(out.GuardTypes, t)
		}
	}
	susp, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='auto_suspendu'")
	if err != nil {
		return err
	}
	out.AutoSuspended = susp != nil && rowString(susp, "valeur") == "1"
	if msg != nil && (action == core.PreflightActionMessage || action == core.PreflightActionMail) {
		rRows, err := rowMap(ctx, c, "SELECT message_id, reaction, le FROM message_reaction WHERE emetteur='titulaire' "+
			"AND retiree_le IS NULL AND message_id=? ORDER BY le", msg.ID)
		if err != nil {
			return err
		}
		for _, r := range rRows {
			out.OwnerReactions = append(out.OwnerReactions, core.OwnerReaction{
				MessageID: mustInt(r, "message_id"), Reaction: rowString(r, "reaction"), At: rowString(r, "le"),
			})
		}
		imgRows, err := rowMap(ctx, c, "SELECT id FROM piece WHERE genre='image' AND message_id=?", msg.ID)
		if err != nil {
			return err
		}
		for _, r := range imgRows {
			out.MessageImageIDs = append(out.MessageImageIDs, mustInt(r, "id"))
		}
	}
	return nil
}

func readQualMetaOnConn(ctx context.Context, c *sql.Conn, channel PreflightChannelFull, out *PreflightContextBundle) error {
	if channel.SpaceID != nil {
		esp, err := oneRow(ctx, c, "SELECT slug, categorie FROM espace WHERE id=?", *channel.SpaceID)
		if err != nil {
			return err
		}
		if esp != nil {
			out.SpaceSlug, out.SpaceCategory = rowString(esp, "slug"), rowString(esp, "categorie")
		}
	}
	if row, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='adresses_titulaire'"); err != nil {
		return err
	} else if row != nil {
		for _, addr := range strings.Split(rowString(row, "valeur"), ",") {
			if addr != "" {
				out.OwnerAddresses = append(out.OwnerAddresses, addr)
			}
		}
	}
	if row, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='titulaire_nom'"); err != nil {
		return err
	} else if row != nil {
		out.OwnerName = rowString(row, "valeur")
	}
	return nil
}
