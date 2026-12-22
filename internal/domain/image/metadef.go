package image

import "time"

type MetadefNamespace struct {
	ID          int
	Namespace   string
	DisplayName *string
	Description *string
	Visibility  string
	Protected   bool
	Owner       string
	CreatedAt   time.Time
	UpdatedAt   time.Time

	Associations []MetadefResourceTypeAssociation
	Properties   []MetadefProperty
	Objects      []MetadefObject
	Tags         []MetadefTag
}

type MetadefTag struct {
	ID        int
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type MetadefObject struct {
	ID          int
	Name        string
	Description *string
	Required    []string
	Properties  []MetadefProperty
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type MetadefProperty struct {
	Name   string
	Schema map[string]any
}

type MetadefResourceType struct {
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type MetadefResourceTypeAssociation struct {
	Name             string
	Prefix           *string
	PropertiesTarget *string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}
