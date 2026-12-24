package core

import "testing"

func TestDevBuildRefused(t *testing.T) {
	cases := []struct {
		program, welcomed string
		trial, want       bool
	}{
		{"0.0.0-dev", "1.4.0-rc.1", false, true},
		{"dev", "v1.3.0", false, true},
		{"0.0.0-dev", "1.4.0-rc.1", true, false},     // a trial database
		{"0.0.0-dev", "", false, false},              // new, or installed from source
		{"0.0.0-dev", "0.0.0-dev", false, false},     // welcomed by a source build
		{"1.4.0-rc.2", "1.4.0-rc.1", false, false},   // a release
		{"main-0123456789ab", "1.3.0", false, false}, // an installation built from main
	}
	for _, c := range cases {
		if got := DevBuildRefused(c.program, c.welcomed, c.trial); got != c.want {
			t.Errorf("DevBuildRefused(%q, %q, %v) = %v", c.program, c.welcomed, c.trial, got)
		}
	}
}

// A development build let in by the variable must not take the published version off the database.
func TestDevBuildKeepsPublishedWelcome(t *testing.T) {
	if _, ok := WelcomedVersionToRecord("0.0.0-dev", "1.4.0-rc.1"); ok {
		t.Error("a development build must not replace a published welcomed version")
	}
}
