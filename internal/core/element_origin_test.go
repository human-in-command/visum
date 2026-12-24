package core

import "testing"

func TestElementShown(t *testing.T) {
	accounts := []ReachAccount{{ID: 1, SpaceID: 10, Slug: "work"}, {ID: 2, SpaceID: 20, Slug: "home"},
		{ID: 3, SpaceID: 10, Slug: "work2"}}
	key := func(id int64, entries ...ReachEntry) *Reach {
		r := ResolveReach(entries, accounts, nil, nil)
		r.KeyID = id
		return r
	}
	space, account := key(1, ReachEntry{SpaceID: 10}), key(2, ReachEntry{AccountID: 1})
	other := key(3, ReachEntry{SpaceID: 20})
	one, two, ten, twenty := int64(1), int64(2), int64(10), int64(20)
	for name, c := range map[string]struct {
		reader  *Reach
		origins []ElementOrigin
		want    bool
	}{
		"no reach sees the unknown":        {nil, nil, true},
		"unknown is left out":              {space, nil, false},
		"common":                           {other, []ElementOrigin{{Common: true}}, true},
		"placed in the space":              {space, []ElementOrigin{{PlacedSpace: ten}}, true},
		"placed in the space of the key":   {account, []ElementOrigin{{PlacedSpace: ten}}, true},
		"placed elsewhere":                 {other, []ElementOrigin{{PlacedSpace: ten}}, false},
		"collected from the account":       {account, []ElementOrigin{{Account: &one, Space: &ten}}, true},
		"collected from another":           {account, []ElementOrigin{{Account: &two, Space: &twenty}}, false},
		"collected in a named space":       {space, []ElementOrigin{{Space: &ten}}, true},
		"space of no account, not named":   {account, []ElementOrigin{{Space: &ten}}, false},
		"proved by a message in reach":     {space, []ElementOrigin{{MessageSeen: true}}, true},
		"proved by another message":        {space, []ElementOrigin{{}}, false},
		"its own writing":                  {account, []ElementOrigin{{WriterKey: 2}}, true},
		"written by a narrower key":        {space, []ElementOrigin{{WriterKey: 2, Writer: account}}, true},
		"written by a wider key":           {account, []ElementOrigin{{WriterKey: 1, Writer: space}}, false},
		"written elsewhere":                {other, []ElementOrigin{{WriterKey: 1, Writer: space}}, false},
		"writer with no reach any more":    {space, []ElementOrigin{{WriterKey: 9}}, false},
		"writer whose reach holds naught":  {space, []ElementOrigin{{WriterKey: 9, Writer: &Reach{}}}, false},
		"one of several origins is enough": {other, []ElementOrigin{{PlacedSpace: ten}, {PlacedSpace: twenty}}, true},
	} {
		if got := ElementShown(c.reader, c.origins); got != c.want {
			t.Errorf("%s: shown %t, want %t", name, got, c.want)
		}
	}
}

func TestProofMessage(t *testing.T) {
	for text, want := range map[string]int64{"message:12": 12, " message:3 ": 3, "message:0": 0, "message:x": 0,
		"see message:12": 0, "12": 0, "": 0} {
		if got := ProofMessage(text); got != want {
			t.Errorf("ProofMessage(%q) = %d, want %d", text, got, want)
		}
	}
}
