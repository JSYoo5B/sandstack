package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (c *catalog) forgetProject(projectID string) {
	c.projectEndpoints = slices.DeleteFunc(c.projectEndpoints, func(a domain.ProjectEndpoint) bool {
		return a.ProjectID == projectID
	})
	c.projectEndpointGroups = slices.DeleteFunc(c.projectEndpointGroups, func(a domain.ProjectEndpointGroup) bool {
		return a.ProjectID == projectID
	})
}

func (r *Resources) AddProjectEndpoint(association domain.ProjectEndpoint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if slices.Contains(r.catalog.projectEndpoints, association) {
		return false
	}
	r.catalog.projectEndpoints = append(r.catalog.projectEndpoints, association)
	return true
}

func (r *Resources) RemoveProjectEndpoint(association domain.ProjectEndpoint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	found := slices.Contains(r.catalog.projectEndpoints, association)
	r.catalog.projectEndpoints = slices.DeleteFunc(r.catalog.projectEndpoints, func(a domain.ProjectEndpoint) bool {
		return a == association
	})
	return found
}

func (r *Resources) RemoveEndpointProjects(endpointID string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.catalog.projectEndpoints = slices.DeleteFunc(r.catalog.projectEndpoints, func(a domain.ProjectEndpoint) bool {
		return a.EndpointID == endpointID
	})
}

func (r *Resources) ListProjectEndpoints() []domain.ProjectEndpoint {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.catalog.projectEndpoints)
}

func (r *Resources) CreateEndpointGroup(record domain.EndpointGroup) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpointGroups.create(record)
}

func (r *Resources) GetEndpointGroup(id string) (domain.EndpointGroup, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpointGroups.get(id)
}

func (r *Resources) ListEndpointGroups() []domain.EndpointGroup {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpointGroups.list()
}

func (r *Resources) UpdateEndpointGroup(record domain.EndpointGroup) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpointGroups.update(record)
}

func (r *Resources) DeleteEndpointGroup(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.catalog.projectEndpointGroups = slices.DeleteFunc(r.catalog.projectEndpointGroups,
		func(a domain.ProjectEndpointGroup) bool { return a.EndpointGroupID == id })
	return r.catalog.endpointGroups.delete(id)
}

func (r *Resources) AddProjectEndpointGroup(association domain.ProjectEndpointGroup) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if slices.Contains(r.catalog.projectEndpointGroups, association) {
		return false
	}
	r.catalog.projectEndpointGroups = append(r.catalog.projectEndpointGroups, association)
	return true
}

func (r *Resources) RemoveProjectEndpointGroup(association domain.ProjectEndpointGroup) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	found := slices.Contains(r.catalog.projectEndpointGroups, association)
	r.catalog.projectEndpointGroups = slices.DeleteFunc(r.catalog.projectEndpointGroups,
		func(a domain.ProjectEndpointGroup) bool { return a == association })
	return found
}

func (r *Resources) ListProjectEndpointGroups() []domain.ProjectEndpointGroup {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.catalog.projectEndpointGroups)
}

func (r *Resources) CreatePolicy(record domain.Policy) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.policies.create(record)
}

func (r *Resources) GetPolicy(id string) (domain.Policy, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.policies.get(id)
}

func (r *Resources) ListPolicies() []domain.Policy {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.policies.list()
}

func (r *Resources) UpdatePolicy(record domain.Policy) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.policies.update(record)
}

func (r *Resources) DeletePolicy(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.policies.delete(id)
}

func (r *Resources) SetPolicyAssociation(association domain.PolicyAssociation) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, existing := range r.catalog.policyAssociations {
		if existing.SameTarget(association) {
			r.catalog.policyAssociations[i] = association
			return
		}
	}
	r.catalog.policyAssociations = append(r.catalog.policyAssociations, association)
}

func (r *Resources) RemovePolicyAssociation(association domain.PolicyAssociation) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.catalog.policyAssociations = slices.DeleteFunc(r.catalog.policyAssociations,
		func(a domain.PolicyAssociation) bool { return a == association })
}

func (r *Resources) ListPolicyAssociations() []domain.PolicyAssociation {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.catalog.policyAssociations)
}
