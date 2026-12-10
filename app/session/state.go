// Package session holds the mutable state of one micro-night and runs the
// decision pipeline against it.
//
// Everything in this package is keyed by session_id. Two nights never share a
// lock, a balance, a ruleset or a history, and there is no global mutex
// anywhere in the request path (PS §6: "nights are fully isolated"; PS §11:
// concurrency is 12 of the 100 marks).
package session

import (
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
	// Seq is the event that reserved the money.
	Seq int64
	// AccountID is the debited account.
	AccountID string
	// Amount is the reserved sum.
	Amount int64
	// CounterpartyAccount is the INTERNAL receiver, empty otherwise.
	CounterpartyAccount string
	// IsInternal says whether this is an INTERNAL transfer.
	IsInternal bool
	// TS is when the held event happened, used to pick the capacity bucket.
	TS time.Time
}

// StoredResponse is the verbatim answer we gave for a seq.
//
// PS §6: "Answer a duplicate with exactly the response we gave that seq the
// first time, even if the rules have changed since." So the stored body is
// replayed byte-for-byte, not re-derived.
type StoredResponse struct {
	// Status is the HTTP status (200, 409, 422).
	Status int
	// Body is the JSON body we returned the first time.
	Body []byte
	// Hash is the SHA-256 of the request payload, used to detect
	// PAYLOAD_MISMATCH.
	Hash string
}

// Session is the whole mutable state of one night.
//
// The mutex is per session: it serialises the requests of this night against
// each other and leaves other nights free to run in parallel.
type Session struct {
	mu sync.Mutex

	id     string
	cfg    Config
	// opened is read on the HTTP fast path, before the session lock is
	// taken, and written once by Init under that lock. An atomic keeps the
	// read and the write ordered without a second mutex.
	opened atomic.Bool

	// accounts holds every A- account with its live available balance.
	accounts map[string]int64
	// accountOwner maps an account to its customer id.
	accountOwner map[string]string
	// frozen holds the accounts frozen so far (PS §10.5).
	frozen map[string]bool

	// rules is the live ruleset.
	rules *domain.Ruleset

	// history is every valid, non-duplicate, processed event in seq order.
	// RL §1.6 rule 1.
	history []*domain.Event

	// responses maps a seq to the response we gave it.
	//
	// It has its own RWMutex because the HTTP layer reads it on a fast path
	// that runs before the session lock is taken: a duplicate delivery should
	// not have to wait for the night to finish whatever it is doing. Reads
	// there are concurrent with the write that stores a new response, so the
	// map cannot be guarded by the session mutex alone.
	responsesMu sync.RWMutex
	responses   map[int64]*StoredResponse

	// holds maps a seq to its open hold.
	holds map[int64]*Hold
	// holdUsed counts the final HOLDs per Dhaka-hour bucket (PS §10.3).
	holdUsed map[int]int

	// confirmedFraud holds the payees confirmed as fraud by an analyst.
	confirmedFraud map[string]bool

	// nextSeq is the seq the night expects next (the "turn" pointer).
	nextSeq int64
	// highestSeq is the highest seq we have processed.
	highestSeq int64
	// highestAt is when highestSeq was processed, used for the gap timeout.
	highestAt time.Time
	// gapTimeout is the session's gap timeout.
	gapTimeout time.Duration

	// pending holds out-of-order events waiting for their turn.
	pending map[int64]*domain.Event
	// pendingOrder preserves arrival order of pending events.
	pendingOrder []int64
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
		pending:        make(map[int64]*domain.Event),
		nextSeq:        1,
	}
}

// ID returns the session id.
func (s *Session) ID() string { return s.id }

// Lock takes the session lock. The caller must Unlock.
func (s *Session) Lock() { s.mu.Lock() }

// Unlock releases the session lock.
func (s *Session) Unlock() { s.mu.Unlock() }

// Config returns the session configuration.
func (s *Session) Config() Config { return s.cfg }

// Opened reports whether SESSION_START has been seen.
//
// Safe to call without the session lock.
func (s *Session) Opened() bool { return s.opened.Load() }

// Rules returns the live ruleset.
func (s *Session) Rules() *domain.Ruleset { return s.rules }

// SetRules installs a new live ruleset (RULES_UPDATE).
func (s *Session) SetRules(rs *domain.Ruleset) { s.rules = rs }

// History returns the processed history in seq order.
func (s *Session) History() []*domain.Event { return s.history }

// AccountBalance returns the available balance of an account.
func (s *Session) AccountBalance(id string) int64 { return s.accounts[id] }

// IsFrozen reports whether an account is frozen.
func (s *Session) IsFrozen(id string) bool { return s.frozen[id] }

// KnownAccount reports whether an account is one of the night's A- accounts.
func (s *Session) KnownAccount(id string) bool {
	_, ok := s.accounts[id]
	return ok
}

// AccountOwner returns the customer that owns an account.
func (s *Session) AccountOwner(id string) string { return s.accountOwner[id] }

// ConfirmedFraud reports whether a payee has been confirmed as a fraudster.
func (s *Session) ConfirmedFraud(accountID string) bool {
	return s.confirmedFraud[accountID]
}

// GapTimeout returns the session's gap timeout.
func (s *Session) GapTimeout() time.Duration { return s.gapTimeout }

// HighestAt returns when the highest seq was processed, for the gap timeout.
func (s *Session) HighestAt() time.Time { return s.highestAt }

// NextSeq returns the seq the night expects next.
func (s *Session) NextSeq() int64 { return s.nextSeq }

// HighestSeq returns the highest seq processed so far.
func (s *Session) HighestSeq() int64 { return s.highestSeq }

// Response returns the stored response for a seq.
//
// Safe to call without the session lock: the response map has its own lock.
func (s *Session) Response(seq int64) *StoredResponse {
	s.responsesMu.RLock()
	defer s.responsesMu.RUnlock()
	return s.responses[seq]
}

// StoreResponse records the response for a seq.
//
// Safe to call without the session lock: the response map has its own lock.
func (s *Session) StoreResponse(seq int64, r *StoredResponse) {
	s.responsesMu.Lock()
	defer s.responsesMu.Unlock()
	s.responses[seq] = r
}

// Hold returns the open hold for a seq, if any.
func (s *Session) Hold(seq int64) *Hold { return s.holds[seq] }

// Init opens the session with its configuration and starting balances.
func (s *Session) Init(cfg Config, accounts []Account, rules *domain.Ruleset) {
	s.cfg = cfg
	s.opened.Store(true)
	s.rules = rules
	s.gapTimeout = time.Duration(cfg.GapTimeoutMS) * time.Millisecond
	if s.gapTimeout <= 0 {
		s.gapTimeout = 1500 * time.Millisecond
	}
	for _, a := range accounts {
		s.accounts[a.ID] = a.Opening
		s.accountOwner[a.ID] = a.CustomerID
	}
}

// AppendHistory records a processed event in the night history (RL §1.6 #1).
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

// DhakaHour buckets a timestamp into its Dhaka clock hour (PS §10.3).
func DhakaHour(ts time.Time) int { return ts.In(domain.Dhaka).Hour() }
