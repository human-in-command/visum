// Levels are checked twice: by each write, and by the Graph client on every request (visum#908).

package m365

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) parts() (core.AccountParts, error) {
	return core.ProviderParts(c.configFile(), Name)
}

// configFile is the configuration as a file, nil when the environment gave none.
func (c *Connector) configFile() *core.INIFile {
	file, _ := c.environment.Config.(*core.INIFile)
	return file
}

func (c *Connector) require(part core.Part, need core.PartLevel) error {
	return core.RequireLevel(c.configFile(), Name, c.environment.Through, part, need, c.environment.Translator, c.environment.Reached)
}

// known is false for an address this connector does not use: under chosen levels, it is refused.
// part is "" for the account itself.
func requestNeed(method, address string) (part core.Part, need core.PartLevel, known bool) {
	path := strings.TrimPrefix(address, graphRoot)
	if parsed, err := url.Parse(path); err == nil {
		path = parsed.EscapedPath() // an id keeps its encoded `/`: it is one segment
	}
	under := func(roots ...string) bool {
		for _, root := range roots {
			if path == root || strings.HasPrefix(path, root+"/") {
				return true
			}
		}
		return false
	}
	read := method == http.MethodGet
	switch {
	case path == "/me":
		return "", "", read
	case under("/me/chats", "/chats", "/teams", "/me/joinedTeams", "/shares"):
		part, need = core.PartChat, core.LevelSend
	case under("/me/events", "/me/calendarView"):
		part, need = core.PartCalendar, core.LevelWrite
	case under("/me/sendMail", "/me/messages", "/me/mailFolders"):
		// Unknown changes count as sends: only the changes known to send nothing are drafts.
		part, need = core.PartMail, core.LevelSend
		if draftChange(method, path) {
			need = core.LevelDraft
		}
	default:
		return "", "", false
	}
	if read {
		need = core.LevelRead
	}
	return part, need, true
}

func draftChange(method, path string) bool {
	rest, ok := strings.CutPrefix(path, "/me/messages")
	if !ok || rest != "" && !strings.HasPrefix(rest, "/") {
		return false
	}
	segments := strings.Split(rest, "/")[1:]
	switch {
	case method == http.MethodPost && len(segments) == 0:
		return true
	case (method == http.MethodPatch || method == http.MethodDelete) && len(segments) == 1:
		return true
	case method != http.MethodPost || len(segments) < 2:
		return false
	}
	switch strings.Join(segments[1:], "/") {
	case "createReply", "createForward", "attachments", "attachments/createUploadSession":
		return true
	}
	return false
}

func (c *Connector) permitRequest(method, address string) error {
	parts, err := core.PartsFor(c.configFile(), Name, c.environment.Through)
	if err != nil {
		return c.require(core.PartMail, core.LevelRead)
	}
	if !parts.Chosen() {
		return nil
	}
	part, need, known := requestNeed(method, address)
	switch {
	case !known:
		return &core.AppError{Code: core.CodePartLevel,
			Reason: "this request of Graph belongs to no part of the account: it is not sent while levels are chosen"}
	case part == "":
		return nil
	}
	return c.require(part, need)
}
