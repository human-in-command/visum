package core

import (
	"slices"
	"testing"
)

func TestFusionCheckNeverLightensASeal(t *testing.T) {
	tr := fusionTestTranslator(t)
	states := map[string]TargetSeal{"open": SealOf("", false), "reading": SealOf("2026-01-01T00:00:00Z", true),
		"full": SealOf("2026-01-01T00:00:00Z", false)}
	refused := map[[2]string]bool{{"open", "reading"}: true, {"open", "full"}: true, {"reading", "full"}: true}
	for keptName, kept := range states {
		for absorbedName, absorbed := range states {
			got := FusionCheck(FusionCheckPerson{ID: 3, Seal: kept}, FusionCheckPerson{ID: 4, Seal: absorbed}, false, tr)
			sealRefused := slices.ContainsFunc(got, func(r Refusal) bool { return r.Code == CodePersonSealed })
			if want := refused[[2]string{keptName, absorbedName}]; sealRefused != want || len(got) > 1 {
				t.Errorf("kept %s, absorbed %s: refusals %+v, seal refusal wanted: %v", keptName, absorbedName, got, want)
			}
		}
	}
}
