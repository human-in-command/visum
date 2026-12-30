// CalDAV HTTP/WebDAV client, error mapping, and 3-step calendar discovery.
package caldav

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

type caldavCalendar struct {
	ID                  string
	Name                string
	URL                 string
	SupportedComponents []string
}

type davEventResource struct {
	URL          string
	ETag         string
	CalendarData string
}

func (c *Connector) doDAV(
	ctx context.Context,
	method string,
	targetURL string,
	depth string,
	extraHeaders http.Header,
	body []byte,
	contentType string,
	readOnly bool,
) (*connectors.Response, error) {
	headers := extraHeaders.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	if depth != "" {
		headers.Set("Depth", depth)
	}
	req := connectors.Request{
		Method:      method,
		URL:         targetURL,
		Header:      headers,
		Credential:  c.settings.credential,
		Body:        body,
		ContentType: contentType,
		ReadOnly:    readOnly,
	}
	resp, err := c.http.Do(ctx, req)
	if err != nil {
		return resp, c.mapDAVError(err, resp)
	}
	return resp, nil
}

func (c *Connector) mapDAVError(err error, resp *connectors.Response) error {
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		switch ce.Status {
		case http.StatusForbidden, http.StatusUnauthorized:
			copyErr := *ce
			copyErr.Code = core.CodeAuthRequired
			return &copyErr
		case http.StatusPreconditionFailed:
			return &core.ConnectorError{
				Code:           core.CodeExternal,
				Status:         http.StatusPreconditionFailed,
				StaleReference: true,
				Reason:         c.tr.M("msg.caldav.etag_conflict"),
			}
		}
		return ce
	}
	if resp != nil && (resp.Status == http.StatusForbidden || resp.Status == http.StatusUnauthorized) {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: resp.Status,
			Reason: err.Error(),
		}
	}
	return err
}

func certain(err error) error {
	if err == nil {
		return nil
	}
	var ce *core.ConnectorError
	if errors.As(err, &ce) && ce.Code == core.CodeWriteUncertain {
		copyErr := *ce
		copyErr.Code = core.CodeExternal
		return &copyErr
	}
	return err
}

func (c *Connector) discoverCalendars(ctx context.Context, readOnly bool) ([]caldavCalendar, error) {
	c.calMu.Lock()
	if len(c.calendars) > 0 {
		out := slices.Clone(c.calendars)
		c.calMu.Unlock()
		return out, nil
	}
	c.calMu.Unlock()

	found, err := c.runDiscovery(ctx, readOnly)
	if err != nil {
		return nil, err
	}

	c.calMu.Lock()
	if len(c.calendars) == 0 && len(found) > 0 {
		c.calendars = slices.Clone(found)
	}
	c.calMu.Unlock()
	return found, nil
}

func (c *Connector) runDiscovery(ctx context.Context, readOnly bool) ([]caldavCalendar, error) {
	items, err := c.propfind(ctx, c.settings.baseURL, "0", propfindDiscoveryBody(), readOnly)
	if err != nil {
		return nil, err
	}
	if direct := c.extractCalendars(c.settings.baseURL, items); len(direct) > 0 {
		return direct, nil
	}

	homeHref, principalHref := firstDiscoveryLinks(items)
	homeBase := c.settings.baseURL
	if homeHref == "" && principalHref != "" {
		principalURL, resolveErr := c.resolveSafeURL(c.settings.baseURL, principalHref)
		if resolveErr != nil {
			return nil, resolveErr
		}
		pItems, pErr := c.propfind(ctx, principalURL, "0", propfindPrincipalBody(), readOnly)
		if pErr != nil {
			return nil, pErr
		}
		homeHref, _ = firstDiscoveryLinks(pItems)
		homeBase = principalURL
	}
	if homeHref == "" {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.caldav.discovery_failed"),
		}
	}
	homeURL, err := c.resolveSafeURL(homeBase, homeHref)
	if err != nil {
		return nil, err
	}
	homeItems, err := c.propfind(ctx, homeURL, "1", propfindCalendarHomeBody(), readOnly)
	if err != nil {
		return nil, err
	}
	return c.extractCalendars(homeURL, homeItems), nil
}

func firstDiscoveryLinks(items []davItem) (homeHref, principalHref string) {
	for _, it := range items {
		if homeHref == "" && it.CalendarHomeHref != "" {
			homeHref = it.CalendarHomeHref
		}
		if principalHref == "" && it.PrincipalHref != "" {
			principalHref = it.PrincipalHref
		}
	}
	return homeHref, principalHref
}

func (c *Connector) propfind(ctx context.Context, targetURL, depth string, body []byte, readOnly bool) ([]davItem, error) {
	resp, err := c.doDAV(ctx, "PROPFIND", targetURL, depth, nil, body, "application/xml; charset=utf-8", readOnly)
	if err != nil {
		return nil, err
	}
	items, parseErr := parseMultiStatus(resp.Body)
	if parseErr != nil {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: resp.Status,
			Reason: c.tr.M("msg.caldav.invalid_xml"),
		}
	}
	return items, nil
}

func (c *Connector) extractCalendars(baseURL string, items []davItem) []caldavCalendar {
	out := make([]caldavCalendar, 0, len(items))
	seenURLs := make(map[string]bool, len(items))
	for _, item := range items {
		if !item.IsCalendar || !supportsVEvent(item.SupportedComponents) {
			continue
		}
		resolved, err := c.resolveSafeURL(baseURL, cmp.Or(item.Href, baseURL))
		if err != nil || seenURLs[resolved] {
			continue
		}
		seenURLs[resolved] = true
		id := calendarIDFromURL(resolved)
		out = append(out, caldavCalendar{
			ID:                  id,
			Name:                cmp.Or(item.DisplayName, id),
			URL:                 resolved,
			SupportedComponents: slices.Clone(item.SupportedComponents),
		})
	}
	disambiguateCalendarIDs(out)
	return out
}

func supportsVEvent(comps []string) bool {
	return len(comps) == 0 || slices.Contains(comps, "VEVENT")
}

func (c *Connector) resolveSafeURL(baseRaw, href string) (string, error) {
	base, err := url.Parse(baseRaw)
	if err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.M("msg.caldav.invalid_url")}
	}
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.M("msg.caldav.invalid_url")}
	}
	resolved := base.ResolveReference(ref)
	if base.Scheme == "https" && resolved.Scheme != "https" {
		return "", &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.caldav.downgrade_refused"),
		}
	}
	checked, err := checkCalDAVURL(resolved.String(), c.tr)
	if err != nil {
		return "", err
	}
	return checked.String(), nil
}

func calendarIDFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "default"
	}
	trimmed := strings.TrimSuffix(u.Path, "/")
	base := path.Base(trimmed)
	if base == "" || base == "." || base == "/" {
		return "default"
	}
	return strings.ReplaceAll(base, "::", "-")
}

func disambiguateCalendarIDs(cals []caldavCalendar) {
	counts := make(map[string]int, len(cals))
	for _, cal := range cals {
		counts[cal.ID]++
	}
	for i := range cals {
		if counts[cals[i].ID] <= 1 {
			continue
		}
		if u, err := url.Parse(cals[i].URL); err == nil {
			p := strings.Trim(u.Path, "/")
			if p != "" {
				cals[i].ID = strings.ReplaceAll(p, "::", "-")
			}
		}
	}
}

func (c *Connector) queryCalendar(ctx context.Context, cal caldavCalendar, reportBody []byte, readOnly bool) ([]davEventResource, error) {
	resp, err := c.doDAV(ctx, "REPORT", cal.URL, "1", nil, reportBody, "application/xml; charset=utf-8", readOnly)
	if err != nil {
		return nil, err
	}
	items, parseErr := parseMultiStatus(resp.Body)
	if parseErr != nil {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: resp.Status,
			Reason: c.tr.M("msg.caldav.invalid_xml"),
		}
	}
	out := make([]davEventResource, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.CalendarData) == "" {
			continue
		}
		resURL := cal.URL
		if item.Href != "" {
			resolved, resolveErr := c.resolveSafeURL(cal.URL, item.Href)
			if resolveErr != nil {
				continue
			}
			resURL = resolved
		}
		out = append(out, davEventResource{
			URL:          resURL,
			ETag:         item.ETag,
			CalendarData: item.CalendarData,
		})
	}
	return out, nil
}
