//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"fmt"
	"strings"
	"testing"
)

func TestShownTitleInsertsEmpty(t *testing.T) {
	if got := shownTitleInserts(nil); len(got) != 0 {
		t.Fatalf("nil map produced %d inserts, want 0", len(got))
	}
	if got := shownTitleInserts(map[int64]string{}); len(got) != 0 {
		t.Fatalf("empty map produced %d inserts, want 0", len(got))
	}
}

func TestShownTitleInsertsBindsFreeTextAndSortsBatches(t *testing.T) {
	hidden := make(map[int64]string, 2*shownTitleBatch+5)
	tricky := "O'Brien); DROP TABLE canal; --"
	hidden[1] = tricky
	for i := 2; i <= 2*shownTitleBatch+5; i++ {
		hidden[int64(i)] = fmt.Sprintf("Title %d", i)
	}
	batches := shownTitleInserts(hidden)
	if len(batches) != 3 {
		t.Fatalf("got %d batches, want 3", len(batches))
	}
	wantSizes := []int{shownTitleBatch, shownTitleBatch, 5}
	var nextID int64 = 1
	for i, batch := range batches {
		wantN := wantSizes[i]
		if got := strings.Count(batch.query, "(?,?)"); got != wantN {
			t.Fatalf("batch %d: %d tuples, want %d", i, got, wantN)
		}
		if strings.Contains(batch.query, tricky) || strings.Contains(batch.query, "DROP TABLE") {
			t.Fatalf("batch %d: title text leaked into SQL %q", i, batch.query)
		}
		if len(batch.args) != 2*wantN {
			t.Fatalf("batch %d: %d args, want %d", i, len(batch.args), 2*wantN)
		}
		for j := 0; j < wantN; j++ {
			id, ok := batch.args[2*j].(int64)
			if !ok || id != nextID {
				t.Fatalf("batch %d item %d: got id %v, want %d", i, j, batch.args[2*j], nextID)
			}
			title, ok := batch.args[2*j+1].(string)
			if !ok || title != hidden[nextID] {
				t.Fatalf("batch %d item %d: got title %v, want %q", i, j, batch.args[2*j+1], hidden[nextID])
			}
			nextID++
		}
	}
}
