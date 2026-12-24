// What a key with a reach is told of the qualification still to do (#930).

package core

// A person the shown cards leave out keeps their name alone.
func NarrowQualification(whole, shown *QualificationRequest) *QualificationRequest {
	if whole == nil {
		return nil
	}
	said := map[string]PersonToQualify{}
	if shown != nil {
		for _, person := range shown.People {
			said[person.Slug] = person
		}
	}
	out := &QualificationRequest{People: []PersonToQualify{}, Topic: whole.Topic, NextCommands: []string{},
		Valve: whole.Valve}
	for _, person := range whole.People {
		if narrowed, ok := said[person.Slug]; ok {
			person = narrowed
		} else {
			person.Suggestion, person.Questions = QualificationSuggestion{}, nil
		}
		out.People = append(out.People, person)
		out.NextCommands = append(out.NextCommands, person.NextCommands...)
	}
	if whole.Topic != nil && len(whole.NextCommands) > 0 {
		out.NextCommands = append(out.NextCommands, whole.NextCommands[len(whole.NextCommands)-1])
	}
	return out
}
