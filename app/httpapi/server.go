package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"nightwatch/domain"
	"nightwatch/rules"
	"nightwatch/session"
)

const (
	maxBodyBytes      = 1 << 20
	endedSessionTTL   = 20 * time.Minute
	idleSessionTTL    = 60 * time.Minute
	sweepInterval     = 5 * time.Minute
)

// Server is the HTTP boundary for GET /health and POST /decide.
type Server struct {
	compiler *rules.Compiler

	mu       sync.RWMutex
	sessions map[string]*session.Session

	stopSweep chan struct{}
	closeOnce sync.Once
}

// NewServer builds a server with the given rule compiler and starts its
// background idle-session sweeper (for 48-hour memory stability).
func NewServer(compiler *rules.Compiler) *Server {
	if compiler == nil {
		compiler = rules.NewCompiler(rules.ConfigFromEnv())
	}
	s := &Server{
		compiler:  compiler,
		sessions:  make(map[string]*session.Session),
		stopSweep: make(chan struct{}),
	}
	go s.sweepLoop()
	return s
}

// Close stops the background sweeper and releases any active session timers.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		close(s.stopSweep)
		s.mu.Lock()
		for _, sess := range s.sessions {
			sess.Close()
		}
		s.mu.Unlock()
	})
}

func (s *Server) sweepLoop() {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			now := time.Now()
			s.mu.Lock()
			for id, sess := range s.sessions {
				if sess.IsExpired(now, endedSessionTTL, idleSessionTTL) {
					sess.Close()
					delete(s.sessions, id)
				}
			}
			s.mu.Unlock()
		case <-s.stopSweep:
			return
		}
	}
}

// SessionCount returns the number of active sessions in memory (for tests/metrics).
func (s *Server) SessionCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.sessions)
}

// SessionFor returns an existing session by ID (for invariant watchdog tests).
func (s *Server) SessionFor(id string) *session.Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessions[id]
}

// Handler returns the HTTP mux.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/decide", s.handleDecide)
	return mux
}

// handleHealth answers GET /health (PS §5) with 200 {"status":"ok"}.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// handleDecide answers POST /decide (PS §5, §8).
func (s *Server) handleDecide(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, errf(http.StatusBadRequest, ErrMalformedJSON))
		return
	}

	// Step A: Decode & validate envelope -> type -> timestamps (PS §8.4).
	dec, apiErr := decode(body)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if apiErr := dec.validateEnvelope(); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if !knownType(dec.Env.Type) {
		writeError(w, errf(http.StatusBadRequest, ErrUnknownType))
		return
	}
	evType := domain.EventType(dec.Env.Type)

	ts, apiErr := parseTS(dec.Env.TS)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if _, apiErr := parseTS(dec.Env.ReceivedAt); apiErr != nil {
		writeError(w, apiErr)
		return
	}

	ev := &domain.Event{
		SessionID: dec.Env.SessionID,
		Seq:       dec.Env.Seq,
		Type:      evType,
		TS:        ts,
		Received:  t0,
		Raw:       dec.Raw,
		Body:      dec.Body,
	}

	// Step B: Session existence check (without leaking ghost sessions on 400).
	var sess *session.Session
	if evType == domain.EvSessionStart {
		// Validate SESSION_START required fields before allocating session state.
		if apiErr := checkRequired(dec, evType); apiErr != nil {
			writeError(w, apiErr)
			return
		}
		if apiErr := checkValues(dec, evType, ev); apiErr != nil {
			writeError(w, apiErr)
			return
		}
		sess = s.getOrCreateSession(ev.SessionID)
	} else {
		var ok bool
		sess, ok = s.lookupExisting(ev.SessionID)
		if !ok || !sess.Opened() {
			writeError(w, errf(http.StatusBadRequest, ErrUnknownSession))
			return
		}
		if apiErr := checkRequired(dec, evType); apiErr != nil {
			writeError(w, apiErr)
			return
		}
		if apiErr := checkValues(dec, evType, ev); apiErr != nil {
			writeError(w, apiErr)
			return
		}
	}

	hash := hashBody(dec.Tree)

	// Step C: Submit to per-session async OOO sequencer & idempotency barrier.
	stored, seqErr := sess.Submit(r.Context(), ev, hash, func(ctx context.Context, e *domain.Event) (*session.StoredResponse, error) {
		resp, dispErr := s.dispatch(ctx, sess, e)
		if dispErr != nil {
			return nil, dispErr
		}
		return &session.StoredResponse{
			Status: resp.Status,
			Body:   renderResponse(resp),
		}, nil
	})
	if seqErr != nil {
		var aErr *apiError
		switch {
		case errors.As(seqErr, &aErr):
			writeError(w, aErr)
		case errors.Is(seqErr, session.ErrPayloadMismatch):
			writeError(w, errf(http.StatusConflict, ErrPayloadMismatch))
		case errors.Is(seqErr, session.ErrStaleSeq):
			writeError(w, errf(http.StatusConflict, ErrStaleSeq))
		default:
			slog.Warn("request aborted while waiting",
				"session_id", ev.SessionID, "seq", ev.Seq, "err", seqErr)
			writeError(w, errf(http.StatusRequestTimeout, ErrStaleSeq))
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(stored.Status)
	_, _ = w.Write(stored.Body)

	slog.Debug("decide",
		"session_id", ev.SessionID,
		"seq", ev.Seq,
		"type", ev.Type,
		"status", stored.Status,
		"ms", time.Since(t0).Milliseconds(),
	)
}

func (s *Server) dispatch(ctx context.Context, sess *session.Session, ev *domain.Event) (*session.Response, *apiError) {
	switch ev.Type {
	case domain.EvSessionStart:
		return s.handleSessionStart(ctx, sess, ev)
	case domain.EvRulesUpdate:
		return s.handleRulesUpdate(ctx, sess, ev)
	case domain.EvAnalystVerdict:
		return sess.ApplyVerdict(ev), nil
	case domain.EvSessionEnd:
		return plainAck(), nil
	}

	// Non-money events skip the entire pipeline (PS §10.2).
	if ev.Class() == domain.ClassNonMoney {
		return plainAck(), nil
	}

	// Money events: account_id (and INTERNAL receiver) must be in config.accounts.
	if !sess.KnownAccount(ev.AccountID()) {
		return nil, errf(http.StatusBadRequest, ErrUnknownAccount)
	}
	if ev.Type == domain.EvTransfer {
		if rail, _ := ev.PathString("event.rail"); rail == "INTERNAL" {
			if !sess.KnownAccount(ev.CounterpartyAccountID()) {
				return nil, errf(http.StatusBadRequest, ErrUnknownAccount)
			}
		}
	}

	return sess.Decide(ev), nil
}

func plainAck() *session.Response {
	return &session.Response{
		Status:       http.StatusOK,
		Decision:     domain.DecAck,
		ReasonCodes:  []domain.Reason{domain.ReasonNone},
		MatchedRules: []string{},
		Actions:      []session.Action{},
	}
}

// handleSessionStart opens the night (PS §7.7, RL §1.8).
func (s *Server) handleSessionStart(ctx context.Context, sess *session.Session, ev *domain.Event) (*session.Response, *apiError) {
	cfg, accounts, rawRules, apiErr := parseConfig(ev)
	if apiErr != nil {
		return nil, apiErr
	}

	compiled, err := s.compiler.CompileRuleset(ctx, rawRules)
	if err != nil {
		// RL §1.8: "After a failed SESSION_START the night exists with its
		// config and accounts but no rules: every event that reaches the rule
		// engine gets the ruleset's default."
		slog.Warn("SESSION_START ruleset compilation failed", "session", ev.SessionID, "err", err)
		defOutcome := domain.Outcome{Decision: domain.DecApprove, Reason: domain.ReasonNone}
		if rawRules != nil {
			if parsedDef, defErr := rules.ParseDefaultOutcome(rawRules.Default); defErr == nil {
				defOutcome = parsedDef
			}
		}
		emptyRules := &domain.Ruleset{
			Version: "",
			Default: defOutcome,
			Rules:   []domain.CompiledRule{},
		}
		sess.Init(cfg, accounts, emptyRules)
		return &session.Response{Status: http.StatusUnprocessableEntity}, nil
	}

	sess.Init(cfg, accounts, compiled)
	return plainAck(), nil
}

// handleRulesUpdate installs a complete replacement ruleset (PS §7.3, RL §1.8).
func (s *Server) handleRulesUpdate(ctx context.Context, sess *session.Session, ev *domain.Event) (*session.Response, *apiError) {
	raw := &rules.RawRuleset{}
	rawJSON, ok := ev.Raw["rules"]
	if !ok {
		return nil, errf(http.StatusBadRequest, ErrMissingField)
	}
	if err := json.Unmarshal(rawJSON, raw); err != nil {
		return nil, errf(http.StatusBadRequest, ErrInvalidField)
	}

	compiled, err := s.compiler.CompileRuleset(ctx, raw)
	if err != nil {
		// RL §1.8: previous ruleset stays in force; 422 still takes its seq turn.
		slog.Warn("RULES_UPDATE compilation failed", "session", ev.SessionID, "err", err)
		return &session.Response{Status: http.StatusUnprocessableEntity}, nil
	}

	sess.SetRules(compiled)
	return plainAck(), nil
}

func (s *Server) lookupExisting(id string) (*session.Session, bool) {
	s.mu.RLock()
	sess, ok := s.sessions[id]
	s.mu.RUnlock()
	return sess, ok
}

func (s *Server) getOrCreateSession(id string) *session.Session {
	s.mu.RLock()
	sess, ok := s.sessions[id]
	s.mu.RUnlock()
	if ok {
		return sess
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[id]; ok {
		return sess
	}
	sess = session.New(id)
	s.sessions[id] = sess
	return sess
}

// hashBody computes a type-preserving, key-order-independent SHA-256 hash of a
// decoded JSON tree (preserving 64-bit integer precision and distinguishing
// types such as number 1 vs string "1").
func hashBody(tree any) string {
	canon, err := json.Marshal(canonicalise(tree))
	if err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprint(tree)))
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256(canon)
	return hex.EncodeToString(sum[:])
}

func canonicalise(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = canonicalise(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = canonicalise(val)
		}
		return out
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return "N:" + strconv.FormatInt(i, 10)
		}
		return "N:" + t.String()
	case string:
		return "S:" + t
	case bool:
		if t {
			return "B:true"
		}
		return "B:false"
	case nil:
		return "Z:null"
	default:
		return v
	}
}

func writeError(w http.ResponseWriter, e *apiError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(errorResponse{Error: e.Code})
}
