package identity

import (
	"slices"
	"time"
)

// MaxRedelegationCount is Keystone's default [trust] max_redelegation_count.
const MaxRedelegationCount = 3

type TrustRecord struct {
	ID                 string
	TrustorUserID      string
	TrusteeUserID      string
	ProjectID          string
	Impersonation      bool
	ExpiresAt          *time.Time
	RemainingUses      *int
	RedelegatedTrustID string
	RedelegationCount  int
	RedelegationNull   bool
	RoleIDs            []string
	Extra              Attributes
}

func (t TrustRecord) Clone() TrustRecord {
	t.ExpiresAt = cloneTime(t.ExpiresAt)
	if t.RemainingUses != nil {
		remaining := *t.RemainingUses
		t.RemainingUses = &remaining
	}
	t.RoleIDs = slices.Clone(t.RoleIDs)
	t.Extra = t.Extra.Clone()
	return t
}

func (t TrustRecord) Expired(now time.Time) bool {
	return t.ExpiresAt != nil && now.After(*t.ExpiresAt)
}

func (t TrustRecord) Exhausted() bool {
	return t.RemainingUses != nil && *t.RemainingUses <= 0
}

// Duplicates reports whether two trusts collide on Keystone's
// duplicate_trust_constraint, where NULL columns never compare equal.
func (t TrustRecord) Duplicates(other TrustRecord) bool {
	return t.ProjectID != "" && t.ExpiresAt != nil && other.ExpiresAt != nil &&
		t.TrustorUserID == other.TrustorUserID && t.TrusteeUserID == other.TrusteeUserID &&
		t.ProjectID == other.ProjectID && t.Impersonation == other.Impersonation &&
		t.ExpiresAt.Equal(*other.ExpiresAt)
}
