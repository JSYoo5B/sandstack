package identity

import "time"

// RevocationEvent records selector values rather than token snapshots. Nil
// selectors are absent; a pointer to an empty value remains explicitly set.
type RevocationEvent struct {
	UserID        *string
	ProjectID     *string
	DomainID      *string
	DomainScopeID *string
	RoleID        *string
	TrustID       *string
	ConsumerID    *string
	AccessTokenID *string
	AuditID       *string
	AuditChainID  *string
	ExpiresAt     *time.Time
	IssuedBefore  time.Time
	RevokedAt     time.Time
}

func (event RevocationEvent) Clone() RevocationEvent {
	event.UserID = cloneString(event.UserID)
	event.ProjectID = cloneString(event.ProjectID)
	event.DomainID = cloneString(event.DomainID)
	event.DomainScopeID = cloneString(event.DomainScopeID)
	event.RoleID = cloneString(event.RoleID)
	event.TrustID = cloneString(event.TrustID)
	event.ConsumerID = cloneString(event.ConsumerID)
	event.AccessTokenID = cloneString(event.AccessTokenID)
	event.AuditID = cloneString(event.AuditID)
	event.AuditChainID = cloneString(event.AuditChainID)
	event.ExpiresAt = cloneTime(event.ExpiresAt)
	return event
}
