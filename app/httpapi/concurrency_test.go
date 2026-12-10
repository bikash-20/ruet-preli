package httpapi

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
)

// TestConcurrentBurstsAreCorrect covers the concurrency dimension (PS §11,
// 12 marks) and PS §12's load profile: "several of our nights at once, bursts
// of about 30 requests".
//
// Every night here runs its own SESSION_START and then a burst of transfers,
// all at the same time as the other nights. Each night must end with exactly
// the balance its own arithmetic implies, and no night may see another's
// money. The point is not that the server survives the load — it is that
// concurrent nights do not interfere.
func TestConcurrentBurstsAreCorrect(t *testing.T) {
	ts := newTestServer(t)

	const (
		nights      = 8
		burst       = 30
		opening     = 1_000_000
		perTransfer = 1000
	)

	// Each night gets its own opening balance, so a leaked balance would show
	// up as a wrong final total.
	var wg sync.WaitGroup
	errs := make(chan error, nights)

	for n := 0; n < nights; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()

			sid := fmt.Sprintf("S-CONC-%d", n)
			g := newGenerator(sid)
			accts := accounts([3]any{"A-1", "C-1", opening})

			// SESSION_START.
			body, err := json.Marshal(g.start(accts, 100, ruleset("R-1")))
			if err != nil {
				errs <- fmt.Errorf("night %d: marshal start: %w", n, err)
				return
			}
			status, raw, err := postBytesSafe(ts.URL, body)
			if err != nil {
				errs <- fmt.Errorf("night %d: SESSION_START: %w", n, err)
				return
			}
			if status != 200 {
				errs <- fmt.Errorf("night %d: SESSION_START: %d %s", n, status, raw)
				return
			}

			// The burst: each transfer moves perTransfer out of the account.
			var last map[string]any
			for i := 0; i < burst; i++ {
				ev := g.transfer("A-1", perTransfer, "NPSB", "X-1")
				b, err := json.Marshal(ev)
				if err != nil {
					errs <- fmt.Errorf("night %d: marshal transfer: %w", n, err)
					return
				}
				status, raw, err := postBytesSafe(ts.URL, b)
				if err != nil {
					errs <- fmt.Errorf("night %d: transfer %d: %w", n, i, err)
					return
				}
				if status != 200 {
					errs <- fmt.Errorf("night %d: transfer %d: %d %s", n, i, status, raw)
					return
				}
				var out map[string]any
				if err := json.Unmarshal(raw, &out); err != nil {
					errs <- fmt.Errorf("night %d: decode transfer %d: %w", n, i, err)
					return
				}
				if out["decision"] != "APPROVE" {
					errs <- fmt.Errorf("night %d: transfer %d: decision = %v, want APPROVE",
						n, i, out["decision"])
					return
				}
				last = out
			}

			want := int64(opening - burst*perTransfer)
			got, _ := json.Number(fmt.Sprint(last["balance_after"])).Int64()
			if got != want {
				errs <- fmt.Errorf("night %d: balance_after = %d, want %d", n, got, want)
			}
		}(n)
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
}

// TestConcurrentDuplicatesCollapseToOneDecision covers the idempotency
// dimension under concurrency (PS §11, 9 marks).
//
// The same event delivered many times at once must produce one decision and
// one money effect, not one per delivery. Every goroutine sends the same
// seq and the same payload, so all of them must get the same answer back.
func TestConcurrentDuplicatesCollapseToOneDecision(t *testing.T) {
	ts := newTestServer(t)

	g := newGenerator("S-DUP")
	accts := accounts([3]any{"A-1", "C-1", 100000})
	if status, raw := postBytes(t, ts.URL, mustMarshal(t, g.start(accts, 5, ruleset("R-1")))); status != 200 {
		t.Fatalf("SESSION_START: %d %s", status, raw)
	}

	ev := g.transfer("A-1", 30000, "NPSB", "X-1")
	body := mustMarshal(t, ev)

	const copies = 20
	var wg sync.WaitGroup
	bodies := make([][]byte, copies)
	statuses := make([]int, copies)
	failures := make([]error, copies)

	wg.Add(copies)
	for i := 0; i < copies; i++ {
		go func(i int) {
			defer wg.Done()
			statuses[i], bodies[i], failures[i] = postBytesSafe(ts.URL, body)
		}(i)
	}
	wg.Wait()

	for i := range copies {
		if failures[i] != nil {
			t.Fatalf("copy %d: %v", i, failures[i])
		}
		if statuses[i] != 200 {
			t.Fatalf("copy %d: status %d, want 200; body %s", i, statuses[i], bodies[i])
		}
		if string(bodies[i]) != string(bodies[0]) {
			t.Errorf("copy %d: body %s, want the same as copy 0: %s", i, bodies[i], bodies[0])
		}
	}

	// The money moved exactly once: the balance is 70000, not 100000 minus
	// 30000 twenty times.
	ev2 := g.transfer("A-1", 1, "NPSB", "X-2")
	status, raw := postBytes(t, ts.URL, mustMarshal(t, ev2))
	if status != 200 {
		t.Fatalf("probe transfer: %d %s", status, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode probe: %v", err)
	}
	got, _ := json.Number(fmt.Sprint(out["balance_after"])).Int64()
	if got != 69999 {
		t.Errorf("balance_after = %d, want 69999 (the duplicate moved the money once)", got)
	}
}
