// The health read of a collection pass (visum#761): the gateway's `GET /health` once per pass, before the inbox. A
// gateway that cannot answer fails the pass as its inbox would, with the code of the failure (`auth_required`,
// `rate_limited`…), so the health of the collection counts it. A gateway that answers `fail` is told as a warning
// naming the failing checks: the inbox is still read, and a phone that stays unhealthy raises the repeated-warning
// alert.

package smsgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// passHealth answers the warning of an unhealthy gateway, "" for a healthy one or one without a health route.
func (c *Connector) passHealth(ctx context.Context) (string, error) {
	body, err := c.healthBody(ctx, "/health", nil)
	if err != nil {
		var failure *core.ConnectorError
		if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
			return "", nil // an older gateway has no health route: its inbox says whether it answers
		}
		return "", c.healthFailure(err)
	}
	detail, failing := failedHealth(body)
	if !failing {
		return "", nil
	}
	return c.tr.T("msg.sms_gateway.health_failed", core.StringParam("detail", detail)), nil
}

// failedHealth reads a health answer: whether its status is `fail`, and the detail to show, `fail` followed by the
// sorted names of the checks that fail. Names only: an observed value (a battery level) changes from one pass to the
// next and would break the repeated-warning streak.
func failedHealth(body []byte) (string, bool) {
	var health struct {
		Status string `json:"status"`
		Checks map[string]struct {
			Status string `json:"status"`
		} `json:"checks"`
	}
	if json.Unmarshal(body, &health) != nil || !strings.EqualFold(strings.TrimSpace(health.Status), "fail") {
		return "", false
	}
	names := []string{}
	for name, check := range health.Checks {
		if strings.EqualFold(strings.TrimSpace(check.Status), "fail") && strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}
	if len(names) == 0 {
		return "fail", true
	}
	sort.Strings(names)
	return "fail (" + strings.Join(names, ", ") + ")", true
}
