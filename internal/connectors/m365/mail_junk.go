// The mails that leave junk (ported from `_suivre_indesirables` of `assistant/connecteurs/m365/connecteur.py`). One taken
// out keeps its old instant, so the list of the new mails never shows it: the pass remembers what is in junk, and looks
// for what is no longer there.

package m365

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxFollowedJunk = 500
	maxJunkPages    = 3  // for each junk folder, a hundred mails by page
	maxJunkSearches = 20 // for each pass
)

// junkFollowed is what following junk gave. folders is nil when junk could not be read.
type junkFollowed struct {
	recovered []graphMail
	memory    *junkMemory
	folders   *mailFolders
}

// followJunk looks for the mails that were in junk at the previous pass and are not any more. Their id changed: they are
// searched by their internet message id. One that is given stays remembered until it is a seen mail, so that a write
// that failed is tried again. A failure is told and loses nothing.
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
	followed := junkFollowed{memory: present.clone(), folders: folders}
	failed, searches := &junkMemory{}, 0
	var failure error
	for _, ref := range known.refs {
		mail := known.mails[ref]
		if _, still := present.mails[ref]; still {
			continue
		}
		tooOld := floor != "" && !instant(mail.receivedAt).After(instant(floor)) // older than the list that was read
		if tooOld || searches >= maxJunkSearches || m.graph.throttled.Load() {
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
		followed.memory.set(ref, failed.mails[ref])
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

// junkMail is how a mail of junk is found again.
type junkMail struct {
	internetID string
	receivedAt string // as Graph wrote it
}

// junkMemory is the mails of junk by id, in their order: it says which are searched first. It is stored as Python does,
// `{id: [internetMessageId, instant]}`.
type junkMemory struct {
	refs  []string
	mails map[string]junkMail
}

func (j *junkMemory) set(ref string, mail junkMail) {
	if j.mails == nil {
		j.mails = map[string]junkMail{}
	}
	if _, known := j.mails[ref]; !known {
		j.refs = append(j.refs, ref)
	}
	j.mails[ref] = mail
}

func (j *junkMemory) remember(mail graphMail) {
	if mail.ID != "" && mail.InternetMessageID != "" {
		j.set(mail.ID, junkMail{internetID: mail.InternetMessageID, receivedAt: mail.ReceivedAt})
	}
}

// add remembers those of these mails that are in junk.
func (j *junkMemory) add(mails []graphMail, folders *mailFolders) {
	for _, mail := range mails {
		if folders.isJunk(mail) {
			j.remember(mail)
		}
	}
}

func (j *junkMemory) clone() *junkMemory {
	out := &junkMemory{}
	for _, ref := range j.refs {
		out.set(ref, j.mails[ref])
	}
	return out
}

// bounded keeps the most recent mails, in their order.
func (j *junkMemory) bounded(limit int) *junkMemory {
	if len(j.refs) <= limit {
		return j
	}
	recent := slices.Clone(j.refs)
	slices.SortStableFunc(recent, func(a, b string) int {
		return instant(j.mails[b].receivedAt).Compare(instant(j.mails[a].receivedAt))
	})
	kept, out := set(recent[:limit]), &junkMemory{}
	for _, ref := range j.refs {
		if kept[ref] {
			out.set(ref, j.mails[ref])
		}
	}
	return out
}

// MarshalJSON writes the memory in its order.
func (j *junkMemory) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, ref := range j.refs {
		if i > 0 {
			out.WriteByte(',')
		}
		mail := j.mails[ref]
		var receivedAt *string
		if mail.receivedAt != "" {
			receivedAt = &mail.receivedAt
		}
		key, keyErr := json.Marshal(ref)
		value, valueErr := json.Marshal([]any{mail.internetID, receivedAt})
		if err := cmp.Or(keyErr, valueErr); err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// UnmarshalJSON reads the memory in its order. An entry of another shape is left out.
func (j *junkMemory) UnmarshalJSON(data []byte) error {
	*j = junkMemory{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return errors.New("the memory of junk is not an object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return err
		}
		var fields []*string
		ref, isText := key.(string)
		if !isText || json.Unmarshal(raw, &fields) != nil || len(fields) != 2 || fields[0] == nil || *fields[0] == "" {
			continue
		}
		mail := junkMail{internetID: *fields[0]}
		if fields[1] != nil {
			mail.receivedAt = *fields[1]
		}
		j.set(ref, mail)
	}
	return nil
}
