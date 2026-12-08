package identity

import (
	"slices"
	"time"
)

type AuthReceiptRecord struct {
	ID        string
	UserID    string
	Methods   []string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

func (r AuthReceiptRecord) Clone() AuthReceiptRecord {
	r.Methods = slices.Clone(r.Methods)
	return r
}
