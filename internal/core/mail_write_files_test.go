package core

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func TestLooksLikeSecretName(t *testing.T) {
	for name, want := range map[string]bool{
		"token.txt": true, "MyToken": true, "my.env": true, ".envrc": true, ".env.local": true, "ID_RSA": true, "\u0131d_rsa": true, "id_ed25519.pub": true,
		"credentials": true, "key.pem": true, "a.KEY": true, "a.p12": true, "a.pfx": true, "a.key\n": true, ".env\u00e9": true,
		"report.pdf": false, "my.envoy": false, "x.env\u00e9": false, "pem.txt": false, "a.keys": false, "": false,
	} {
		if got := looksLikeSecretName(name); got != want {
			t.Errorf("looksLikeSecretName(%+q) = %v, want %v", name, got, want)
		}
	}
}

func TestForbiddenFolder(t *testing.T) {
	for _, c := range []struct {
		file, home string
		system     System
		want       string
	}{
		{"/home/me/report.pdf", "/home/me", SystemLinux, ""},
		{"/home/me/.ssh/config", "/home/me", SystemLinux, ".ssh"},
		{"/home/me/.ssh", "/home/me", SystemLinux, ".ssh"},
		{"/home/me/docs/../.ssh/x", "/home/me/", SystemLinux, ".ssh"},
		{"//home/me//.ssh/x", "/home/me", SystemLinux, ".ssh"},
		{"/home/me/.sshx/y", "/home/me", SystemLinux, ""},
		{"/home/me/.SSH/x", "/home/me", SystemLinux, ""},
		{"/home/me/.local/state/m365-watch/x", "/home/me", SystemLinux, ".local/state/m365"},
		{"/home/me/.local/state/assistant2/x", "/home/me", SystemLinux, ""},
		{"/home/you/.ssh/x", "/home/me", SystemLinux, ""},
		{"/Users/me/.SSH/x", "/Users/me", SystemMacOS, ".ssh"},
		{`C:\Users\Me\.ssh\x`, `c:\users\me`, SystemWindows, ".ssh"},
		{`C:\Users\Me\AppData\ROAMING\x`, `C:\Users\Me`, SystemWindows, "AppData/Roaming"},
		{`C:/Users/Me/AppData/Local/m365-watch/x`, `C:\Users\Me`, SystemWindows, "AppData/Local/m365"},
		{`\\?\C:\Users\Me\.gnupg\x`, `C:\Users\Me`, SystemWindows, ".gnupg"},
		{`C:\Users\Me\Documents\x`, `C:\Users\Me`, SystemWindows, ""},
		{"/home/me/report.pdf", "", SystemLinux, ".config"},
		{"/home/me/report.pdf", "~", SystemLinux, ".config"},
	} {
		if got := ForbiddenFolder(c.file, c.home, c.system); got != c.want {
			t.Errorf("ForbiddenFolder(%q, %q, %v) = %q, want %q", c.file, c.home, c.system, got, c.want)
		}
	}
}

func TestParseForbiddenExtensions(t *testing.T) {
	if got := ParseForbiddenExtensions(" .EXE, *.zip;tar.gz\u00a0,* ."); !slices.Equal(got, []string{"exe", "zip", "tar.gz"}) {
		t.Errorf("extensions %q", got)
	}
	for _, text := range []string{"", " ", "*, ."} {
		if got := ParseForbiddenExtensions(text); !slices.Equal(got, DefaultForbiddenExtensions) {
			t.Errorf("%q gives %q, want the default list", text, got)
		}
	}
}

func TestEvaluateAttachment(t *testing.T) {
	good := LocalFile{Path: "/home/me/report.pdf", RealPath: "/home/me/report.pdf", Name: "report.pdf", Size: 10, Exists: true, IsRegular: true}
	rules := LocalFileRules{Home: "/home/me", System: SystemLinux}
	for _, c := range []struct {
		name   string
		change func(*LocalFile)
		want   int
	}{
		{"plain file", func(*LocalFile) {}, 0},
		{"as big as allowed", func(f *LocalFile) { f.Size = MailFileMax }, 0},
		{"not there", func(f *LocalFile) { f.Exists = false }, 1},
		{"resolved to nothing", func(f *LocalFile) { f.RealPath = "" }, 1},
		{"resolved to a relative path", func(f *LocalFile) { f.RealPath = "report.pdf" }, 1},
		{"link", func(f *LocalFile) { f.IsLink = true }, 1},
		{"directory", func(f *LocalFile) { f.IsRegular = false }, 1},
		{"in a secret folder", func(f *LocalFile) { f.Path, f.RealPath = "/home/me/.ssh/report.pdf", "/home/me/.ssh/report.pdf" }, 1},
		{"resolved to a secret folder", func(f *LocalFile) { f.RealPath = "/home/me/.config/report.pdf" }, 1},
		{"name of a secret", func(f *LocalFile) { f.Name = "token.txt" }, 1},
		{"renamed secret", func(f *LocalFile) { f.Path, f.RealPath = "/home/me/id_rsa", "/home/me/id_rsa" }, 1},
		{"program", func(f *LocalFile) { f.Name = "setup.EXE" }, 1},
		{"program behind a dot", func(f *LocalFile) { f.Name = "setup.exe. " }, 1},
		{"renamed program", func(f *LocalFile) { f.Path, f.RealPath = "/home/me/setup.exe", "/home/me/setup.exe" }, 1},
		{"empty", func(f *LocalFile) { f.Size = 0 }, 1},
		{"negative size", func(f *LocalFile) { f.Size = -1 }, 1},
		{"one byte too many", func(f *LocalFile) { f.Size = MailFileMax + 1 }, 1},
		{"several reasons", func(f *LocalFile) { f.IsLink, f.IsRegular, f.Size, f.Name = true, false, 0, "a.exe" }, 4},
		{"nothing filled in", func(f *LocalFile) { *f = LocalFile{} }, 1},
	} {
		file := good
		c.change(&file)
		got := EvaluateAttachment(file, rules, mustTranslator(t, "en"))
		checkRefusals(t, c.name, got, slices.Repeat([]string{CodeAttachmentForbidden}, c.want)...)
	}
	if got := EvaluateAttachment(good, LocalFileRules{System: SystemLinux}, mustTranslator(t, "en")); len(got) != 1 {
		t.Errorf("a home nobody knows lets a file go: %+v", got)
	}
	rules.ForbiddenExtensions = []string{"pdf"}
	if got := EvaluateAttachment(good, rules, mustTranslator(t, "en")); len(got) != 1 {
		t.Errorf("the extension of the setting is not refused: %+v", got)
	}
}

func TestAttachmentTotals(t *testing.T) {
	tr := mustTranslator(t, "en")
	half := MailFilesTotalMax / 2
	for _, c := range []struct {
		sizes   []int64
		refused bool
	}{
		{nil, false}, {[]int64{half, half}, false}, {[]int64{half, half, 1}, true}, {[]int64{-1}, true},
		{[]int64{math.MaxInt64, 1}, true}, {[]int64{math.MaxInt64, math.MaxInt64, 2}, true},
	} {
		got := EvaluateAttachmentsTotal(c.sizes, tr)
		if (len(got) > 0) != c.refused {
			t.Errorf("total of %v: %+v", c.sizes, got)
		}
		if c.refused {
			checkRefusals(t, "total", got, CodeAttachmentForbidden)
		}
	}
	if got := AttachmentsTotalWarning([]int64{mailFilesTotalNotice}, tr); got != "" {
		t.Errorf("warned too early: %q", got)
	}
	if got := AttachmentsTotalWarning([]int64{21 * mebibyte}, tr); !strings.HasPrefix(got, "ATTACHMENTS: 21 MB in total (above 20 MB)") {
		t.Errorf("warning %q", got)
	}
}

func TestUploadParts(t *testing.T) {
	if NeedsUploadSession(MailDirectFileMax) || !NeedsUploadSession(MailDirectFileMax+1) {
		t.Error("the limit of a direct file moved")
	}
	for _, c := range []struct {
		size int64
		want []ByteRange
	}{
		{0, nil}, {-5, nil}, {MailFileMax + 1, nil}, {1, []ByteRange{{0, 0}}},
		{3932160, []ByteRange{{0, 3932159}}}, {3932165, []ByteRange{{0, 3932159}, {3932160, 3932164}}},
	} {
		if got := UploadParts(c.size); !slices.Equal(got, c.want) {
			t.Errorf("parts of %d: %v, want %v", c.size, got, c.want)
		}
	}
}

func TestCompareSealedFiles(t *testing.T) {
	tr := mustTranslator(t, "en")
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	plan := MailFile{Name: "plan.pdf", Size: 10, Seal: a}
	other := func(change func(*MailFile)) MailFile { f := plan; change(&f); return f }
	for _, c := range []struct {
		name              string
		confirmed, actual []MailFile
		want              []string
	}{
		{"none", nil, nil, nil},
		{"the same, in another order", []MailFile{plan, {Name: "a", Size: 1, Seal: b}}, []MailFile{{Name: "a", Size: 1, Seal: b}, plan}, nil},
		{"another content, same size", []MailFile{plan}, []MailFile{other(func(f *MailFile) { f.Seal = b })}, []string{"attachment modified since confirmation: plan.pdf"}},
		{"another size", []MailFile{plan}, []MailFile{other(func(f *MailFile) { f.Size = 11 })}, []string{"attachment modified since confirmation: plan.pdf"}},
		{"one added", nil, []MailFile{plan}, []string{"attachment added: plan.pdf"}},
		{"one removed", []MailFile{plan}, nil, []string{"attachment removed: plan.pdf"}},
		{"renamed", []MailFile{plan}, []MailFile{other(func(f *MailFile) { f.Name = "x.pdf" })}, []string{"attachment added: x.pdf", "attachment removed: plan.pdf"}},
		{"the same twice", []MailFile{plan}, []MailFile{plan, plan}, []string{"different list of attachments"}},
		{"no seal on either side", []MailFile{{Name: "x", Size: 1}}, []MailFile{{Name: "x", Size: 1}}, []string{"attachment modified since confirmation: x"}},
		{"negative size on both sides", []MailFile{{Name: "x", Size: -1, Seal: a}}, []MailFile{{Name: "x", Size: -1, Seal: a}}, []string{"attachment modified since confirmation: x"}},
	} {
		if got := CompareSealedFiles(c.confirmed, c.actual, tr); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCompareDraftAttachments(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name             string
		announced, draft []MailFile
		want             []string
	}{
		{"the same, with the overhead of the source", []MailFile{{Name: "a", Size: 1000}}, []MailFile{{Name: "a", Size: 3148}}, nil},
		{"one byte too many", []MailFile{{Name: "a", Size: 1000}}, []MailFile{{Name: "a", Size: 3149}}, []string{"different size for a (announced 1000, draft 3149)"}},
		{"big file at the limit", []MailFile{{Name: "a", Size: 100000}}, []MailFile{{Name: "a", Size: 112048}}, nil},
		{"big file past the limit", []MailFile{{Name: "a", Size: 100000}}, []MailFile{{Name: "a", Size: 112049}}, []string{"different size for a (announced 100000, draft 112049)"}},
		{"negative size", []MailFile{{Name: "a", Size: 1}}, []MailFile{{Name: "a", Size: -1}}, []string{"different size for a (announced 1, draft -1)"}},
		{"missing", []MailFile{{Name: "a"}}, nil, []string{"attachment missing from the draft: a"}},
		{"extra", nil, []MailFile{{Name: "a"}}, []string{"extra attachment in the draft: a"}},
		{"announced twice, there once", []MailFile{{Name: "a"}, {Name: "a"}}, []MailFile{{Name: "a"}}, []string{"attachment missing from the draft: a"}},
		{"name in another case", []MailFile{{Name: "a"}}, []MailFile{{Name: "A"}}, []string{"attachment missing from the draft: a", "extra attachment in the draft: A"}},
	} {
		if got := CompareDraftAttachments(c.announced, c.draft, tr); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDatabaseFileNames(t *testing.T) {
	for name, want := range map[string]bool{
		"assistant.db": true, "Assistant.DB": true, "assistant.db-wal": true, "assistant.db-shm": true, "assistant.db-journal": true,
		"assistant-20261230-1200.db": true, "ASSISTANT-20261230-1200_02.DB": true,
		"assistant.dbx": false, "my-assistant.db": false, "stock.db": false,
	} {
		if got := looksLikeSecretName(name); got != want {
			t.Errorf("looksLikeSecretName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestIsVisumDatabaseBytes(t *testing.T) {
	const header = "SQLite format 3\x00"
	for content, want := range map[string]bool{
		header + "CREATE TABLE regle_urgence (id)":        true,
		header + "CREATE TABLE signal_apprentissage (id)": true,
		header + "CREATE TABLE mandat_etat (id)":          true,
		header + "CREATE TABLE reveil_message (id)":       true,
		header + `CREATE TABLE "reponse_titulaire" (id)`:  true, //nolint:misspell // stored table name
		header + "CREATE TABLE client_key (id)":           false,
		header + "CREATE TABLE stock (id)":                false,
		"notes about regle_urgence":                       false,
		"":                                                false,
	} {
		if got := IsVisumDatabaseBytes([]byte(content)); got != want {
			t.Errorf("IsVisumDatabaseBytes(%q) = %v, want %v", content, got, want)
		}
	}
}

func TestEvaluateAttachmentExtraFolders(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		path, real, home, folder string
		system                   System
		want                     int
	}{
		{"/data/state/notes.txt", "/data/state/notes.txt", "/home/me", "/data/state", SystemLinux, 1},
		{"/home/me/link/notes.txt", "/data/state/notes.txt", "/home/me", "/data/state", SystemLinux, 1},
		{"/data/state-old/notes.txt", "/data/state-old/notes.txt", "/home/me", "/data/state", SystemLinux, 0},
		{"/data/state/notes.txt", "/data/state/notes.txt", "/home/me", "data/state", SystemLinux, 0},
		{"/home/me/.ssh/notes.txt", "/home/me/.ssh/notes.txt", "/home/me", "/home/me/.ssh", SystemLinux, 1},
		{`D:\State\notes.txt`, `D:\State\notes.txt`, `C:\Users\Me`, `d:\state`, SystemWindows, 1},
		{`D:\Other\notes.txt`, `D:\Other\notes.txt`, `C:\Users\Me`, `d:\state`, SystemWindows, 0},
		{"/data/notes.txt", "/data/notes.txt", "/home/me", "/", SystemLinux, 0},
		{`D:\notes.txt`, `D:\notes.txt`, `C:\Users\Me`, `D:\`, SystemWindows, 0},
	} {
		file := LocalFile{Path: c.path, RealPath: c.real, Name: "notes.txt", Size: 10, Exists: true, IsRegular: true}
		rules := LocalFileRules{Home: c.home, System: c.system, ExtraForbiddenFolders: []string{"", c.folder}}
		checkRefusals(t, c.path+" in "+c.folder, EvaluateAttachment(file, rules, tr), slices.Repeat([]string{CodeAttachmentForbidden}, c.want)...)
	}
}

func TestEvaluateAttachmentDatabaseContent(t *testing.T) {
	rules := LocalFileRules{Home: "/home/me", System: SystemLinux}
	for _, name := range []string{"notes.txt", "assistant.db"} {
		file := LocalFile{Path: "/home/me/" + name, RealPath: "/home/me/" + name, Name: name, Size: 10, Exists: true, IsRegular: true, IsVisumDatabase: true}
		checkRefusals(t, name, EvaluateAttachment(file, rules, mustTranslator(t, "en")), CodeAttachmentForbidden)
	}
}
