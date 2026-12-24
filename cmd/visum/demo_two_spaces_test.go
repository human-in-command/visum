// Tests of the fictional rows of `visum demo --two-spaces`, without any database: they stay invented, they leave the
// numbers of the plain trial database alone, and every space has its mail and its open wake-up.

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestDemoHomeRowsStayFictional(t *testing.T) {
	for _, person := range demoHomePeople {
		if !strings.HasSuffix(person.mail, ".example") {
			t.Errorf("%s: address %q is not a reserved one", person.slug, person.mail)
		}
	}
	if !strings.HasSuffix(demoHomeAddress, ".example") {
		t.Errorf("home address %q is not a reserved one", demoHomeAddress)
	}
}

func TestDemoHomeMessagesLeaveThePlainNumbersAlone(t *testing.T) {
	people := map[string]bool{}
	for _, person := range demoHomePeople {
		people[person.slug] = true
	}
	channels := map[string]string{}
	for _, c := range demoHomeChannels {
		channels[c.ref] = c.kind
		if c.member != "" && !people[c.member] {
			t.Errorf("%s: unknown member %q", c.ref, c.member)
		}
	}
	mail := false
	for _, m := range demoHomeMessages {
		if m.id <= demoApprovalMessageID {
			t.Errorf("message %d takes a number of the plain trial database", m.id)
		}
		if !people[m.author] || channels[m.channel] == "" {
			t.Errorf("message %d: unknown author %q or conversation %q", m.id, m.author, m.channel)
		}
		mail = mail || channels[m.channel] == "conversation_mail"
	}
	if !mail {
		t.Error("the home space has no mail")
	}
}

func TestDemoHasOneWakeupInEachSpace(t *testing.T) {
	home := map[int64]bool{}
	for _, m := range demoHomeMessages {
		home[m.id] = true
	}
	inHome, atWork := 0, 0
	for _, w := range demoWakeups {
		if home[w.message] {
			inHome++
		} else {
			atWork++
		}
	}
	if inHome != 1 || atWork != 1 {
		t.Errorf("wake-ups: %d at home, %d at work", inHome, atWork)
	}
}

func TestDemoKeyCommandsCoverTheThreeAgents(t *testing.T) {
	lines := demoKeyCommands("visum", "demo.db")
	for i, want := range []string{
		"--label work-agent --role sender --space larkspur",
		"--label home-agent --role sender --space home",
		"--label reader --role reader",
	} {
		if !strings.HasSuffix(lines[i], "client-key create "+want) {
			t.Errorf("line %d: %q", i, lines[i])
		}
	}
}

func TestDemoArrivalWakesAtOnce(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, account := range []string{demoWorkAccount, demoHomeAccount} {
		arrival, known := demoArrivals[account]
		if !known || !strings.HasSuffix(arrival.mail, ".example") {
			t.Fatalf("%s: no fictional arrival: %+v", account, arrival)
		}
		message := demoArrivalMessage(arrival, "", now)
		wait, err := core.ShouldPostpone(message.ReceivedAt, "", core.ToUTCISO(now), core.CalmMinutes,
			core.MaxPostponeMinutes)
		if err != nil || wait {
			t.Errorf("%s: the wake-up would wait: %v %v", account, wait, err)
		}
		if message.Body != arrival.text || demoArrivalMessage(arrival, "Hello", now).Body != "Hello" {
			t.Errorf("%s: text of the message", account)
		}
	}
}
