package identity

import "slices"

type ProjectRecord struct {
	ID          string
	Name        string
	DomainID    string
	ParentID    string
	Description *string
	Enabled     bool
	IsDomain    bool
	Tags        []string
	Options     Attributes
	Extra       Attributes
}

func (p ProjectRecord) Clone() ProjectRecord {
	p.Description = cloneString(p.Description)
	p.Tags = slices.Clone(p.Tags)
	p.Options = p.Options.Clone()
	p.Extra = p.Extra.Clone()
	return p
}

func (p ProjectRecord) Immutable() bool {
	return p.Options.Flag(ImmutableOption)
}

func (p ProjectRecord) HasTag(tag string) bool {
	return slices.Contains(p.Tags, tag)
}

func (p ProjectRecord) Domain() DomainRecord {
	return DomainRecord{
		ID:          p.ID,
		Name:        p.Name,
		Description: cloneString(p.Description),
		Enabled:     p.Enabled,
		Tags:        slices.Clone(p.Tags),
		Options:     p.Options.Clone(),
		Extra:       p.Extra.Clone(),
	}
}

func (p ProjectRecord) Node() ProjectNode {
	return ProjectNode{ID: p.ID, DomainID: p.DomainID, ParentID: p.ParentID, IsDomain: p.IsDomain}
}

type ProjectNode struct {
	ID       string
	DomainID string
	ParentID string
	IsDomain bool
}
