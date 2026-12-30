package caldav

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
)

func xmlEx(method, url string, status int, body string) contracttest.Exchange {
	return contracttest.Exchange{
		Method: method,
		URL:    url,
		Status: status,
		Header: map[string]string{"Content-Type": "application/xml; charset=utf-8"},
		Text:   body,
	}
}

func TestParseMultiStatusArbitraryPrefixesAndStatusFilter(t *testing.T) {
	raw := `<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/calendars/camille/work/</d:href>
    <d:propstat>
      <d:prop>
        <d:displayname>Work</d:displayname>
        <d:resourcetype><d:collection/><cal:calendar/></d:resourcetype>
        <cal:supported-calendar-component-set><cal:comp name="VEVENT"/></cal:supported-calendar-component-set>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
    <d:propstat>
      <d:prop><d:getetag>"ignored"</d:getetag></d:prop>
      <d:status>HTTP/1.1 404 Not Found</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`

	items, err := parseMultiStatus([]byte(raw))
	if err != nil {
		t.Fatalf("parseMultiStatus: %v", err)
	}
	if len(items) != 1 || !items[0].IsCalendar || items[0].DisplayName != "Work" || items[0].ETag != "" {
		t.Fatalf("got %+v", items)
	}
	if len(items[0].SupportedComponents) != 1 || items[0].SupportedComponents[0] != "VEVENT" {
		t.Fatalf("got components %+v", items[0].SupportedComponents)
	}
}

func TestDiscoveryThreeModesAndVTODOFiltering(t *testing.T) {
	t.Run("direct calendar", func(t *testing.T) {
		tape := contracttest.NewTape(xmlEx("PROPFIND", "https://dav.example.test/calendars/camille/work/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/calendars/camille/work/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>Work</D:displayname>
        <D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		cfg := baseTestSettings(false)
		cfg[settingURL] = "https://dav.example.test/calendars/camille/work/"
		c := openTestConnector(t, cfg, tape)
		cals, err := c.discoverCalendars(context.Background(), true)
		if err != nil || len(cals) != 1 || cals[0].ID != "work" {
			t.Fatalf("got cals=%+v err=%v", cals, err)
		}
	})

	t.Run("home-set with VTODO exclusion", func(t *testing.T) {
		tape := contracttest.NewTape(
			xmlEx("PROPFIND", "https://dav.example.test/dav/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/dav/</D:href>
    <D:propstat>
      <D:prop><C:calendar-home-set><D:href>/dav/home/</D:href></C:calendar-home-set></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`),
			xmlEx("PROPFIND", "https://dav.example.test/dav/home/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/dav/home/events/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>Events</D:displayname>
        <D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
        <C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
  <D:response>
    <D:href>/dav/home/tasks/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>Reminders</D:displayname>
        <D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
        <C:supported-calendar-component-set><C:comp name="VTODO"/></C:supported-calendar-component-set>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`),
		)
		cfg := baseTestSettings(false)
		cfg[settingURL] = "https://dav.example.test/dav/"
		c := openTestConnector(t, cfg, tape)
		cals, err := c.discoverCalendars(context.Background(), true)
		if err != nil || len(cals) != 1 || cals[0].ID != "events" {
			t.Fatalf("got cals=%+v err=%v", cals, err)
		}
	})

	t.Run("principal then home-set", func(t *testing.T) {
		tape := contracttest.NewTape(
			xmlEx("PROPFIND", "https://dav.example.test/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/</D:href>
    <D:propstat>
      <D:prop><D:current-user-principal><D:href>/principals/camille/</D:href></D:current-user-principal></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`),
			xmlEx("PROPFIND", "https://dav.example.test/principals/camille/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/principals/camille/</D:href>
    <D:propstat>
      <D:prop><C:calendar-home-set><D:href>/calendars/camille/</D:href></C:calendar-home-set></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`),
			xmlEx("PROPFIND", "https://dav.example.test/calendars/camille/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/calendars/camille/main/</D:href>
    <D:propstat>
      <D:prop><D:displayname>Main</D:displayname><D:resourcetype><D:collection/><C:calendar/></D:resourcetype></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`),
		)
		cfg := baseTestSettings(false)
		cfg[settingURL] = "https://dav.example.test/"
		c := openTestConnector(t, cfg, tape)
		cals, err := c.discoverCalendars(context.Background(), true)
		if err != nil || len(cals) != 1 || cals[0].ID != "main" {
			t.Fatalf("got cals=%+v err=%v", cals, err)
		}
	})
}

func TestResolveSafeURLForbidsHTTPSDowngrade(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	if _, err := c.resolveSafeURL("https://dav.example.test/", "http://dav.example.test/cal/"); err == nil {
		t.Fatal("expected downgrade error")
	}
	if !strings.Contains(string(reportUIDBody(`a&b<"c"`)), "&amp;") {
		t.Fatal("expected XML escaping in UID report")
	}
	_ = http.StatusMultiStatus
}
