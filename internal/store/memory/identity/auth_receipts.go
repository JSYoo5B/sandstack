package identity

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// CreateAuthReceipt also drops the receipts that expired before the new one.
func (r *Resources) CreateAuthReceipt(record domain.AuthReceiptRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if record.ID == "" {
		return false
	}
	if _, exists := r.authReceipts[record.ID]; exists {
		return false
	}
	if r.authReceipts == nil {
		r.authReceipts = make(map[string]domain.AuthReceiptRecord)
	}
	maps.DeleteFunc(r.authReceipts, func(_ string, stored domain.AuthReceiptRecord) bool {
		return !record.IssuedAt.Before(stored.ExpiresAt)
	})
	r.authReceipts[record.ID] = record.Clone()
	return true
}

func (r *Resources) GetAuthReceipt(id string) (domain.AuthReceiptRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, found := r.authReceipts[id]
	return record.Clone(), found
}
