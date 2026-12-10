package session

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"nightwatch/domain"
)

// Sequencer-level sentinel errors mapped to exact PS §8.4 HTTP status codes
// by the httpapi layer.
var (
	ErrPayloadMismatch = errors.New("PAYLOAD_MISMATCH")
	ErrStaleSeq        = errors.New("STALE_SEQ")
	ErrSessionClosed   = errors.New("SESSION_CLOSED")
)

// ExecFn executes one validated event under the session lock and returns:
//   - (*StoredResponse, nil) when the event is accepted (200 or 422), OR
//   - (nil, err) when the event fails with a 400 error (must NOT consume seq).
type ExecFn func(ctx context.Context, ev *domain.Event) (*StoredResponse, error)

type seqResult struct {
	resp *StoredResponse
	err  error
}

type pendingSlot struct {
	ev      *domain.Event
	hash    string
	execFn  ExecFn
	waiters []chan seqResult
}

// Submit places an event into the per-session sequencer:
//   - Duplicates (same seq + same hash): return exact stored response verbatim
//     (and collapse concurrent duplicates into a single execution via waiters).
//   - Conflicting duplicates (same seq + different hash): 409 PAYLOAD_MISMATCH.
//   - Late arrivals after a gap timeout skipped their seq: 409 STALE_SEQ.
//   - Out-of-order arrivals (seq > nextSeq): held open up to gap_timeout_ms
//     (1500 ms), then drained in strict ascending seq order.
//   - 400 errors from execFn: change no state, are not stored, and do NOT
//     consume seq.
func (s *Session) Submit(ctx context.Context, ev *domain.Event, hash string, execFn ExecFn) (*StoredResponse, error) {
	// Fast path (outside session lock): already-completed seq.
	if prev := s.Response(ev.Seq); prev != nil {
		if prev.Hash != hash {
			return nil, ErrPayloadMismatch
		}
		return prev, nil
	}

	s.mu.Lock()
	s.lastActivity = time.Now()

	// Re-check under the session lock.
	if prev := s.Response(ev.Seq); prev != nil {
		s.mu.Unlock()
		if prev.Hash != hash {
			return nil, ErrPayloadMismatch
		}
		return prev, nil
	}

	if s.closed {
		s.mu.Unlock()
		return nil, ErrSessionClosed
	}

	// SESSION_START opens the night immediately (seq 1).
	if ev.Type == domain.EvSessionStart {
		resp, err := s.executeLocked(ctx, ev, hash, execFn)
		if err == nil {
			s.drainPendingLocked()
			s.rearmTimerLocked()
		}
		s.mu.Unlock()
		return resp, err
	}

	// Any seq strictly behind nextSeq that is NOT in s.responses was skipped
	// when a previous gap timeout expired -> 409 STALE_SEQ (PS §8.4).
	if ev.Seq < s.nextSeq {
		s.mu.Unlock()
		return nil, ErrStaleSeq
	}

	// In-order arrival: process immediately and drain any contiguous pending seqs.
	if ev.Seq == s.nextSeq {
		resp, err := s.executeLocked(ctx, ev, hash, execFn)
		if err == nil {
			s.drainPendingLocked()
			s.rearmTimerLocked()
		}
		s.mu.Unlock()
		return resp, err
	}

	// Out-of-order arrival (ev.Seq > s.nextSeq):
	// Single-Flight Concurrent Duplicate Shield if already waiting in pending.
	if slot, exists := s.pending[ev.Seq]; exists {
		if slot.hash != hash {
			s.mu.Unlock()
			return nil, ErrPayloadMismatch
		}
		ch := make(chan seqResult, 1)
		slot.waiters = append(slot.waiters, ch)
		s.mu.Unlock()
		return waitForResult(ctx, ch)
	}

	ch := make(chan seqResult, 1)
	s.pending[ev.Seq] = &pendingSlot{
		ev:      ev,
		hash:    hash,
		execFn:  execFn,
		waiters: []chan seqResult{ch},
	}
	if s.gapTimer == nil {
		s.armTimerLocked()
	}
	s.mu.Unlock()

	return waitForResult(ctx, ch)
}

func waitForResult(ctx context.Context, ch <-chan seqResult) (*StoredResponse, error) {
	select {
	case res := <-ch:
		return res.resp, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// executeLocked runs execFn for one in-turn event under s.mu.
func (s *Session) executeLocked(ctx context.Context, ev *domain.Event, hash string, execFn ExecFn) (*StoredResponse, error) {
	resp, err := execFn(ctx, ev)
	if err != nil {
		// 400 error: changes no state, not stored, does NOT consume seq.
		return nil, err
	}
	resp.Hash = hash
	s.StoreResponse(ev.Seq, resp)
	if resp.Status == http.StatusOK {
		s.AppendHistory(ev)
		if ev.Type == domain.EvSessionEnd {
			s.ended = true
		}
	}
	s.Advance(ev.Seq, time.Now())
	return resp, nil
}

// drainPendingLocked executes all contiguous buffered events starting at s.nextSeq.
func (s *Session) drainPendingLocked() {
	for {
		slot, ok := s.pending[s.nextSeq]
		if !ok {
			return
		}
		delete(s.pending, s.nextSeq)

		// Use a background-bounded context so a disconnected peer never aborts
		// a valid in-sequence state transition for remaining waiters.
		execCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		resp, err := s.executeLocked(execCtx, slot.ev, slot.hash, slot.execFn)
		cancel()

		res := seqResult{resp: resp, err: err}
		for _, ch := range slot.waiters {
			ch <- res
		}
		if err != nil {
			// A 400 error did not consume s.nextSeq; stop draining so a valid
			// replacement for s.nextSeq can still arrive.
			return
		}
	}
}

func (s *Session) armTimerLocked() {
	if s.gapTimer != nil {
		s.gapTimer.Stop()
	}
	s.timerGen++
	gen := s.timerGen
	d := s.gapTimeout
	if d <= 0 {
		d = 1500 * time.Millisecond
	}
	s.gapTimer = time.AfterFunc(d, func() {
		s.onGapTimeout(gen)
	})
}

func (s *Session) rearmTimerLocked() {
	if len(s.pending) == 0 {
		if s.gapTimer != nil {
			s.gapTimer.Stop()
			s.gapTimer = nil
		}
		return
	}
	s.armTimerLocked()
}

func (s *Session) onGapTimeout(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || gen != s.timerGen {
		return
	}
	s.gapTimer = nil
	if len(s.pending) == 0 {
		return
	}

	// Find the earliest buffered seq and abandon the missing gap [nextSeq .. minSeq-1].
	minSeq := int64(math.MaxInt64)
	for seq := range s.pending {
		if seq < minSeq {
			minSeq = seq
		}
	}
	if minSeq > s.nextSeq {
		s.nextSeq = minSeq
	}
	s.drainPendingLocked()
	s.rearmTimerLocked()
}
