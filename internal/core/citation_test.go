// Pure unit tests of the quoted-mail cut (ported from the citation cases): a sure header plus a
// word-for-word earlier mail cuts; any added word, sign or link, a forward, keeps the whole text.
package core

import "testing"

const citationEarlier = "The renewal landed on Friday morning, with the signed copy attached.\nThanks for the detailed note."

func citationMail(newPart string) string {
	return newPart + "\n\nFrom: Nadia Essai\nSent: Monday 19 October 2026 09:12\nTo: Nadia Essai\nSubject: Renewal\n" + citationEarlier
}

func TestFindQuotedCutsWordForWordQuote(t *testing.T) {
	text := citationMail("I signed it this morning.")
	start, id, ok := FindQuoted(text, "Re: Renewal", []QuotedPrecedent{
		{ID: 4, Subject: "Renewal", Body: citationEarlier},
	}, false)
	if !ok || id != 4 || start <= 0 {
		t.Fatalf("quote cut: start=%d id=%d ok=%v", start, id, ok)
	}
}

func TestFindQuotedKeepsTextWhenQuoteDiffers(t *testing.T) {
	text := citationMail("I signed it this morning, plus one added sentence inside the quote.\nExtra line of mine.")
	// The added line sits before the header in this shape; craft the differing quote directly.
	text = "I signed it this morning.\n\nFrom: Nadia Essai\nSent: Monday 19 October 2026 09:12\nTo: Nadia Essai\nSubject: Renewal\n" +
		citationEarlier + "\nOne more word from me."
	if _, _, ok := FindQuoted(text, "Re: Renewal", []QuotedPrecedent{
		{ID: 4, Subject: "Renewal", Body: citationEarlier},
	}, false); ok {
		t.Fatal("a word added after the quote must keep the whole text")
	}
}

func TestFindQuotedNeverCutsForwardOrHeaderless(t *testing.T) {
	text := citationMail("Forwarding the thread.")
	if _, _, ok := FindQuoted(text, "Fw: Renewal", []QuotedPrecedent{
		{ID: 4, Subject: "Renewal", Body: citationEarlier},
	}, false); ok {
		t.Fatal("a forward is never cut")
	}
	if _, _, ok := FindQuoted("No header here at all.", "Renewal", []QuotedPrecedent{
		{ID: 4, Subject: "Renewal", Body: citationEarlier},
	}, false); ok {
		t.Fatal("no sure header, no cut")
	}
}

func TestCitationWordsCountsLinkAndImageAsOneSign(t *testing.T) {
	words := CitationWords("See https://fixture.example/x?y=1 and [image: scan] now!")
	foundLink, foundImage := false, false
	for _, w := range words {
		if w == "\ue001" {
			foundLink = true
		}
		if w == "\ue000" {
			foundImage = true
		}
	}
	if !foundLink || !foundImage {
		t.Fatalf("link and image placeholders expected: %v", words)
	}
}
