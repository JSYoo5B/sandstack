package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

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
	r.authReceipts[record.ID] = record.Clone()
	return true
}

func (r *Resources) GetAuthReceipt(id string) (domain.AuthReceiptRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, found := r.authReceipts[id]
	return record.Clone(), found
}
