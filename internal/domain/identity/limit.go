package identity

type Limit struct {
	ID                string
	RegisteredLimitID string
	ServiceID         string
	ResourceName      string
	ProjectID         *string
	DomainID          *string
	RegionID          *string
	ResourceLimit     int64
	Description       *string
}

func (l Limit) Clone() Limit {
	for _, field := range []**string{&l.ProjectID, &l.DomainID, &l.RegionID, &l.Description} {
		if *field != nil {
			value := **field
			*field = &value
		}
	}
	return l
}

func (l Limit) SameOwner(other Limit) bool {
	if l.RegisteredLimitID != other.RegisteredLimitID {
		return false
	}
	if l.ProjectID != nil && *l.ProjectID != "" {
		return other.ProjectID != nil && *l.ProjectID == *other.ProjectID
	}
	return (l.DomainID == nil && other.DomainID == nil) ||
		(l.DomainID != nil && other.DomainID != nil && *l.DomainID == *other.DomainID)
}

type LimitModel struct {
	Name        string
	Description string
}
