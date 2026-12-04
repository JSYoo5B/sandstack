package identity

type GroupRecord struct {
	ID          string
	Name        string
	DomainID    string
	Description *string
	Extra       Attributes
}

func (g GroupRecord) Clone() GroupRecord {
	g.Description = cloneString(g.Description)
	g.Extra = g.Extra.Clone()
	return g
}

type Membership struct {
	GroupID string
	UserID  string
}
