// How a write leaves (ported from `ecrire` of `assistant/connecteurs/m365/graph.py`): once. A failure before the request
// that matters is told as certain, so that the owner may try again; one after it is told as uncertain, so that nobody
// does before looking. Unlike a read, a write is not sent again after a refused token or a 429, even a short one.

package m365

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// write sends one write. Its answer is not decoded here: once Graph accepted a write, it is done, whatever it says.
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

// certain is a failure that came before anything could leave. Its status is dropped when it would tell the contrary.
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

// replyOf reads what Graph answered to a write it accepted. What cannot be read is left empty.
func replyOf[T any](response *connectors.Response) T {
	var answer, none T
	if json.Unmarshal(response.Body, &answer) != nil {
		return none
	}
	return answer
}

// refusal is a write that is not sent, for a reason of the catalogue.
func (c *Connector) refusal(key string, params ...core.Param) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: c.environment.Translator.T(key, params...)}
}
