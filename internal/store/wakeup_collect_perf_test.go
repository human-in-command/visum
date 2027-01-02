//nolint:misspell // SQL schema names are French
package store

import (
	"strings"
	"testing"
)

func TestEarlierGroupChannelsAndSeenBeforeSQL(t *testing.T) {
	q := earlierGroupChannelsSQL(3)
	for _, want := range []string{
		"FROM reveil r CROSS JOIN reveil_message rm ON rm.reveil_id=r.id",
		"CROSS JOIN message m ON m.id=rm.message_id",
		"WHERE r.id<? AND " + samePathAs("r"),
		"+rm.message_id IN (SELECT id FROM message WHERE canal_id IN (?,?,?))",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("earlierGroupChannelsSQL missing %q:\n%s", want, q)
		}
	}
	if strings.Contains(strings.ReplaceAll(q, samePathAs("r"), ""), "main.") {
		t.Errorf("earlierGroupChannelsSQL must not use main. outside samePathAs:\n%s", q)
	}

	s := seenBeforeIDsSQL(2)
	for _, want := range []string{
		"FROM reveil r CROSS JOIN reveil_message rm ON rm.reveil_id=r.id",
		"r.pris_en_compte_le IS NOT NULL AND r.id<? AND " + samePathAs("r"),
		"+rm.message_id IN (?,?)",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("seenBeforeIDsSQL missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(strings.ReplaceAll(s, samePathAs("r"), ""), "main.") {
		t.Errorf("seenBeforeIDsSQL must not use main. outside samePathAs:\n%s", s)
	}
}

func TestCheckpointSignaledIDsSQL(t *testing.T) {
	for _, fam := range []string{"reel", "ombre"} {
		q := checkpointSignaledIDsSQL(fam, 4)
		for _, want := range []string{
			"FROM reveil_message rm CROSS JOIN reveil r ON r.id=rm.reveil_id",
			"WHERE rm.message_id IN (?,?,?,?) AND r.motif<>'point' AND " + wakeupDeliveredFilter(fam),
		} {
			if !strings.Contains(q, want) {
				t.Errorf("checkpointSignaledIDsSQL(%q) missing %q:\n%s", fam, want, q)
			}
		}
		if strings.Contains(q, "main.") {
			t.Errorf("checkpointSignaledIDsSQL(%q) must not use main.:\n%s", fam, q)
		}
	}
}

func TestResignLinksAndLaterMaxWakeupSQL(t *testing.T) {
	cand := resignCandidateLinksSQL(2)
	for _, want := range []string{
		"FROM reveil_message rm CROSS JOIN message m ON m.id=rm.message_id",
		"WHERE rm.reveil_id IN (?,?) AND m.statut='nouveau'",
	} {
		if !strings.Contains(cand, want) {
			t.Errorf("resignCandidateLinksSQL missing %q:\n%s", want, cand)
		}
	}
	if strings.Contains(cand, "main.") {
		t.Errorf("resignCandidateLinksSQL must not use main.:\n%s", cand)
	}

	owns := "COALESCE(r.client_key_id,0) NOT IN (1)"
	later := resignLaterMaxWakeupSQL(owns, 3)
	for _, want := range []string{
		"SELECT x.message_id, MAX(x.reveil_id) FROM reveil r CROSS JOIN reveil_message x ON x.reveil_id=r.id",
		"WHERE r.id>? AND " + owns + " AND +x.message_id IN (?,?,?) GROUP BY x.message_id",
	} {
		if !strings.Contains(later, want) {
			t.Errorf("resignLaterMaxWakeupSQL missing %q:\n%s", want, later)
		}
	}
	if strings.Contains(later, "main.") {
		t.Errorf("resignLaterMaxWakeupSQL must not use main.:\n%s", later)
	}
}

func TestSeenMessageIDsAndPaceLastWakeupsSQL(t *testing.T) {
	keyQ := seenMessageIDsSQL(true, "r.client_key_id=7", 2)
	for _, want := range []string{
		"FROM reveil r CROSS JOIN reveil_message rm ON rm.reveil_id=r.id",
		"r.pris_en_compte_le IS NOT NULL AND r.id<? AND r.client_key_id=7 AND +rm.message_id IN (?,?)",
	} {
		if !strings.Contains(keyQ, want) {
			t.Errorf("seenMessageIDsSQL(key) missing %q:\n%s", want, keyQ)
		}
	}

	mainQ := seenMessageIDsSQL(false, "1=1", 3)
	for _, want := range []string{
		"FROM reveil_message rm CROSS JOIN reveil r ON r.id=rm.reveil_id",
		"r.pris_en_compte_le IS NOT NULL AND 1=1 AND rm.message_id IN (?,?,?)",
	} {
		if !strings.Contains(mainQ, want) {
			t.Errorf("seenMessageIDsSQL(main) missing %q:\n%s", want, mainQ)
		}
	}
	if strings.Contains(mainQ, "rm.reveil_id<?") {
		t.Errorf("seenMessageIDsSQL(before=false) must omit reveil_id bound:\n%s", mainQ)
	}
	mainBeforeQ := seenMessageIDsSQL(true, "COALESCE(r.client_key_id,0) NOT IN (1)", 1)
	if !strings.Contains(mainBeforeQ, "rm.reveil_id<?") {
		t.Errorf("seenMessageIDsSQL(main, before=true) missing rm.reveil_id<?:\n%s", mainBeforeQ)
	}

	for _, fam := range []string{"reel", "ombre"} {
		pq := paceLastWakeupsSQL(fam, "1=1", 2)
		for _, want := range []string{
			"SELECT m.canal_id, MAX(r.le) AS le FROM reveil r CROSS JOIN reveil_message rm ON rm.reveil_id=r.id",
			"CROSS JOIN message m ON m.id=rm.message_id",
			wakeupFamilyFilter(fam) + " AND " + wakeupDeliveredFilter(fam) + " AND 1=1",
			"+rm.message_id IN (SELECT id FROM message WHERE canal_id IN (?,?)) GROUP BY m.canal_id",
		} {
			if !strings.Contains(pq, want) {
				t.Errorf("paceLastWakeupsSQL(%q) missing %q:\n%s", fam, want, pq)
			}
		}
		if strings.Contains(pq, "main.") {
			t.Errorf("paceLastWakeupsSQL(%q) must not use main.:\n%s", fam, pq)
		}
	}
}
