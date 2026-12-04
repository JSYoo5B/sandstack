package identity

type Region struct {
	ID             string
	Description    string
	ParentRegionID string
}

type CatalogEntry struct {
	ServiceID     string
	EndpointID    string
	Type          string
	Name          string
	Path          string
	RegionID      string
	ProjectScoped bool
}
