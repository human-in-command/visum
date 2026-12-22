package core

import "testing"

// Pure: the pre-flight of a chat message exposes the HTML under the neutral key and under the former one, the same value.

func TestPreflightRendersHTMLUnderBothKeys(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	rendering := RenderMessage("Bonjour, *ça* marche", MessageDelivery{}, tr)
	var html, htmlTeams *Value
	for i := range rendering.Fields {
		switch rendering.Fields[i].Key {
		case "html":
			html = &rendering.Fields[i].Value
		case "html_teams":
			htmlTeams = &rendering.Fields[i].Value
		}
	}
	if html == nil || htmlTeams == nil {
		t.Fatalf("fields = %+v, want both html and html_teams", rendering.Fields)
	}
	if html.Kind != ValueString || htmlTeams.Kind != ValueString || html.Text == "" || html.Text != htmlTeams.Text {
		t.Errorf("html = %+v, html_teams = %+v: want the same non-empty text", html, htmlTeams)
	}
}

func TestContentTargetOfAChatIsNeutral(t *testing.T) {
	if got := ContentTargetFor(ChannelTypeChat1a1, false); got != "chat" {
		t.Errorf("ContentTargetFor(chat) = %q, want the neutral %q", got, "chat")
	}
}
