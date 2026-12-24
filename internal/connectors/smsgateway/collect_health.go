// A gateway that cannot answer fails the pass, so the health of the collection counts it (visum#761).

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

// "" for a healthy one or one without a health route.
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

// Names only: an observed value changes from pass to pass and would break the warning streak.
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
