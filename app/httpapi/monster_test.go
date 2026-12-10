package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"nightwatch/domain"
	"nightwatch/rules"
)

const monsterSuiteFile = "../testdata/monster_suite.json"

type monsterSuite struct {
	Suite  string         `json:"suite"`
	Nights []monsterNight `json:"nights"`
}

type monsterWave struct {
	Kind  string  `json:"kind"`
	Order []int64 `json:"order"`
}

type monsterDelivery struct {
	Event           json.RawMessage `json:"event"`
	Wave            string          `json:"wave"`
	Block           *int            `json:"block"`
	DeliveryDelayMS int             `json:"delivery_delay_ms"`
	Status          int             `json:"status"`
	Body            json.RawMessage `json:"body"`
}

type monsterMeta struct {
	Name          string `json:"name"`
	Purpose       string `json:"purpose"`
	ParallelGroup string `json:"parallel_group"`
	Assertions    *struct {
		AfterVerdict *struct {
			SourceAvailable      int64 `json:"source_available"`
			DestinationAvailable int64 `json:"destination_available"`
		} `json:"after_verdict"`
	} `json:"assertions"`
}

type monsterNight struct {
	Night      string            `json:"night"`
	Waves      []monsterWave     `json:"waves"`
	Deliveries []monsterDelivery `json:"deliveries"`
	TestMeta   monsterMeta       `json:"test_meta"`
}

// TestMonsterSuite runs all 22 adversarial nights from monster_suite.json
// honoring out-of-order concurrent bursts, parallel session isolation groups,
// late-arrival gap-timeout delays, post-verdict internal balance assertions,
// and ledger invariants.
func TestMonsterSuite(t *testing.T) {
	raw, err := os.ReadFile(monsterSuiteFile)
	if err != nil {
		t.Fatalf("read monster suite: %v", err)
	}
	var suite monsterSuite
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("parse monster suite: %v", err)
	}
	if len(suite.Nights) == 0 {
		t.Fatal("monster suite has no nights")
	}

	srv := NewServer(rules.NewCompiler(rules.Config{Mode: rules.ModeDeterministic}))
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Partition nights into standalone nights and parallel_group buckets.
	groups := make(map[string][]monsterNight)
	groupOrder := make([]string, 0)
	standalone := make([]monsterNight, 0)
	for _, n := range suite.Nights {
		if g := n.TestMeta.ParallelGroup; g != "" {
			if _, ok := groups[g]; !ok {
				groupOrder = append(groupOrder, g)
			}
			groups[g] = append(groups[g], n)
		} else {
			standalone = append(standalone, n)
		}
	}

	for _, n := range standalone {
		n := n
		t.Run(n.Night+"_"+n.TestMeta.Name, func(t *testing.T) {
			runMonsterNight(t, srv, ts.URL, n)
		})
	}

	for _, g := range groupOrder {
		nights := groups[g]
		t.Run("ParallelGroup_"+g, func(t *testing.T) {
			var wg sync.WaitGroup
			for _, n := range nights {
				n := n
				wg.Add(1)
				go func() {
					defer wg.Done()
					runMonsterNight(t, srv, ts.URL, n)
				}()
			}
			wg.Wait()
		})
	}
}

func runMonsterNight(t *testing.T, srv *Server, baseURL string, night monsterNight) {
	t.Helper()
	client := &http.Client{Timeout: 8 * time.Second}
	nightStart := time.Now()
	sessionID := ""

	var srcAccount, dstAccount string
	for _, d := range night.Deliveries {
		var env struct {
			SessionID string `json:"session_id"`
			Type      string `json:"type"`
			Config    *struct {
				Accounts []struct {
					AccountID string `json:"account_id"`
				} `json:"accounts"`
			} `json:"config"`
		}
		if json.Unmarshal(d.Event, &env) == nil {
			if sessionID == "" && env.SessionID != "" {
				sessionID = env.SessionID
			}
			if env.Type == "SESSION_START" && env.Config != nil && len(env.Config.Accounts) >= 2 {
				srcAccount = env.Config.Accounts[0].AccountID
				dstAccount = env.Config.Accounts[1].AccountID
			}
		}
	}

	i := 0
	for i < len(night.Deliveries) {
		d := night.Deliveries[i]

		if d.Wave == "ooo" && d.Block != nil {
			blockID := *d.Block
			j := i
			bySeq := make(map[int64]monsterDelivery)
			for j < len(night.Deliveries) && night.Deliveries[j].Wave == "ooo" &&
				night.Deliveries[j].Block != nil && *night.Deliveries[j].Block == blockID {
				seq := monsterSeqOf(night.Deliveries[j].Event)
				bySeq[seq] = night.Deliveries[j]
				j++
			}

			var order []int64
			if blockID >= 0 && blockID < len(night.Waves) && len(night.Waves[blockID].Order) > 0 {
				order = night.Waves[blockID].Order
			} else {
				for k := i; k < j; k++ {
					order = append(order, monsterSeqOf(night.Deliveries[k].Event))
				}
			}

			// Stagger OOO requests slightly (≤ 20ms total for large bursts, 50ms for small waves)
			// so arrival order matches waves[].order while running concurrently within gap_timeout_ms.
			stagger := 50 * time.Millisecond
			if len(order) > 5 {
				stagger = 5 * time.Millisecond
			}

			type oooResult struct {
				seq    int64
				want   monsterDelivery
				status int
				body   []byte
				err    error
			}
			results := make([]oooResult, len(order))
			var wg sync.WaitGroup
			for idx, seq := range order {
				deliv, ok := bySeq[seq]
				if !ok {
					t.Errorf("%s: wave %d references missing seq %d", night.Night, blockID, seq)
					continue
				}
				wg.Add(1)
				go func(slot int, seq int64, deliv monsterDelivery, delay time.Duration) {
					defer wg.Done()
					if delay > 0 {
						time.Sleep(delay)
					}
					st, body, err := postWithClient(client, baseURL, deliv.Event)
					results[slot] = oooResult{seq: seq, want: deliv, status: st, body: body, err: err}
				}(idx, seq, deliv, time.Duration(idx)*stagger)
			}
			wg.Wait()

			for _, r := range results {
				if r.err != nil {
					t.Errorf("%s seq=%d: POST failed: %v", night.Night, r.seq, r.err)
					continue
				}
				assertMonsterDelivery(t, night.Night, r.want, r.status, r.body)
			}
			i = j
			continue
		}

		// Handle late-delivery delay (local test-runner extension, e.g. T-15).
		if d.DeliveryDelayMS > 0 {
			target := nightStart.Add(time.Duration(d.DeliveryDelayMS) * time.Millisecond)
			if wait := time.Until(target); wait > 0 {
				time.Sleep(wait)
			}
		}

		st, body, err := postWithClient(client, baseURL, d.Event)
		if err != nil {
			t.Errorf("%s delivery[%d] seq=%d: POST failed: %v", night.Night, i, monsterSeqOf(d.Event), err)
			i++
			continue
		}
		assertMonsterDelivery(t, night.Night, d, st, body)
		i++
	}

	if sess := srv.SessionFor(sessionID); sess != nil {
		if err := sess.VerifyInvariants(); err != nil {
			t.Errorf("%s: ledger invariant violation: %v", night.Night, err)
		}
		if night.TestMeta.Assertions != nil && night.TestMeta.Assertions.AfterVerdict != nil {
			av := night.TestMeta.Assertions.AfterVerdict
			sess.Lock()
			gotSrc := sess.AccountBalance(srcAccount)
			gotDst := sess.AccountBalance(dstAccount)
			sess.Unlock()
			if gotSrc != av.SourceAvailable {
				t.Errorf("%s: after_verdict %s available = %d, want %d",
					night.Night, srcAccount, gotSrc, av.SourceAvailable)
			}
			if gotDst != av.DestinationAvailable {
				t.Errorf("%s: after_verdict %s available = %d, want %d",
					night.Night, dstAccount, gotDst, av.DestinationAvailable)
			}
		}
	}
}

func postWithClient(client *http.Client, base string, event json.RawMessage) (int, []byte, error) {
	resp, err := client.Post(base+"/decide", "application/json", bytes.NewReader(event))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, buf.Bytes(), nil
}

func monsterSeqOf(event json.RawMessage) int64 {
	var env struct {
		Seq int64 `json:"seq"`
	}
	_ = json.Unmarshal(event, &env)
	return env.Seq
}

func assertMonsterDelivery(t *testing.T, nightID string, want monsterDelivery, gotStatus int, gotBody []byte) {
	t.Helper()
	seq := monsterSeqOf(want.Event)
	if gotStatus != want.Status {
		t.Errorf("%s seq=%d: HTTP status = %d, want %d\n  got body: %s\n want body: %s",
			nightID, seq, gotStatus, want.Status, string(gotBody), string(want.Body))
		return
	}

	var gotMap, wantMap map[string]any
	if err := json.Unmarshal(gotBody, &gotMap); err != nil {
		t.Errorf("%s seq=%d: invalid JSON response: %v (%s)", nightID, seq, err, string(gotBody))
		return
	}
	if err := json.Unmarshal(want.Body, &wantMap); err != nil {
		t.Errorf("%s seq=%d: invalid expected JSON: %v", nightID, seq, err)
		return
	}

	// PS §8.2: explanation is required non-empty on money events, but exact wording is not scored.
	if _, wantHasExp := wantMap["explanation"]; wantHasExp {
		exp, ok := gotMap["explanation"].(string)
		if !ok || exp == "" {
			t.Errorf("%s seq=%d: expected non-empty explanation on money event, got %v",
				nightID, seq, gotMap["explanation"])
		}
	}
	delete(gotMap, "explanation")
	delete(wantMap, "explanation")

	// PS §8.2: omitted facts and empty {} are equivalent when no facts are reported.
	normalizeEmptyFacts(gotMap)
	normalizeEmptyFacts(wantMap)

	if !reflect.DeepEqual(gotMap, wantMap) {
		gotPretty, _ := json.Marshal(gotMap)
		wantPretty, _ := json.Marshal(wantMap)
		t.Errorf("%s seq=%d: response mismatch\n  got: %s\n want: %s",
			nightID, seq, string(gotPretty), string(wantPretty))
	}
}

func normalizeEmptyFacts(m map[string]any) {
	raw, ok := m["facts"]
	if !ok || raw == nil {
		delete(m, "facts")
		return
	}
	if fm, ok := raw.(map[string]any); ok && len(fm) == 0 {
		delete(m, "facts")
	}
}

var _ = fmt.Sprintf

// TestMonsterSuiteRuleASTs verifies that every rule across all 22 Monster Suite
// nights compiles deterministically without falling back to unknown.* leaves.
func TestMonsterSuiteRuleASTs(t *testing.T) {
	raw, err := os.ReadFile(monsterSuiteFile)
	if err != nil {
		t.Fatalf("read monster suite: %v", err)
	}
	var suite struct {
		Nights []struct {
			Night      string `json:"night"`
			Deliveries []struct {
				Event struct {
					Seq    int64  `json:"seq"`
					Type   string `json:"type"`
					Config *struct {
						Rules rules.RawRuleset `json:"rules"`
					} `json:"config"`
					Rules *rules.RawRuleset `json:"rules"`
				} `json:"event"`
			} `json:"deliveries"`
		} `json:"nights"`
	}
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("parse monster suite: %v", err)
	}
	comp := rules.NewCompiler(rules.Config{Mode: rules.ModeDeterministic})
	for _, n := range suite.Nights {
		for _, d := range n.Deliveries {
			var rs *rules.RawRuleset
			if d.Event.Config != nil {
				rs = &d.Event.Config.Rules
			}
			if d.Event.Rules != nil {
				rs = d.Event.Rules
			}
			if rs == nil || len(rs.Rules) == 0 {
				continue
			}
			compiled, err := comp.CompileRuleset(t.Context(), rs)
			if err != nil {
				t.Errorf("%s seq=%d: compile failed: %v", n.Night, d.Event.Seq, err)
				continue
			}
			for _, r := range compiled.Rules {
				var check func(c domain.Condition)
				check = func(c domain.Condition) {
					if c.Kind == domain.CondLeaf && strings.HasPrefix(c.Fact, "unknown.") {
						t.Errorf("%s seq=%d rule %s compiled to unknown fact %q", n.Night, d.Event.Seq, r.ID, c.Fact)
					}
					for _, ch := range c.Children {
						check(ch)
					}
				}
				check(r.When)
				b, _ := json.Marshal(r)
				t.Logf("%s seq=%d %s -> %s", n.Night, d.Event.Seq, r.ID, string(b))
			}
		}
	}
}
