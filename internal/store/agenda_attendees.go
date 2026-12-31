// Attendees resolve by the owner's addresses, their record or a known mail identity, never by name: a name only
// gives a hint of labels.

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

type agendaPeopleInfo struct {
	seal       *agendaSeal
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
		if key := core.NormalizeName(rowString(row, "nom")); key != "" {
			infos.nameIndex[key] = append(infos.nameIndex[key], mustInt(row, "id"))
		}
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
		if key != "" && !containsInt64(infos.nameIndex[key], id) {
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

// An unknown person named exactly like one sole record gets its labels flagged "by name": a hint, never an
// identity.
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

type agendaAttendeeList struct {
	infos *agendaPeopleInfo
	seen  map[string]bool
	out   []core.AgendaAttendee
}

func agendaAttendees(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, infos *agendaPeopleInfo) ([]core.AgendaAttendee, error) {
	list := &agendaAttendeeList{infos: infos, seen: map[string]bool{}, out: []core.AgendaAttendee{}}
	if err := list.addOrganizer(ctx, c, ev); err != nil {
		return nil, err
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
		if err := list.add(ctx, c, rowString(row, "nom"), rowString(row, "mail"), intPtr(row, "personne_id"), role, textPtr(row, "reponse"), false); err != nil {
			return nil, err
		}
	}
	return list.out, nil
}

func (list *agendaAttendeeList) addOrganizer(ctx context.Context, c *sql.Conn, ev core.AgendaEvent) error {
	mail := ""
	if !ev.Closed {
		var err error
		if mail, err = organizerMailOnConn(ctx, c, ev.ID); err != nil {
			return err
		}
	}
	if ev.OrganizerName == nil && ev.OrganizerID == nil && mail == "" {
		return nil
	}
	name := ""
	if ev.OrganizerName != nil {
		name = *ev.OrganizerName
	}
	if ev.OrganizerID != nil && name == "" {
		row, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", *ev.OrganizerID)
		if err != nil {
			return err
		}
		if row != nil {
			name = rowString(row, "nom")
		}
	}
	return list.add(ctx, c, name, mail, ev.OrganizerID, "organizer", nil, ev.IsOrganizer)
}

func (list *agendaAttendeeList) add(ctx context.Context, c *sql.Conn, name, mail string, personID *int64, role string, answer *string, ownerByFlag bool) error {
	pid, isOwner, way, err := list.infos.resolve(ctx, c, name, mail, personID)
	if err != nil {
		return err
	}
	isOwner = isOwner || ownerByFlag
	key := agendaAttendeeKey(pid, isOwner, name, mail)
	if list.seen[key] {
		return nil
	}
	list.seen[key] = true
	display := strings.TrimSpace(name)
	if display == "" {
		display = strings.TrimSpace(mail)
	}
	if display == "" {
		display = "?"
	}
	labels := []string{}
	if pid != nil || !isOwner {
		labels, err = list.infos.labelsOf(ctx, c, name, pid)
		if err != nil {
			return err
		}
	}
	list.out = append(list.out, core.AgendaAttendee{
		Name: display, PersonID: pid, Role: role, Answer: answer,
		IsOwner: isOwner, Labels: labels, AttachedBy: way, Address: mail,
	})
	return nil
}

func agendaAttendeeKey(pid *int64, isOwner bool, name, mail string) string {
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
	return key
}
