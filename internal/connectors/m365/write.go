// A failure before the request that matters is certain; one after it is uncertain, so nobody retries before looking. A write is never sent again, even after a 429.

package m365

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// Once Graph accepted a write, it is done, whatever its answer says.
func (g *graphClient) write(ctx context.Context, method, address string, body any) (*connectors.Response, error) {
	request, err := g.read(address, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return nil, err
	}
	request.Method = method
	if err := g.allowed(request); err != nil {
		return nil, err
	}
	if body != nil {
		if request.Body, err = json.Marshal(body); err != nil {
			return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "the write could not be encoded: nothing was sent"}
		}
		request.ContentType = "application/json"
	}
	if request.Credential, err = g.tokens.Credential(ctx); err != nil {
		return nil, certain(err)
	}
	response, err := g.http.Do(ctx, request)
	if err != nil {
		return nil, graphFailure(err, response)
	}
	return response, nil
}

// Its status is dropped when it would contradict that.
func certain(err error) *core.ConnectorError {
	told := core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	if failure := asFailure(err); failure != nil {
		told = *failure
	}
	if told.Code == core.CodeWriteUncertain {
		told.Code = core.CodeExternal
	}
	if told.Status >= http.StatusInternalServerError {
		told.Status = 0
	}
	return &told
}

// What cannot be read is left empty.
func replyOf[T any](response *connectors.Response) T {
	var answer, none T
	if json.Unmarshal(response.Body, &answer) != nil {
		return none
	}
	return answer
}

func (c *Connector) refusal(key string, params ...core.Param) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: c.environment.Translator.T(key, params...)}
}
