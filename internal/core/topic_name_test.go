package core

import "testing"

func TestTopicNamedLoosely(t *testing.T) {
	topics := []TopicName{
		{Slug: "quarterly-budget", Label: "Quarterly budget"},
		{Slug: "evenement-annuel", Label: "Événement annuel"},
		{Slug: "salary", Label: "Salary review"},
		{Slug: "salary_review", Label: "Old salaries"},
		{Slug: "merger", Label: "Merger plan", Perimeter: "open"},
		{Slug: "merger-plan", Label: "Merger", Perimeter: topicOwnerOnly},
		{Slug: "layoff", Label: "Layoff", Perimeter: topicOwnerOnly},
		{Slug: "Layoff_", Label: "Layoffs", Perimeter: topicNotToHandle},
		{Slug: "cn-budget", Label: "预算"},
	}
	for ref, want := range map[string]string{
		"Quarterly-budget": "quarterly-budget", "quarterly_budget": "quarterly-budget",
		"  QUARTERLY   BUDGET ": "quarterly-budget", "evenement_annuel": "evenement-annuel",
		"E\u0301ve\u0301nement-Annuel": "evenement-annuel", "Salary-Review": "",
		"MERGER PLAN": "merger-plan", "LAYOFF": "Layoff_", "预算": "cn-budget",
		"budget": "", "quarterly budgets": "", "quarterly.budget": "", "工资": "", "": "", " - _ ": "",
	} {
		got := ""
		if i, ok := TopicNamedLoosely(ref, topics); ok {
			got = topics[i].Slug
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", ref, got, want)
		}
	}
}

func TestTopicOfSameName(t *testing.T) {
	open, owner, never := TopicName{Slug: "a"}, TopicName{Slug: "b", Perimeter: topicOwnerOnly},
		TopicName{Slug: "c", Perimeter: topicNotToHandle}
	for _, c := range []struct {
		topics []TopicName
		want   string
	}{
		{[]TopicName{open, {Slug: "d"}}, "a"},
		{[]TopicName{open, owner}, "b"},
		{[]TopicName{open, owner, never}, "c"},
	} {
		if got := c.topics[TopicOfSameName(c.topics)].Slug; got != c.want {
			t.Errorf("%+v: got %q, want %q", c.topics, got, c.want)
		}
	}
}
