package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"

	"nightwatch/domain"
)

type cachedEntry struct {
	When domain.Condition
	Then domain.Outcome
	Stop bool
}

// ruleCache caches compiled rule templates by exact SHA-256 of rule.text so
// repeated texts across sessions, retries, or ruleset updates compile
// deterministically in sub-microsecond time.
type ruleCache struct {
	mu      sync.RWMutex
	entries map[string]cachedEntry
}

func newRuleCache() *ruleCache {
	return &ruleCache{entries: make(map[string]cachedEntry)}
}

func hashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (c *ruleCache) Get(text string) (cachedEntry, bool) {
	key := hashText(text)
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	return e, ok
}

func (c *ruleCache) Put(text string, e cachedEntry) {
	key := hashText(text)
	c.mu.Lock()
	c.entries[key] = e
	c.mu.Unlock()
}
