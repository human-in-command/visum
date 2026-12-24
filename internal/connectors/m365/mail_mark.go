// A flag the owner set or completed is left as it is: the flag is read first. Mail.ReadWrite covers it (visum#843).

package m365

import (
	"context"
	"net/http"

	"github.com/human-in-command/visum/internal/core"
)

const flagUnset = "notFlagged"

var _ core.ConnectorMarks = (*Connector)(nil)

type outgoingFlag struct {
	Flag struct {
		Status string `json:"flagStatus"`
	} `json:"flag"`
}

func (c *Connector) SetMark(ctx context.Context, authorization core.WriteAuthorization,
	mark core.MarkWrite) (core.MarkReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMark, mark.MessageRef, c.environment.Translator); err != nil {
		return core.MarkReceipt{}, err
	}
	if err := c.require(core.PartMail, core.LevelDraft); err != nil {
		return core.MarkReceipt{}, err
	}
	if mark.Kind != core.MarkFlag {
		return core.MarkReceipt{}, core.CapabilityMissingError(Name, "marks", c.environment.Translator)
	}
	current, err := c.readMail(ctx, mark.MessageRef, "id,flag")
	if err != nil {
		return core.MarkReceipt{}, certain(err)
	}
	var outgoing outgoingFlag
	outgoing.Flag.Status = flagSet
	// Set: only on a mail with no flag (a completed flag is the owner's). Remove: only a flag still set.
	write := current.Flag.Status == "" || current.Flag.Status == flagUnset
	if mark.Clear {
		outgoing.Flag.Status, write = flagUnset, current.Flag.Status == flagSet
	}
	if !write {
		return core.MarkReceipt{Already: true}, nil
	}
	path, err := c.mailPath(mark.MessageRef)
	if err != nil {
		return core.MarkReceipt{}, certain(err)
	}
	response, err := c.graph.write(ctx, http.MethodPatch, path, outgoing)
	if err != nil {
		return core.MarkReceipt{}, c.mailFailure(err)
	}
	return core.MarkReceipt{WriteReceipt: core.WriteReceipt{Status: response.Status, MessageRef: mark.MessageRef}}, nil
}
