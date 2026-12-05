package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

type CatalogRepository interface {
	CreateRegion(record domain.Region) bool
	GetRegion(id string) (domain.Region, bool)
	ListRegions() []domain.Region
	UpdateRegion(record domain.Region) bool
	DeleteRegion(id string) bool

	CreateService(record domain.Service) bool
	GetService(id string) (domain.Service, bool)
	ListServices() []domain.Service
	UpdateService(record domain.Service) bool
	DeleteService(id string) bool

	CreateEndpoint(record domain.Endpoint) bool
	GetEndpoint(id string) (domain.Endpoint, bool)
	ListEndpoints() []domain.Endpoint
	UpdateEndpoint(record domain.Endpoint) bool
	DeleteEndpoint(id string) bool
}
