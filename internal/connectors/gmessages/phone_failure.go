// Keeps the phone's code as the public code, so health names the phone, not a generic failure.

package gmessages

import (
	"encoding/json"
	"errors"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

func bridgePhoneCode(body []byte) string {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return ""
	}
	if core.IsPhoneCode(envelope.Error.Code) {
		return envelope.Error.Code
	}
	return ""
}

func phoneFailure(err error, resp *connectors.Response) error {
	var failure *core.ConnectorError
	if err == nil || resp == nil || !errors.As(err, &failure) {
		return err
	}
	code := bridgePhoneCode(resp.Body)
	if code == "" {
		return err
	}
	out := *failure
	out.Code = code
	return &out
}
