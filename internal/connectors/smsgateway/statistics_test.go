package smsgateway

import "testing"

func TestStatisticsCountRequestsAndSendsUntilReset(t *testing.T) {
	c := &Connector{stats: &callStats{}}
	c.stats.countRequest()
	c.stats.countRequest()
	c.stats.countSend()
	got := c.Statistics()
	requests, _ := got.Get("requetes") //nolint:misspell // key shared with Python
	sends, _ := got.Get("envois")      //nolint:misspell // key shared with Python
	if requests.Int != 2 || sends.Int != 1 {
		t.Fatalf("requests %d, sends %d", requests.Int, sends.Int)
	}
	c.ResetStatistics()
	requests, _ = c.Statistics().Get("requetes") //nolint:misspell // key shared with Python
	if requests.Int != 0 {
		t.Fatalf("a reset must start a new count, got %d", requests.Int)
	}
}

func TestStatisticsOfAConnectorWithoutCounters(t *testing.T) {
	c := &Connector{}
	c.stats.countRequest()
	c.ResetStatistics()
	if _, ok := c.Statistics().Get("envois"); !ok { //nolint:misspell // key shared with Python
		t.Fatal("the keys stand even without counters")
	}
}
