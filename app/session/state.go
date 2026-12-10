// Package session holds the mutable state of one micro-night and runs the
// decision pipeline and out-of-order sequencer against it.
//
// Everything in this package is keyed by session_id. Two nights never share a
// lock, a balance, a ruleset or a history, and there is no global mutex
// anywhere in the request path (PS §6: "nights are fully isolated"; PS §11:
// concurrency is 12 of the 100 marks).
package session

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"nightwatch/domain"
)

// Config is the session configuration carried by SESSION_START (PS §7.7).
type Config struct {
	NightStart          time.Time
	NightEnd            time.Time
	HoldCapacityPerHour int
	GapTimeoutMS        int
}

// Account is one A- account of the night (PS §7.7).
type Account struct {
	ID         string
	CustomerID string
	Opening    int64
}

// Hold is an open HOLD reservation (PS §10.1, §10.3).
type Hold struct {
	Seq                 int64
	AccountID           string
	Amount              int64
	CounterpartyAccount string
	IsInternal          bool
	TS                  time.Time
}

// StoredResponse is the verbatim answer we gave for a seq.
//
// PS §6: "Answer a duplicate with exactly the response we gave that seq the
// first time, even if the rules have changed since."
type StoredResponse struct {
	Status int
	Body   []byte
	Hash   string
}

// Session is the whole mutable state of one night.
type Session struct {
	mu sync.Mutex

	id     string
	cfg    Config
	opened atomic.Bool

	// Ledger state.
	accounts     map[string]int64
	openingSum   int64
	accountOwner map[string]string
	frozen       map[string]bool

	// Live ruleset.
	rules *domain.Ruleset

	// Strictly seq-ordered processed event history (RL §1.6 rule 1).
	history []*domain.Event

	// Idempotent stored responses (own RWMutex for lock-free fast-path reads).
	responsesMu sync.RWMutex
	responses   map[int64]*StoredResponse

	// Open holds & per-Dhaka-hour hold capacity usage (PS §10.3).
	holds    map[int64]*Hold
	holdUsed map[int]int

	// Confirmed fraud payees (PS §10.4).
	confirmedFraud map[string]bool

	// Per-session out-of-order sequencer state (PS §6, §8.4).
	nextSeq    int64
	highestSeq int64
	highestAt  time.Time
	gapTimeout time.Duration
	pending    map[int64]*pendingSlot
	gapTimer   *time.Timer
	timerGen   uint64

	// Lifecycle metadata for TTL eviction (48-hour uptime hygiene).
	lastActivity time.Time
	ended        bool
	closed       bool
}

// New creates an empty session.
func New(id string) *Session {
	return &Session{
		id:             id,
		accounts:       make(map[string]int64),
		accountOwner:   make(map[string]string),
		frozen:         make(map[string]bool),
		responses:      make(map[int64]*StoredResponse),
		holds:          make(map[int64]*Hold),
		holdUsed:       make(map[int]int),
		confirmedFraud: make(map[string]bool),
		pending:        make(map[int64]*pendingSlot),
		nextSeq:        1,
		gapTimeout:     1500 * time.Millisecond,
		lastActivity:   time.Now(),
	}
}

func (s *Session) ID() string                 { return s.id }
func (s *Session) Lock()                      { s.mu.Lock() }
func (s *Session) Unlock()                    { s.mu.Unlock() }
func (s *Session) Config() Config             { return s.cfg }
func (s *Session) Opened() bool               { return s.opened.Load() }
func (s *Session) Rules() *domain.Ruleset     { return s.rules }
func (s *Session) SetRules(rs *domain.Ruleset) { s.rules = rs }
func (s *Session) History() []*domain.Event   { return s.history }
func (s *Session) AccountBalance(id string) int64 { return s.accounts[id] }
func (s *Session) IsFrozen(id string) bool    { return s.frozen[id] }
func (s *Session) AccountOwner(id string) string { return s.accountOwner[id] }
func (s *Session) ConfirmedFraud(accountID string) bool { return s.confirmedFraud[accountID] }
func (s *Session) GapTimeout() time.Duration  { return s.gapTimeout }
func (s *Session) HighestAt() time.Time       { return s.highestAt }
func (s *Session) NextSeq() int64             { return s.nextSeq }
func (s *Session) HighestSeq() int64          { return s.highestSeq }
func (s *Session) Hold(seq int64) *Hold       { return s.holds[seq] }

func (s *Session) KnownAccount(id string) bool {
	_, ok := s.accounts[id]
	return ok
}

// Response returns the stored response for a seq (safe without session lock).
func (s *Session) Response(seq int64) *StoredResponse {
	s.responsesMu.RLock()
	defer s.responsesMu.RUnlock()
	return s.responses[seq]
}

// StoreResponse records the response for a seq (safe without session lock).
func (s *Session) StoreResponse(seq int64, r *StoredResponse) {
	s.responsesMu.Lock()
	defer s.responsesMu.Unlock()
	s.responses[seq] = r
}

// Init opens the session with its configuration, opening balances, and ruleset.
func (s *Session) Init(cfg Config, accounts []Account, rules *domain.Ruleset) {
	s.cfg = cfg
	s.rules = rules
	s.gapTimeout = time.Duration(cfg.GapTimeoutMS) * time.Millisecond
	if s.gapTimeout <= 0 {
		s.gapTimeout = 1500 * time.Millisecond
	}
	var sum int64
	for _, a := range accounts {
		s.accounts[a.ID] = a.Opening
		s.accountOwner[a.ID] = a.CustomerID
		sum += a.Opening
	}
	s.openingSum = sum
	s.opened.Store(true)
}

// AppendHistory records a processed event in strict ascending seq order.
func (s *Session) AppendHistory(e *domain.Event) {
	s.history = append(s.history, e)
}

// Advance moves the turn pointer past a processed seq.
func (s *Session) Advance(seq int64, now time.Time) {
	if seq >= s.highestSeq {
		s.highestSeq = seq
		s.highestAt = now
	}
	if seq >= s.nextSeq {
		s.nextSeq = seq + 1
	}
}

// IsExpired reports whether this session is idle enough to evict safely.
func (s *Session) IsExpired(now time.Time, endedTTL, idleTTL time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) > 0 {
		return false
	}
	if s.ended {
		return now.Sub(s.lastActivity) > endedTTL
	}
	return now.Sub(s.lastActivity) > idleTTL
}

// Close stops any active gap timer and releases waiting goroutines.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.gapTimer != nil {
		s.gapTimer.Stop()
		s.gapTimer = nil
	}
	for seq, slot := range s.pending {
		for _, ch := range slot.waiters {
			ch <- seqResult{err: ErrSessionClosed}
		}
		delete(s.pending, seq)
	}
}

// VerifyInvariants checks financial invariants across the session ledger:
//   - No account ever has a negative available balance.
//   - History is strictly increasing in seq order.
//   - Every open hold references a known account and positive amount.
func (s *Session) VerifyInvariants() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id, bal := range s.accounts {
		if bal < 0 {
			return fmt.Errorf("account %s has negative available balance %d", id, bal)
		}
	}
	for i := 1; i < len(s.history); i++ {
		if s.history[i].Seq <= s.history[i-1].Seq {
			return fmt.Errorf("history out of seq order at index %d: seq %d after %d",
				i, s.history[i].Seq, s.history[i-1].Seq)
		}
	}
	for seq, h := range s.holds {
		if h.Amount <= 0 {
			return fmt.Errorf("hold seq %d has non-positive amount %d", seq, h.Amount)
		}
		if _, ok := s.accounts[h.AccountID]; !ok {
			return fmt.Errorf("hold seq %d references unknown account %s", seq, h.AccountID)
		}
	}
	return nil
}

// DhakaHour buckets a timestamp into its Dhaka clock hour (PS §10.3).
func DhakaHour(ts time.Time) int { return ts.In(domain.Dhaka).Hour() }
