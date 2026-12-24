// What a key with a reach is told of the qualification still to do (#930).

package core

// NarrowQualification is what the whole cards leave to qualify, worded from the cards the call is shown: whole says
// who is named, shown what is said of them. A person the shown cards leave out keeps their name alone.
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
	// the command that frames the topic comes after those of the people, one for each
	if whole.Topic != nil && len(whole.NextCommands) > 0 {
		out.NextCommands = append(out.NextCommands, whole.NextCommands[len(whole.NextCommands)-1])
	}
	return out
}
