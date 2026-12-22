// The bridge says why it could not read: when the paired phone does not answer, its error code names the phone
// (`phone_unreachable`, `phone_timeout`). A read keeps that code as its public code, so that health and the pass log
// name the phone instead of a generic external failure. Pure: no request is sent here.

package gmessages

import (
	"encoding/json"
	"errors"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// bridgePhoneCode is the public code of a bridge answer that names a paired phone that does not answer, "" for any other
// answer, including one that is not JSON.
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

// phoneFailure gives a failed read the public code of its phone when the bridge named one. The status, the reason and
// the retry delay of the failure stay as they are; any other failure is returned unchanged.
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
