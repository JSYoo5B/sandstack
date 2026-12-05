package identity

type EndpointGroup struct {
	ID          string
	Name        string
	Description *string
	Filters     Attributes
}

func (g EndpointGroup) Clone() EndpointGroup {
	g.Description = cloneString(g.Description)
	g.Filters = g.Filters.Clone()
	return g
}

type ProjectEndpoint struct {
	ProjectID  string
	EndpointID string
}

type ProjectEndpointGroup struct {
	ProjectID       string
	EndpointGroupID string
}

type Policy struct {
	ID    string
	Type  string
	Blob  any
	Extra Attributes
}

func (p Policy) Clone() Policy {
	p.Blob = cloneValue(p.Blob)
	p.Extra = p.Extra.Clone()
	return p
}

type PolicyAssociation struct {
	PolicyID   string
	EndpointID string
	ServiceID  string
	RegionID   string
}

func (a PolicyAssociation) SameTarget(other PolicyAssociation) bool {
	return a.EndpointID == other.EndpointID && a.ServiceID == other.ServiceID && a.RegionID == other.RegionID
}
