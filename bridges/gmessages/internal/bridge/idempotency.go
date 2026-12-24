// Stored 0600, so no POST /send is replayed across retries or restarts.
// Only the key, a hash, the tmp_id and safe metadata are kept: never text, numbers or contacts.
package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"sync"
	"time"
)

const (
	maxIdempotencyRecords = 512
	idempotencyTTL        = 7 * 24 * time.Hour
)

type IdempotencyState string

const (
	IdempotencyInFlight      IdempotencyState = "in_flight"
	IdempotencySucceeded     IdempotencyState = "succeeded"
	IdempotencyFailedCertain IdempotencyState = "failed_certain"
	IdempotencyUncertain     IdempotencyState = "uncertain"
)

// Holds the outcome of one POST /send key, never message content or phone numbers.
type IdempotencyRecord struct {
	Key         string           `json:"key"`
	PayloadHash string           `json:"payload_hash"`
	TmpID       string           `json:"tmp_id"`
	State       IdempotencyState `json:"state"`
	HTTPStatus  int              `json:"http_status"`
	SendResult  *SendResult      `json:"send_result,omitempty"`
	ErrorBody   *ErrorBody       `json:"error_body,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

type BeginOutcome int

const (
	BeginAcquired BeginOutcome = iota
	BeginConflict
	BeginInFlight
	BeginReplay
)

type IdempotencyStore struct {
	mu      sync.Mutex
	path    string
	now     func() time.Time
	records map[string]IdempotencyRecord
}

type persistedIdempotencyFile struct {
	Version int                 `json:"version"`
	Records []IdempotencyRecord `json:"records"`
}

func HashSendPayload(req SendRequest) string {
	canon, _ := json.Marshal(struct {
		ConversationID string `json:"c"`
		Phone          string `json:"p"`
		Text           string `json:"t"`
		ReplyToID      string `json:"r"`
	}{
		ConversationID: req.ConversationID,
		Phone:          req.Phone,
		Text:           req.Text,
		ReplyToID:      req.ReplyToID,
	})
	sum := sha256.Sum256(canon)
	return hex.EncodeToString(sum[:])
}

// A record in_flight after a restart is promoted to uncertain, so an interrupted send is never replayed.
func NewIdempotencyStore(path string, nowFn func() time.Time) (*IdempotencyStore, error) {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	s := &IdempotencyStore{
		path:    path,
		now:     nowFn,
		records: make(map[string]IdempotencyRecord),
	}
	if path == "" {
		return s, nil
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return nil, err
	}
	if err := CheckPrivateFileMode(path); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return s, nil
	}
	var pf persistedIdempotencyFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return nil, err
	}
	changed := false
	now := s.now()
	for _, rec := range pf.Records {
		if rec.Key == "" || now.Sub(rec.CreatedAt) > idempotencyTTL {
			changed = true
			continue
		}
		if rec.State == IdempotencyInFlight {
			rec.State = IdempotencyUncertain
			rec.HTTPStatus = 502
			rec.ErrorBody = &ErrorBody{
				Code:    "send_uncertain",
				Message: "Previous send attempt was interrupted before confirmation; do not replay blindly.",
				Certain: false,
			}
			rec.UpdatedAt = now
			changed = true
		}
		s.records[rec.Key] = rec
	}
	if changed {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Resolves replays and conflicts before the connection check.
func (s *IdempotencyStore) Lookup(key, payloadHash string) (BeginOutcome, *IdempotencyRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked()
	existing, ok := s.records[key]
	if !ok {
		return BeginAcquired, nil, false
	}
	cp := cloneRecord(existing)
	if existing.PayloadHash != payloadHash {
		return BeginConflict, &cp, true
	}
	if existing.State == IdempotencyInFlight {
		return BeginInFlight, &cp, true
	}
	return BeginReplay, &cp, true
}

// Persisted before any upstream write.
func (s *IdempotencyStore) Begin(key, payloadHash, tmpID string) (BeginOutcome, *IdempotencyRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked()
	if existing, ok := s.records[key]; ok {
		cp := cloneRecord(existing)
		if existing.PayloadHash != payloadHash {
			return BeginConflict, &cp, nil
		}
		if existing.State == IdempotencyInFlight {
			return BeginInFlight, &cp, nil
		}
		return BeginReplay, &cp, nil
	}

	now := s.now()
	rec := IdempotencyRecord{
		Key:         key,
		PayloadHash: payloadHash,
		TmpID:       tmpID,
		State:       IdempotencyInFlight,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	s.records[key] = rec
	if err := s.saveLocked(); err != nil {
		delete(s.records, key)
		return BeginConflict, nil, err
	}
	cp := cloneRecord(rec)
	return BeginAcquired, &cp, nil
}

func (s *IdempotencyStore) CompleteSuccess(key string, httpStatus int, res SendResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.records[key]
	if !ok {
		return nil
	}
	resCopy := cloneSendResult(res)
	resCopy.IdempotentReplay = false
	rec.State = IdempotencySucceeded
	rec.HTTPStatus = httpStatus
	rec.SendResult = &resCopy
	rec.ErrorBody = nil
	rec.UpdatedAt = s.now()
	s.records[key] = rec
	return s.saveLocked()
}

// 4xx is certain, 5xx uncertain.
func (s *IdempotencyStore) CompleteError(key string, state IdempotencyState, httpStatus int, body ErrorBody) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.records[key]
	if !ok {
		return nil
	}
	errCopy := body
	rec.State = state
	rec.HTTPStatus = httpStatus
	rec.SendResult = nil
	rec.ErrorBody = &errCopy
	rec.UpdatedAt = s.now()
	s.records[key] = rec
	return s.saveLocked()
}

// Only after a certain failure: nothing was sent, so the owner may retry.
func (s *IdempotencyStore) Release(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.records[key]
	if !ok || rec.State != IdempotencyInFlight {
		return nil
	}
	delete(s.records, key)
	return s.saveLocked()
}

func (s *IdempotencyStore) pruneLocked() {
	now := s.now()
	for k, rec := range s.records {
		if rec.State != IdempotencyInFlight && now.Sub(rec.CreatedAt) > idempotencyTTL {
			delete(s.records, k)
		}
	}
	if len(s.records) <= maxIdempotencyRecords {
		return
	}
	all := make([]IdempotencyRecord, 0, len(s.records))
	for _, rec := range s.records {
		all = append(all, rec)
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].CreatedAt.Before(all[j].CreatedAt)
	})
	excess := len(all) - maxIdempotencyRecords
	for _, rec := range all {
		if excess <= 0 {
			break
		}
		if rec.State == IdempotencyInFlight {
			continue
		}
		delete(s.records, rec.Key)
		excess--
	}
}

func (s *IdempotencyStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	all := make([]IdempotencyRecord, 0, len(s.records))
	for _, rec := range s.records {
		all = append(all, rec)
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].Key < all[j].Key
	})
	raw, err := json.Marshal(persistedIdempotencyFile{
		Version: 1,
		Records: all,
	})
	if err != nil {
		return err
	}
	return WritePrivateFile(s.path, raw)
}

func cloneSendResult(in SendResult) SendResult {
	out := in
	if in.MessageID != nil {
		id := *in.MessageID
		out.MessageID = &id
	}
	return out
}

func cloneRecord(in IdempotencyRecord) IdempotencyRecord {
	out := in
	if in.SendResult != nil {
		cp := cloneSendResult(*in.SendResult)
		out.SendResult = &cp
	}
	if in.ErrorBody != nil {
		cp := *in.ErrorBody
		out.ErrorBody = &cp
	}
	return out
}
