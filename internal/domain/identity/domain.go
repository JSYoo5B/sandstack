package identity

import "slices"

type DomainRecord struct {
	ID          string
	Name        string
	Description *string
	Enabled     bool
	Tags        []string
	Options     Attributes
	Extra       Attributes
}

func (d DomainRecord) Clone() DomainRecord {
	d.Description = cloneString(d.Description)
	d.Tags = slices.Clone(d.Tags)
	d.Options = d.Options.Clone()
	d.Extra = d.Extra.Clone()
	return d
}

func (d DomainRecord) Immutable() bool {
	return d.Options.Flag(ImmutableOption)
}

func (d DomainRecord) Project() ProjectRecord {
	return ProjectRecord{
		ID:          d.ID,
		Name:        d.Name,
		Description: cloneString(d.Description),
		Enabled:     d.Enabled,
		IsDomain:    true,
		Tags:        slices.Clone(d.Tags),
		Options:     d.Options.Clone(),
		Extra:       d.Extra.Clone(),
	}
}
