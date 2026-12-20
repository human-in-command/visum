package imap

import "testing"

func TestStatisticsCountConnectionsUntilReset(t *testing.T) {
	a := &Adapter{opts: adapterOptions{stats: &callStats{}}}
	a.opts.stats.countIMAP()
	a.opts.stats.countIMAP()
	a.opts.stats.countSMTP()
	got := a.Statistics()
	imapCount, _ := got.Get("imap")
	smtpCount, _ := got.Get("smtp")
	if imapCount.Int != 2 || smtpCount.Int != 1 {
		t.Fatalf("imap %d, smtp %d", imapCount.Int, smtpCount.Int)
	}
	a.ResetStatistics()
	imapCount, _ = a.Statistics().Get("imap")
	if imapCount.Int != 0 {
		t.Fatalf("a reset must start a new count, got %d", imapCount.Int)
	}
}

func TestStatisticsOfAnAdapterWithoutCounters(t *testing.T) {
	a := &Adapter{}
	a.opts.stats.countSMTP()
	a.ResetStatistics()
	if _, ok := a.Statistics().Get("smtp"); !ok {
		t.Fatal("the keys stand even without counters")
	}
}
