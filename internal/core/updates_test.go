// Pure unit tests of the since-last-welcome section (ported from tests/test_accueil_nouveautes.py):
// version tags and keys, title selection, the welcome block and its one-line form.
package core

import "testing"

func TestVersionTagAndNormalize(t *testing.T) {
	if got := NormalizeVersion(" v0.4.1 "); got != "0.4.1" {
		t.Fatalf("normalize: %q", got)
	}
	cases := map[string]string{
		"0.22.0rc1":   "v0.22.0-rc.1",
		"0.22.0-rc.1": "v0.22.0-rc.1",
		"0.22.0":      "v0.22.0",
		"v1.2.3":      "v1.2.3",
	}
	for in, want := range cases {
		if got, ok := VersionTag(in); !ok || got != want {
			t.Fatalf("tag(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := VersionTag(""); ok {
		t.Fatal("empty version has no tag")
	}
}

func TestVersionKeyOrdering(t *testing.T) {
	if !IsNewerVersion("0.22.0", "0.22.0rc2") {
		t.Fatal("stable is newer than its RC")
	}
	if !IsNewerVersion("0.22.0rc10", "0.22.0rc2") {
		t.Fatal("rc10 sorts after rc2 numerically")
	}
	if IsNewerVersion("0.22.0-rc.1", "0.22.0rc1") {
		t.Fatal("dotted and plain RC forms compare equal")
	}
	if IsNewerVersion("0.3.2", "0.22.0") {
		t.Fatal("0.3.2 is older")
	}
	if IsNewerVersion("not-a-version", "0.1.0") || IsNewerVersion("1.0.0", "") {
		t.Fatal("unparseable versions are never newer")
	}
}

func TestAnalyzeAndSelectTitles(t *testing.T) {
	titles := []string{
		"docs: refresh the guide (#382)",
		"feat: add the reading summary (#382)",
		"fix!: drop the old flag (#7)",
		"random words without a type",
		"fix: close the gap (#382)",
	}
	selected, total := SelectTitles(titles, 15)
	if total != 3 || len(selected) != 3 {
		t.Fatalf("selected=%v total=%d", selected, total)
	}
	if selected[0] != "fix!: drop the old flag (#7)" {
		t.Fatalf("breaking first: %v", selected)
	}
	capped, total := SelectTitles(titles, 1)
	if len(capped) != 1 || total != 3 {
		t.Fatalf("capped=%v total=%d", capped, total)
	}
	if got := CleanTitle("feat: x (#12) (#34)"); got != "feat: x (#12)" {
		// The trailing PR suffix is dropped only when an issue already stands in the title.
		t.Fatalf("clean: %q", got)
	}
}

func TestNewsSectionAndShortLine(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{"feat: add the reading summary"}
	block, ok := NewsSection(tr, "0.21.0", "0.22.0rc1", titles, true, "", NewsLineLimit)
	if !ok {
		t.Fatal("a newer version must open the section")
	}
	if _, present := block.Object.Get("titre"); !present {
		t.Fatalf("section keys: %v", block.Object.Keys())
	}
	if _, ok := NewsSection(tr, "0.22.0", "0.22.0", titles, true, "", NewsLineLimit); ok {
		t.Fatal("same version opens nothing")
	}
	line, ok := NewsShortLine(tr, "0.21.0", "0.22.0", titles, true, NewsLineLimit)
	if !ok || line == "" {
		t.Fatalf("short line: %q %v", line, ok)
	}
	links := NewsLinksOf("0.21.0", "0.22.0rc1", "")
	if links.Release != NewsRepoURL+"/releases/tag/v0.22.0-rc.1" {
		t.Fatalf("release link: %q", links.Release)
	}
}

func TestWelcomedVersionToRecord(t *testing.T) {
	cases := []struct {
		installed, seen, want string
		ok                    bool
	}{
		{"1.1.0-rc.5", "", "1.1.0-rc.5", true}, // first welcome: nothing seen yet
		{"v1.2.0", "1.1.0", "1.2.0", true},     // upgrade
		{"1.1.0", "1.2.0", "1.1.0", true},      // downgrade is recorded too
		{"v1.2.0", "1.2.0", "", false},         // already recorded: no write
		{"dev", "1.2.0", "", false},            // unparseable build: never stored
		{"", "1.2.0", "", false},
	}
	for _, c := range cases {
		got, ok := WelcomedVersionToRecord(c.installed, c.seen)
		if got != c.want || ok != c.ok {
			t.Errorf("WelcomedVersionToRecord(%q, %q) = %q, %v; want %q, %v", c.installed, c.seen, got, ok, c.want, c.ok)
		}
	}
	// The rule end to end: record, then nothing is new.
	next, _ := WelcomedVersionToRecord("1.2.0", "1.1.0")
	if IsNewerVersion("1.2.0", next) {
		t.Error("nothing should be new once the installed version is recorded")
	}
	if !IsNewerVersion("1.2.0", "1.1.0") {
		t.Error("an upgrade is news before it is recorded")
	}
}
