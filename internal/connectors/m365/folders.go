// The mail folders that decide what is kept (ported from `_dossiers_mail` and `_mails_retenus` of
// `assistant/connecteurs/m365/connecteur.py`): a mail of the owner is one of the sent items, and neither junk nor the
// deleted items are collected.

package m365

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const (
	folderFields   = "id,childFolderCount"
	maxFolderPages = 30
)

// mailFolders are the ids of the folders that count. Junk and trash hold their subfolders, at any depth.
type mailFolders struct {
	sent  string
	junk  []string
	trash []string
}

type graphFolder struct {
	ID       string `json:"id"`
	Children int    `json:"childFolderCount"`
}

// discards says whether a mail is left out: a draft, junk, or a deleted mail.
func (f *mailFolders) discards(mail graphMail) bool {
	return mail.Draft || mail.FolderID != "" && (f.isJunk(mail) || slices.Contains(f.trash, mail.FolderID))
}

func (f *mailFolders) isJunk(mail graphMail) bool { return slices.Contains(f.junk, mail.FolderID) }

func (f *mailFolders) isSent(mail graphMail) bool { return f.sent != "" && mail.FolderID == f.sent }

// mailFolders reads the folders once. A folder that does not exist is absent; any other failure goes up: without them,
// nothing tells an answer of the owner.
func (c *Connector) mailFolders(ctx context.Context) (*mailFolders, error) {
	c.foldersMu.Lock()
	defer c.foldersMu.Unlock()
	if c.folders != nil {
		return c.folders, nil
	}
	sent, err := c.wellKnownFolder(ctx, "sentitems")
	if err != nil {
		return nil, err
	}
	folders := &mailFolders{sent: sent.ID}
	for _, group := range []struct {
		name string
		ids  *[]string
	}{{"junkemail", &folders.junk}, {"deleteditems", &folders.trash}} {
		root, err := c.wellKnownFolder(ctx, group.name)
		if err != nil {
			return nil, err
		}
		if *group.ids, err = c.folderTree(ctx, root); err != nil {
			return nil, err
		}
	}
	if folders.sent != "" {
		c.folders = folders
	}
	return folders, nil
}

func (c *Connector) wellKnownFolder(ctx context.Context, name string) (graphFolder, error) {
	var folder graphFolder
	err := c.graph.get(ctx, "/me/mailFolders/"+name+"?$select="+folderFields, nil, &folder)
	if hasStatus(err, http.StatusNotFound) {
		return graphFolder{}, nil
	}
	return folder, err
}

// folderTree is the id of a folder and of every folder under it, with one read for each folder that has some.
func (c *Connector) folderTree(ctx context.Context, root graphFolder) ([]string, error) {
	if root.ID == "" {
		return nil, nil
	}
	ids, left, seen := []string{root.ID}, []graphFolder{root}, map[string]bool{}
	for len(left) > 0 {
		folder := left[len(left)-1]
		left = left[:len(left)-1]
		if folder.ID == "" || seen[folder.ID] || folder.Children == 0 {
			continue
		}
		seen[folder.ID] = true
		children, truncated, err := getPages[graphFolder](ctx, c.graph,
			"/me/mailFolders/"+escapeID(folder.ID)+"/childFolders?$top=100&$select="+folderFields, maxFolderPages, nil)
		if hasStatus(err, http.StatusNotFound) { // deleted meanwhile
			continue
		}
		if err != nil {
			return nil, err
		}
		if truncated { // a list that is not whole would let junk through
			return nil, &core.ConnectorError{Code: core.CodeExternal,
				Reason: c.environment.Translator.T("msg.m365_connecteur.mail_folders_truncated")} //nolint:misspell // catalogue key shared with Python
		}
		for _, child := range children {
			if child.ID != "" {
				ids = append(ids, child.ID)
			}
		}
		left = append(left, children...)
	}
	return ids, nil
}

// keptMail is a mail to give, and whether it is one the account sent.
type keptMail struct {
	graphMail
	sent bool
}

// keep leaves out the drafts, junk, the deleted mails and those already known. The received copy of a mail that is also
// in the sent items is a sent one. The folders are read only when there is something new.
func (c *Connector) keep(ctx context.Context, mails []graphMail, known map[string]bool) ([]keptMail, error) {
	fresh := []graphMail{}
	for _, mail := range mails {
		if !mail.Draft && !known[mail.ID] {
			fresh = append(fresh, mail)
		}
	}
	if len(fresh) == 0 {
		return nil, nil
	}
	folders, err := c.mailFolders(ctx)
	if err != nil {
		return nil, err
	}
	sent := map[string]bool{}
	for _, mail := range mails {
		if folders.isSent(mail) && mail.InternetMessageID != "" && !mail.Draft {
			sent[mail.InternetMessageID] = true
		}
	}
	kept := []keptMail{}
	for _, mail := range fresh {
		if !folders.discards(mail) {
			kept = append(kept, keptMail{graphMail: mail, sent: folders.isSent(mail) || sent[mail.InternetMessageID]})
		}
	}
	return kept, nil
}

// hasStatus says whether a failure is an answer of one of these statuses.
func hasStatus(err error, statuses ...int) bool {
	failure := asFailure(err)
	return failure != nil && slices.Contains(statuses, failure.Status)
}

// asFailure is the failure of a connector an error holds, nil when it holds none.
func asFailure(err error) *core.ConnectorError {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		return failure
	}
	return nil
}
