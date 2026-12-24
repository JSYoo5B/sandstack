package identity

import (
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// Sweep opportunistically during writes so tokens that are never used again
// are dropped without a background goroutine or a scan on each issuance.
const sweepInterval = time.Minute

type Tokens struct {
	mu        sync.Mutex
	tokens    map[string]domain.TokenRecord
	nextSweep time.Time
}

func New() *Tokens {
	return &Tokens{tokens: make(map[string]domain.TokenRecord)}
}

func (t *Tokens) Save(record domain.TokenRecord) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !record.IssuedAt.Before(t.nextSweep) {
		for issued, stored := range t.tokens {
			if !record.IssuedAt.Before(stored.ExpiresAt.Add(domain.AllowExpiredTokenWindow)) {
				delete(t.tokens, issued)
			}
		}
		t.nextSweep = record.IssuedAt.Add(sweepInterval)
	}
	t.tokens[record.ID] = record
}

func (t *Tokens) Lookup(id string, now time.Time, expiryWindow time.Duration) (domain.TokenRecord, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	record, exists := t.tokens[id]
	if exists && !now.Before(record.ExpiresAt.Add(domain.AllowExpiredTokenWindow)) {
		delete(t.tokens, id)
		return domain.TokenRecord{}, false
	}
	if !exists || !now.Before(record.ExpiresAt.Add(expiryWindow)) {
		return domain.TokenRecord{}, false
	}
	return record, true
}

func (t *Tokens) Remove(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	delete(t.tokens, id)
}

func (t *Tokens) RemoveUser(userID string) {
	t.revokeUser(userID, func(domain.TokenRecord) bool { return true })
}

func (t *Tokens) RemoveUserIssuedBefore(userID string, limit time.Time) {
	t.revokeUser(userID, func(record domain.TokenRecord) bool { return record.IssuedAt.Before(limit) })
}

func (t *Tokens) revokeUser(userID string, affected func(domain.TokenRecord) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for id, record := range t.tokens {
		if (record.UserID == userID || record.TrustorID == userID) && affected(record) {
			record.Revoked = true
			t.tokens[id] = record
		}
	}
}

func (t *Tokens) RemoveAudit(auditID string, cascade bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for id, record := range t.tokens {
		if record.AuditID == auditID || (cascade && record.AuditChainID == auditID) {
			record.Revoked = true
			t.tokens[id] = record
		}
	}
}

func (t *Tokens) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.tokens = make(map[string]domain.TokenRecord)
	t.nextSweep = time.Time{}
}
