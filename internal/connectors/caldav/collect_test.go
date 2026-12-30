package caldav

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func discoveryDirectTape(calURL, calName string) contracttest.Exchange {
	return xmlEx("PROPFIND", calURL, 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>`+calURL+`</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>`+calName+`</D:displayname>
        <D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`)
}

func sampleReportTape(calURL, icsBody string) contracttest.Exchange {
	return xmlEx("REPORT", calURL, 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>`+calURL+`ev-1.ics</D:href>
    <D:propstat>
      <D:prop>
        <D:getetag>"etag-1"</D:getetag>
        <C:calendar-data>`+icsBody+`</C:calendar-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`)
}

func TestCollectFirstPassAndScopes(t *testing.T) {
	calURL := "https://dav.example.test/calendars/camille/work/"
	ics := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ev-1\r\nSUMMARY:Planning\r\n" +
		"DTSTART:20260115T110000Z\r\nDTEND:20260115T120000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	cfg := baseTestSettings(false)
	cfg[settingURL] = calURL
	c := openTestConnector(t, cfg, contracttest.NewTape(
		discoveryDirectTape(calURL, "Work"),
		sampleReportTape(calURL, ics),
	))
	col, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !col.FirstPass || len(col.InitialSections) != 1 || col.InitialSections[0] != "agenda" ||
		col.CalendarRead == nil || len(col.Events) != 1 || col.Events[0].Change != core.EventNew {
		t.Fatalf("unexpected collection: %+v", col)
	}
	if string(col.Cursors["v"]) != "1" || !json.Valid(col.Cursors["agenda"]) {
		t.Fatalf("unexpected cursors: %+v", col.Cursors)
	}

	notesCol, err := c.Collect(context.Background(), core.CollectRequest{Scope: core.CollectNotes})
	if err != nil || len(notesCol.Events) != 0 {
		t.Fatalf("notes scope: %+v err=%v", notesCol, err)
	}
}

func TestCollectPartialCalendarFailureEmitsWarning(t *testing.T) {
	homeURL := "https://dav.example.test/calendars/camille/"
	workURL := "https://dav.example.test/calendars/camille/work/"
	privURL := "https://dav.example.test/calendars/camille/private/"
	ics := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ev-1\r\nSUMMARY:Planning\r\n" +
		"DTSTART:20260115T110000Z\r\nDTEND:20260115T120000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

	tape := contracttest.NewTape(
		xmlEx("PROPFIND", homeURL, 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/calendars/camille/</D:href>
    <D:propstat>
      <D:prop><C:calendar-home-set><D:href>/calendars/camille/home/</D:href></C:calendar-home-set></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`),
		xmlEx("PROPFIND", "https://dav.example.test/calendars/camille/home/", 207, `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/calendars/camille/work/</D:href>
    <D:propstat><D:prop><D:displayname>Work</D:displayname><D:resourcetype><D:collection/><C:calendar/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/calendars/camille/private/</D:href>
    <D:propstat><D:prop><D:displayname>Private</D:displayname><D:resourcetype><D:collection/><C:calendar/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
</D:multistatus>`),
		sampleReportTape(workURL, ics),
		xmlEx("REPORT", privURL, http.StatusNotFound, ""),
	)
	cfg := baseTestSettings(false)
	cfg[settingURL] = homeURL
	c := openTestConnector(t, cfg, tape)
	col, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(col.Events) != 1 || len(col.Warnings) != 1 || col.CalendarRead != nil {
		t.Fatalf("unexpected partial failure result: %+v", col)
	}
}

func TestReadEventInvalidRefAndNotFound(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	evs, err := c.ReadEvent(context.Background(), "", "*")
	if err != nil || len(evs) != 0 {
		t.Fatalf("empty ref: %+v err=%v", evs, err)
	}
	evs, err = c.ReadEvent(context.Background(), "../secret", "*")
	if err != nil || len(evs) != 0 {
		t.Fatalf("traversal ref: %+v err=%v", evs, err)
	}
}

func TestUnsupportedReadMethods(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	for _, call := range []func() error{
		func() error { _, err := c.ReadChat(context.Background(), core.ChatQuery{Ref: "c"}); return err },
		func() error { _, err := c.ReadMail(context.Background(), "m"); return err },
		func() error { _, err := c.ChatMembers(context.Background(), "c"); return err },
		func() error { _, err := c.ListAttachments(context.Background(), "m"); return err },
		func() error {
			_, err := c.ReadAttachment(context.Background(), core.AttachmentQuery{MessageRef: "m", FileID: "1"})
			return err
		},
	} {
		var ce *core.ConnectorError
		if err := call(); !errors.As(err, &ce) || ce.Code != core.CodeExternal {
			t.Fatalf("expected CodeExternal, got %v", err)
		}
	}
}
