package core

import "testing"

func TestNormalizeNameKeepsOtherScripts(t *testing.T) {
	for name, want := range map[string]string{
		"王伟": "王伟", "王 Wei": "王 wei", "李 Wei": "李 wei", "山田 太郎": "山田 太郎", "がくと": "がくと",
		"김민준": "김민준", "Иван Петров": "иван петров", "Сергей": "сергей", "محمد علي": "محمد علي",
		"مـحمد": "محمد", "प्रिया": "प्रिया", "สมชาย": "สมชาย",
		"Łukasz": "lukasz", "Strauß": "strauss", "Søren": "soren", "Đỗ": "do", "Þór": "thor", "Ægir Œuf": "aegir oeuf",
		"Ｗｅｉ　１２": "wei 12", "🎉 ✨": "", "❤️": "", "... - ??": "", "Петр Иванов": "петр иванов", "Олег Сидоров": "олег сидоров",
		"Tomás": "tomas", "Zoë": "zoe", "François": "francois", "Jürgen": "jurgen", "Nuñez": "nunez",
		"Dvořák": "dvorak", "Ştefan": "stefan", "Gonçalo": "goncalo", "Åse": "ase", "Hélène-Marie": "helene marie",
		"E\u0301mile": "emile", "O\u02bcBrien": "o brien",
	} {
		if got := NormalizeName(name); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestPartySetHoldsAPersonOfAnotherScript(t *testing.T) {
	sealed, plain := NewSealedPartySet(), NewPartySet()
	for id, name := range map[int64]string{7: "Иван Петров", 8: "王 Wei"} {
		sealed.Add(id, "", name)
		plain.Add(id, "", name)
	}
	for name, want := range map[string]struct{ noAddress, addressed, plain bool }{
		"Иван Петров": {true, true, true}, "王 Wei": {true, true, true}, "李 Wei": {true, false, false},
		"Wei": {true, false, false}, "Петр Иванов": {false, false, false}, "": {false, false, false},
		"...": {false, false, false},
	} {
		if got := sealed.Holds(EventParty{Name: name}); got != want.noAddress {
			t.Errorf("Holds(%q) without address = %v, want %v", name, got, want.noAddress)
		}
		if got := sealed.Holds(EventParty{Name: name, Mail: "other@example.com"}); got != want.addressed {
			t.Errorf("Holds(%q) with another address = %v, want %v", name, got, want.addressed)
		}
		if got := plain.Holds(EventParty{Name: name}); got != want.plain {
			t.Errorf("unsealed Holds(%q) = %v, want %v", name, got, want.plain)
		}
	}
}

func TestDifferentNamesOfAnotherScriptAreNotClose(t *testing.T) {
	for _, pair := range [][2]string{{"王伟", "李娜"}, {"王伟", "王芳"}, {"张伟", "王伟"}, {"李 Wei", "王 Wei"},
		{"Иван Петров", "Олег Сидоров"}, {"山田太郎", "佐藤花子"}} {
		if got := NameProximity(pair[0], pair[1]); got >= 0.8 {
			t.Errorf("NameProximity(%q, %q) = %v, want under 0.8", pair[0], pair[1], got)
		}
	}
}

func TestAPunctuationNameHoldsNobody(t *testing.T) {
	sealed := NewSealedPartySet()
	sealed.Add(7, "", "...")
	if sealed.Holds(EventParty{Name: "?!"}) || NameProximity("...", "?!") != 0 || len(HomonymIDs("...", []PersonNameRef{{ID: 1, Name: "?!"}}, 0)) != 0 {
		t.Error("a name of punctuation only must match nobody")
	}
}
