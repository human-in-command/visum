// Attendees of an agenda event (ported from `_Infos` and `presents` of
// `assistant/services_agenda.py`): the organizer and the participants, resolved read-only — by the
// owner's addresses, by their record, or by a known mail identity; never by their name, which gives
// only a hint of labels. The pointed-out facts (management, client) are the recorded ones only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type agendaPersonInfo struct {
	isOwner  bool
	category *string
	facts    map[string]string
}

// agendaPeopleInfo caches person records and the owner's addresses for one command read.
type agendaPeopleInfo struct {
	seal       *agendaSeal // for shownAgendaAttendees
	sealRead   bool
	cache      map[int64]agendaPersonInfo
	ownerAddrs map[string]bool
	nameIndex  map[string][]int64
	loaded     bool
	category   string // the category as the call is shown it (#930)
}

func newAgendaPeopleInfo(ctx context.Context, c *sql.Conn) (*agendaPeopleInfo, error) {
	infos := &agendaPeopleInfo{
		cache: map[int64]agendaPersonInfo{}, ownerAddrs: map[string]bool{},
	}
	var err error
	if infos.category, err = shownCategoryOnConn(ctx, c); err != nil {
		return nil, err
	}
	raw := ""
	if setting, ok, err := agendaSettingOnConn(ctx, c, "adresses_titulaire"); err == nil && ok {
		raw = setting
	} else if err != nil {
		return nil, err
	}
	for _, addr := range strings.Split(strings.ToLower(raw), ",") {
		addr = strings.TrimSpace(addr)
		if addr != "" {
			infos.ownerAddrs[addr] = true
		}
	}
	return infos, nil
}

// agendaSettingOnConn reads one setting as text on an open connection (value, present).
func agendaSettingOnConn(ctx context.Context, c *sql.Conn, key string) (string, bool, error) {
	value, err := settingOnConn(ctx, c, key)
	if err != nil {
		return "", false, err
	}
	if value == nil {
		return "", false, nil
	}
	switch text := value.(type) {
	case string:
		return text, true, nil
	case []byte:
		return string(text), true, nil
	default:
		return "", false, nil
	}
}
func (infos *agendaPeopleInfo) person(ctx context.Context, c *sql.Conn, personID int64) (agendaPersonInfo, error) {
	if cached, ok := infos.cache[personID]; ok {
		return cached, nil
	}
	info := agendaPersonInfo{facts: map[string]string{}}
	row, err := oneRow(ctx, c, "SELECT "+infos.category+" AS categorie, est_titulaire FROM personne WHERE id=?", personID)
	if err != nil {
		return info, err
	}
	if row != nil {
		info.isOwner = mustInt(row, "est_titulaire") != 0
		info.category = textPtr(row, "categorie")
	}
	factRows, err := rowMap(ctx, c,
		"SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL", personID)
	if err != nil {
		return info, err
	}
	for _, fact := range factRows {
		info.facts[rowString(fact, "attribut")] = rowString(fact, "valeur")
	}
	infos.cache[personID] = info
	return info, nil
}

func (infos *agendaPeopleInfo) indexNames(ctx context.Context, c *sql.Conn) error {
	if infos.loaded {
		return nil
	}
	infos.nameIndex = map[string][]int64{}
	people, err := rowMap(ctx, c, "SELECT id, nom FROM personne WHERE archive_le IS NULL")
	if err != nil {
		return err
	}
	for _, row := range people {
		key := core.NormalizeName(rowString(row, "nom"))
		infos.nameIndex[key] = append(infos.nameIndex[key], mustInt(row, "id"))
	}
	aliases, err := rowMap(ctx, c,
		"SELECT a.personne_id AS id, a.alias_normalise AS a FROM personne_alias a "+
			"JOIN personne p ON p.id=a.personne_id WHERE p.archive_le IS NULL")
	if err != nil {
		return err
	}
	for _, row := range aliases {
		id, _ := mapInt(row, "id")
		key := rowString(row, "a")
		if !containsInt64(infos.nameIndex[key], id) {
			infos.nameIndex[key] = append(infos.nameIndex[key], id)
		}
	}
	infos.loaded = true
	return nil
}

func containsInt64(list []int64, v int64) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

// resolve maps one attendee (name, mail, record id) to its person, owner flag and attachment way.
func (infos *agendaPeopleInfo) resolve(ctx context.Context, c *sql.Conn, name, mail string, personID *int64) (*int64, bool, *string, error) {
	mailLower := strings.ToLower(strings.TrimSpace(mail))
	if mailLower != "" && infos.ownerAddrs[mailLower] {
		way := "owner address"
		return nil, true, &way, nil
	}
	if personID != nil {
		info, err := infos.person(ctx, c, *personID)
		if err != nil {
			return nil, false, nil, err
		}
		way := "record"
		return personID, info.isOwner, &way, nil
	}
	if mailLower != "" {
		row, err := oneRow(ctx, c,
			"SELECT personne_id FROM identite WHERE type='mail' AND lower(valeur)=? AND valide_au IS NULL "+
				"ORDER BY id DESC LIMIT 1", mailLower)
		if err != nil {
			return nil, false, nil, err
		}
		if row != nil {
			id, _ := mapInt(row, "personne_id")
			info, err := infos.person(ctx, c, id)
			if err != nil {
				return nil, false, nil, err
			}
			way := "mail address"
			return &id, info.isOwner, &way, nil
		}
	}
	return nil, false, nil, nil
}

// labelsOf is the recorded labels of a person; an unknown person named exactly like one sole record
// gets its labels flagged "by name" — a hint, never an identity.
func (infos *agendaPeopleInfo) labelsOf(ctx context.Context, c *sql.Conn, name string, personID *int64) ([]string, error) {
	if personID == nil && strings.TrimSpace(name) != "" {
		if err := infos.indexNames(ctx, c); err != nil {
			return nil, err
		}
		candidates := infos.nameIndex[core.NormalizeName(name)]
		if len(candidates) == 1 {
			info, err := infos.person(ctx, c, candidates[0])
			if err != nil {
				return nil, err
			}
			labels := core.AttendeeLabels(info.category, info.facts)
			out := make([]string, 0, len(labels))
			for _, label := range labels {
				out = append(out, label+" (by name)")
			}
			return out, nil
		}
	}
	if personID == nil {
		return []string{}, nil
	}
	info, err := infos.person(ctx, c, *personID)
	if err != nil {
		return nil, err
	}
	return core.AttendeeLabels(info.category, info.facts), nil
}

// agendaAttendees is the people of an event (`presents`): organizer first, then participants in order,
// deduplicated by person, owner, or normalized name and mail.
func agendaAttendees(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, infos *agendaPeopleInfo) ([]core.AgendaAttendee, error) {
	out := []core.AgendaAttendee{}
	seen := map[string]bool{}
	add := func(name, mail string, personID *int64, role string, answer *string, ownerByFlag bool) error {
		pid, isOwner, way, err := infos.resolve(ctx, c, name, mail, personID)
		if err != nil {
			return err
		}
		isOwner = isOwner || ownerByFlag
		var key string
		switch {
		case pid != nil:
			key = "p"
			key += strconv.FormatInt(*pid, 10)
		case isOwner:
			key = "l"
		default:
			key = "m" + core.NormalizeName(name)
			if normalized := core.NormalizeName(name); normalized == "" {
				key = "m" + strings.ToLower(strings.TrimSpace(mail))
			}
		}
		if seen[key] {
			return nil
		}
		seen[key] = true
		display := strings.TrimSpace(name)
		if display == "" {
			display = strings.TrimSpace(mail)
		}
		if display == "" {
			display = "?"
		}
		labels := []string{}
		if pid != nil || !isOwner {
			labels, err = infos.labelsOf(ctx, c, name, pid)
			if err != nil {
				return err
			}
		}
		out = append(out, core.AgendaAttendee{
			Name: display, PersonID: pid, Role: role, Answer: answer,
			IsOwner: isOwner, Labels: labels, AttachedBy: way,
		})
		return nil
	}
	if ev.OrganizerName != nil || ev.OrganizerID != nil {
		name := ""
		if ev.OrganizerName != nil {
			name = *ev.OrganizerName
		}
		if ev.OrganizerID != nil && name == "" {
			row, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", *ev.OrganizerID)
			if err != nil {
				return nil, err
			}
			if row != nil {
				name = rowString(row, "nom")
			}
		}
		if err := add(name, "", ev.OrganizerID, "organizer", nil, ev.IsOrganizer); err != nil {
			return nil, err
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM evenement_participant WHERE evenement_id=? ORDER BY id", ev.ID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		role := rowString(row, "role")
		if role == "" {
			role = "required"
		}
		if err := add(rowString(row, "nom"), rowString(row, "mail"), intPtr(row, "personne_id"), role, textPtr(row, "reponse"), false); err != nil {
			return nil, err
		}
	}
	return out, nil
}
