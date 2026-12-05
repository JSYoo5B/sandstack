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

type EndpointFilterRepository interface {
	AddProjectEndpoint(association domain.ProjectEndpoint) bool
	RemoveProjectEndpoint(association domain.ProjectEndpoint) bool
	RemoveEndpointProjects(endpointID string)
	ListProjectEndpoints() []domain.ProjectEndpoint

	CreateEndpointGroup(record domain.EndpointGroup) bool
	GetEndpointGroup(id string) (domain.EndpointGroup, bool)
	ListEndpointGroups() []domain.EndpointGroup
	UpdateEndpointGroup(record domain.EndpointGroup) bool
	DeleteEndpointGroup(id string) bool

	AddProjectEndpointGroup(association domain.ProjectEndpointGroup) bool
	RemoveProjectEndpointGroup(association domain.ProjectEndpointGroup) bool
	ListProjectEndpointGroups() []domain.ProjectEndpointGroup
}

type PolicyRepository interface {
	CreatePolicy(record domain.Policy) bool
	GetPolicy(id string) (domain.Policy, bool)
	ListPolicies() []domain.Policy
	UpdatePolicy(record domain.Policy) bool
	DeletePolicy(id string) bool

	SetPolicyAssociation(association domain.PolicyAssociation)
	RemovePolicyAssociation(association domain.PolicyAssociation)
	ListPolicyAssociations() []domain.PolicyAssociation
}
