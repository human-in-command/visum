package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func bridgeConf(t *testing.T, text string) *INIFile {
	t.Helper()
	f, err := ParseINI([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBridgeMissingKeysFollowWhatIsEnabled(t *testing.T) {
	cases := []struct {
		name string
		ini  string
		ask  []string
		want []string
	}{
		{"nothing enabled, nothing asked", "", nil, []string{}},
		{"mode bridge: command and thread", "[notification]\nmode = bridge\n", nil, []string{"cmd", "owner_channel"}},
		{"verify bridge adds the author", "[approval]\nverify = bridge\n", nil, []string{"cmd", "owner_channel", "owner_author"}},
		{"set keys are not missing", "[notification]\nmode = bridge\n[bridge]\ncmd = x\n", nil, []string{"owner_channel"}},
		{"blank is missing", "[notification]\nmode = Bridge\n[bridge]\ncmd =   \nowner_channel = 4\n", nil, []string{"cmd"}},
		{"asked keys count", "", []string{"owner_author", "owner_channel"}, []string{"owner_channel", "owner_author"}},
		{"all set", "[notification]\nmode = bridge\n[approval]\nverify = bridge\n[bridge]\ncmd = x\nowner_channel = 1\nowner_author = a\n", nil, []string{}},
	}
	for _, c := range cases {
		if got := BridgeMissingKeys(bridgeConf(t, c.ini), c.ask...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if got := BridgeMissingKeys(nil); got != nil {
		t.Errorf("no configuration: %v", got)
	}
}

func TestBridgeMissingText(t *testing.T) {
	if got := BridgeMissingText([]string{"cmd", "owner_author"}); got != "[bridge] cmd, [bridge] owner_author" {
		t.Errorf("got %q", got)
	}
}

func TestRequiredBridgeSettingNamesEveryMissingKey(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	conf := bridgeConf(t, "[notification]\nmode = bridge\n[approval]\nverify = bridge\n")
	_, err = RequiredBridgeSetting(conf, "owner_channel", "/conf/a.ini", tr)
	var app *AppError
	if !errors.As(err, &app) || app.Code != "config_invalid" {
		t.Fatalf("a configuration error is expected, got %v", err)
	}
	for _, want := range []string{"[bridge] cmd", "[bridge] owner_channel", "[bridge] owner_author", "/conf/a.ini", "help bridge"} {
		if !strings.Contains(app.Reason, want) {
			t.Errorf("reason %q misses %q", app.Reason, want)
		}
	}
	full := bridgeConf(t, "[bridge]\nowner_channel = 42\n")
	if got, err := RequiredBridgeSetting(full, "owner_channel", "x", tr); err != nil || got != "42" {
		t.Errorf("a set value is returned stripped: %q %v", got, err)
	}
}
