package identity

type Region struct {
	ID             string
	Description    string
	ParentRegionID string
	Extra          Attributes
}

func (r Region) Clone() Region {
	r.Extra = r.Extra.Clone()
	return r
}

type Service struct {
	ID      string
	Type    string
	Enabled bool
	Extra   Attributes
}

func (s Service) Clone() Service {
	s.Extra = s.Extra.Clone()
	return s
}

func (s Service) Name() string {
	name, _ := s.Extra["name"].(string)
	return name
}

type Endpoint struct {
	ID        string
	Interface string
	// RegionID is nil without a region. A region may have an empty ID.
	RegionID  *string
	ServiceID string
	URL       string
	Enabled   bool
	Extra     Attributes

	HostRelative bool
}

func (e Endpoint) InRegion(regionID string) bool {
	return e.RegionID != nil && *e.RegionID == regionID
}

func (e Endpoint) Clone() Endpoint {
	if e.RegionID != nil {
		regionID := *e.RegionID
		e.RegionID = &regionID
	}
	e.Extra = e.Extra.Clone()
	return e
}

type CatalogEntry struct {
	ServiceID  string
	EndpointID string
	// InternalEndpointID adds an internal endpoint with the same path.
	InternalEndpointID string
	Type               string
	Name               string
	Path               string
	RegionID           string
	ProjectScoped      bool
}

type CatalogService struct {
	ID        string
	Type      string
	Name      string
	Endpoints []Endpoint
}
