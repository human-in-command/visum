package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const storedPersonSegment = "personne" //nolint:misspell // stored signal key, shared with Python

var personSignalFamilies = []string{"confiance", "fiche", "style"} //nolint:misspell // stored family names, shared with Python

func publicSignalKey(key string) string {
	family, rest, found := strings.Cut(key, ":")
	if !found || !slices.Contains(core.LearningFamilies, family) {
		return key
	}
	if id, ok := strings.CutPrefix(rest, storedPersonSegment+":"); ok && slices.Contains(personSignalFamilies, family) {
		rest = choiceEnglish(storedPersonSegment) + ":" + id
	}
	return choiceEnglish(family) + ":" + rest
}

func internalSignalKey(raw string) (string, error) {
	word, rest, found := strings.Cut(raw, ":")
	if !found {
		return raw, nil
	}
	word = strings.ToLower(strings.TrimSpace(word))
	family, current := choiceInternal(core.LearningFamilies, word)
	if !current {
		if !slices.Contains(core.LearningFamilies, word) {
			return raw, nil
		}
		family = word
	}
	stored := false
	if slices.Contains(personSignalFamilies, family) {
		if id, ok := strings.CutPrefix(rest, choiceEnglish(storedPersonSegment)+":"); ok {
			rest = storedPersonSegment + ":" + id
		} else {
			stored = strings.HasPrefix(rest, storedPersonSegment+":")
		}
	}
	key := family + ":" + rest
	if !current || stored {
		return "", fmt.Errorf("invalid value '%s' (choose from: %s)", raw, publicSignalKey(key))
	}
	return key, nil
}

func publicFamilyList() string {
	names := make([]string, len(core.LearningFamilies))
	for i, family := range core.LearningFamilies {
		names[i] = choiceEnglish(family)
	}
	return strings.Join(names, ", ")
}
