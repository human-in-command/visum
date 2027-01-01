package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func searchConf(t *testing.T, text string) *core.INIFile {
	t.Helper()
	f, err := core.ParseINI([]byte(text))
	if err != nil {
		t.Fatalf("parse INI: %v", err)
	}
	return f
}

func TestSearchONNXSettingsActiveFalseWords(t *testing.T) {
	for _, raw := range []string{"0", "false", "non", "no", "off", "OFF", " No ", "False"} {
		conf := searchConf(t, "[search]\nactive = "+raw+"\n")
		if got := searchONNXSettings(conf); got.Active {
			t.Errorf("[search] active = %q must turn the search by meaning off", raw)
		}
	}
}

func TestSearchONNXSettingsActiveOtherValues(t *testing.T) {
	for _, raw := range []string{"", "1", "true", "oui", "yes", "on", "Actif"} {
		conf := searchConf(t, "[search]\nactive = "+raw+"\n")
		if got := searchONNXSettings(conf); !got.Active {
			t.Errorf("[search] active = %q must keep the search by meaning on", raw)
		}
	}
	if got := searchONNXSettings(searchConf(t, "[search]\nmodel = bge-m3\n")); !got.Active {
		t.Error("an absent [search] active must keep the search by meaning on")
	}
	if got := searchONNXSettings(core.NewINI()); !got.Active {
		t.Error("a configuration without [search] must keep the search by meaning on")
	}
}
