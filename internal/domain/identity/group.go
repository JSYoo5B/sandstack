package identity

import "time"

type GroupRecord struct {
	ID          string
	Name        string
	DomainID    string
	Description *string
	Extra       Attributes

	MembershipExpiresAt *time.Time
}

func (g GroupRecord) Clone() GroupRecord {
	g.Description = cloneString(g.Description)
	g.Extra = g.Extra.Clone()
	g.MembershipExpiresAt = cloneTime(g.MembershipExpiresAt)
	return g
}

type Membership struct {
	GroupID string
	UserID  string
}

type ExpiringMembership struct {
	GroupID            string
	UserID             string
	IdentityProviderID string
	LastVerified       time.Time
}
