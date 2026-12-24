// A mail taken out of junk keeps its old instant: the new-mail list never shows it, so junk is remembered.

package m365

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxFollowedJunk = 500
	maxJunkPages    = 3
	maxJunkSearches = 20
)

type junkFollowed struct {
	recovered []graphMail
	memory    *junkMemory
	folders   *mailFolders // nil when junk could not be read
}

// A taken-out mail changed id: it is searched by its internet message id. One not yet given stays remembered, so that a failed write is tried again.
func (m *mailPass) followJunk(ctx context.Context) (junkFollowed, error) {
	known, _ := cursor[junkMemory](m.request.Cursors, cursorJunk)
	folders, present, floor, err := m.listJunk(ctx)
	if endsPass(ctx, err) {
		return junkFollowed{}, err
	}
	if err != nil {
		m.warnJunk(err)
		return junkFollowed{memory: &known}, nil
	}
	followed := junkFollowed{memory: &junkMemory{present.clone()}, folders: folders}
	failed, searches := &junkMemory{}, 0
	var failure error
	for _, ref := range known.refs {
		mail := known.values[ref]
		if _, still := present.values[ref]; still {
			continue
		}
		tooOld := floor != "" && !instant(mail.receivedAt).After(instant(floor))
		if tooOld || searches >= maxJunkSearches || m.graph.throttle.limited() {
			followed.memory.set(ref, mail)
			continue
		}
		searches++
		matches, err := m.searchInternetID(ctx, mail.internetID, mailFields)
		if endsPass(ctx, err) {
			return junkFollowed{}, err
		}
		if err != nil {
			failure = err
			failed.set(ref, mail)
			continue
		}
		followed.memory.add(matches, folders)
		out := slices.DeleteFunc(matches, func(match graphMail) bool { return folders.discards(match) || m.seen[match.ID] })
		if len(out) > 0 {
			followed.recovered = append(followed.recovered, out...)
			followed.memory.set(ref, mail)
		}
	}
	// Last: a search that always fails does not hold the others back.
	for _, ref := range failed.refs {
		followed.memory.set(ref, failed.values[ref])
	}
	if failure != nil {
		m.warnJunk(failure)
	}
	return followed, nil
}

func (m *mailPass) warnJunk(err error) {
	m.warn("msg.m365_connecteur.junk_not_followed", core.StringParam("error", err.Error())) //nolint:misspell // catalogue key shared with Python
}

// listJunk reads what is in junk now. floor is the instant under which the list is not whole, "" when it is.
func (m *mailPass) listJunk(ctx context.Context) (folders *mailFolders, present *junkMemory, floor string, err error) {
	if folders, err = m.mailFolders(ctx); err != nil {
		return nil, nil, "", err
	}
	present = &junkMemory{}
	for _, folder := range folders.junk {
		mails, truncated, err := getPages[graphMail](ctx, m.graph, fmt.Sprintf("/me/mailFolders/%s/messages?$top=100"+
			"&$orderby=receivedDateTime%%20desc&$select=id,internetMessageId,receivedDateTime", escapeID(folder)), maxJunkPages, nil)
		if err != nil {
			return nil, nil, "", err
		}
		for _, mail := range mails {
			present.remember(mail)
		}
		if truncated {
			oldest, _ := receivedBounds(mails)
			floor = latest(floor, oldest)
		}
	}
	return folders, present, floor, nil
}

// Stored as `[internetMessageId, instant]`: keep the shape.
type junkMail struct {
	internetID string
	receivedAt string
}

func (m junkMail) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{m.internetID, optional(m.receivedAt)})
}

func (m *junkMail) UnmarshalJSON(data []byte) error {
	var fields []string
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if len(fields) != 2 || fields[0] == "" {
		return errors.New("not a mail of junk")
	}
	*m = junkMail{internetID: fields[0], receivedAt: fields[1]}
	return nil
}

type junkMemory struct{ orderedMap[junkMail] }

func (j *junkMemory) remember(mail graphMail) {
	if mail.ID != "" && mail.InternetMessageID != "" {
		j.set(mail.ID, junkMail{internetID: mail.InternetMessageID, receivedAt: mail.ReceivedAt})
	}
}

func (j *junkMemory) add(mails []graphMail, folders *mailFolders) {
	for _, mail := range mails {
		if folders.isJunk(mail) {
			j.remember(mail)
		}
	}
}

func (j *junkMemory) bounded(limit int) *junkMemory {
	if len(j.refs) <= limit {
		return j
	}
	recent := slices.Clone(j.refs)
	slices.SortStableFunc(recent, func(a, b string) int {
		return instant(j.values[b].receivedAt).Compare(instant(j.values[a].receivedAt))
	})
	kept, out := set(recent[:limit]), &junkMemory{}
	for _, ref := range j.refs {
		if kept[ref] {
			out.set(ref, j.values[ref])
		}
	}
	return out
}
