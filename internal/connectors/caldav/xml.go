// WebDAV / CalDAV (RFC 4791) XML request builders and 207 Multi-Status parser.
package caldav

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

const (
	davNS    = "DAV:"
	caldavNS = "urn:ietf:params:xml:ns:caldav"
)

type xmlMultiStatus struct {
	Responses []xmlResponse `xml:"DAV: response"`
}

type xmlResponse struct {
	Href      string        `xml:"DAV: href"`
	Propstats []xmlPropstat `xml:"DAV: propstat"`
}

type xmlPropstat struct {
	Prop   xmlProp `xml:"DAV: prop"`
	Status string  `xml:"DAV: status"`
}

type xmlProp struct {
	DisplayName     string                  `xml:"DAV: displayname"`
	ResourceType    xmlResourceType         `xml:"DAV: resourcetype"`
	Principal       *xmlHrefContainer       `xml:"DAV: current-user-principal"`
	CalendarHomeSet *xmlHrefContainer       `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	SupportedComps  *xmlSupportedComponents `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	GetETag         string                  `xml:"DAV: getetag"`
	CalendarData    string                  `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
}

type xmlResourceType struct {
	Types []xmlAnyElement `xml:",any"`
}

type xmlAnyElement struct {
	XMLName xml.Name
}

type xmlHrefContainer struct {
	Href string `xml:"DAV: href"`
}

type xmlSupportedComponents struct {
	Comps []xmlComp `xml:"urn:ietf:params:xml:ns:caldav comp"`
}

type xmlComp struct {
	Name string `xml:"name,attr"`
}

type davItem struct {
	Href                string
	DisplayName         string
	IsCalendar          bool
	PrincipalHref       string
	CalendarHomeHref    string
	SupportedComponents []string
	ETag                string
	CalendarData        string
}

func parseMultiStatus(body []byte) ([]davItem, error) {
	var ms xmlMultiStatus
	if err := xml.Unmarshal(body, &ms); err != nil {
		return nil, fmt.Errorf("parse CalDAV multistatus: %w", err)
	}
	items := make([]davItem, 0, len(ms.Responses))
	for _, resp := range ms.Responses {
		item := davItem{Href: strings.TrimSpace(resp.Href)}
		for _, ps := range resp.Propstats {
			if parseHTTPStatus(ps.Status) != http.StatusOK {
				continue
			}
			applyProp(&item, ps.Prop)
		}
		items = append(items, item)
	}
	return items, nil
}

func applyProp(item *davItem, prop xmlProp) {
	if name := strings.TrimSpace(prop.DisplayName); name != "" {
		item.DisplayName = name
	}
	for _, rt := range prop.ResourceType.Types {
		if rt.XMLName.Space == caldavNS && rt.XMLName.Local == "calendar" {
			item.IsCalendar = true
		}
	}
	if prop.Principal != nil && strings.TrimSpace(prop.Principal.Href) != "" {
		item.PrincipalHref = strings.TrimSpace(prop.Principal.Href)
	}
	if prop.CalendarHomeSet != nil && strings.TrimSpace(prop.CalendarHomeSet.Href) != "" {
		item.CalendarHomeHref = strings.TrimSpace(prop.CalendarHomeSet.Href)
	}
	if prop.SupportedComps != nil {
		for _, comp := range prop.SupportedComps.Comps {
			if name := strings.ToUpper(strings.TrimSpace(comp.Name)); name != "" {
				item.SupportedComponents = append(item.SupportedComponents, name)
			}
		}
	}
	if etag := strings.TrimSpace(prop.GetETag); etag != "" {
		item.ETag = etag
	}
	if prop.CalendarData != "" {
		item.CalendarData = prop.CalendarData
	}
}

func parseHTTPStatus(line string) int {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) < 2 {
		return 0
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0
	}
	return code
}

func propfindDiscoveryBody() []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:prop>` +
		`<D:resourcetype/>` +
		`<D:displayname/>` +
		`<D:current-user-principal/>` +
		`<C:calendar-home-set/>` +
		`<C:supported-calendar-component-set/>` +
		`</D:prop>` +
		`</D:propfind>`)
}

func propfindPrincipalBody() []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:prop><C:calendar-home-set/></D:prop>` +
		`</D:propfind>`)
}

func propfindCalendarHomeBody() []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:prop>` +
		`<D:resourcetype/>` +
		`<D:displayname/>` +
		`<C:supported-calendar-component-set/>` +
		`</D:prop>` +
		`</D:propfind>`)
}

func reportTimeRangeBody(startCalDAV, endCalDAV string) []byte {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	buf.WriteString(`<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`)
	buf.WriteString(`<D:prop><D:getetag/><C:calendar-data/></D:prop>`)
	buf.WriteString(`<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT">`)
	buf.WriteString(`<C:time-range start="`)
	_ = xml.EscapeText(&buf, []byte(startCalDAV))
	buf.WriteString(`" end="`)
	_ = xml.EscapeText(&buf, []byte(endCalDAV))
	buf.WriteString(`"/>`)
	buf.WriteString(`</C:comp-filter></C:comp-filter></C:filter>`)
	buf.WriteString(`</C:calendar-query>`)
	return buf.Bytes()
}

func reportUIDBody(uid string) []byte {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	buf.WriteString(`<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`)
	buf.WriteString(`<D:prop><D:getetag/><C:calendar-data/></D:prop>`)
	buf.WriteString(`<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT">`)
	buf.WriteString(`<C:prop-filter name="UID"><C:text-match collation="i;octet">`)
	_ = xml.EscapeText(&buf, []byte(uid))
	buf.WriteString(`</C:text-match></C:prop-filter>`)
	buf.WriteString(`</C:comp-filter></C:comp-filter></C:filter>`)
	buf.WriteString(`</C:calendar-query>`)
	return buf.Bytes()
}
