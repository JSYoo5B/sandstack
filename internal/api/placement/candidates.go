package placement

import (
	"errors"
	"net/http"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
)

func listCandidates(c *call) error {
	if err := c.query.check(candidatesQuery(c.version)); err != nil {
		return err
	}
	query, err := c.query.candidateQuery(c.version)
	if err != nil {
		return err
	}
	candidates, summaries, err := c.service.AllocationCandidates(query)
	switch {
	case errors.Is(err, app.ErrResourceClassNotFound):
		return badRequest("Invalid resource class in resources parameter: %s", err)
	case errors.Is(err, app.ErrTraitNotFound):
		return badRequest("%s", err)
	case err != nil:
		return err
	}
	requests := make([]map[string]any, len(candidates))
	for i, candidate := range candidates {
		requests[i] = c.candidateView(candidate)
	}
	var requested []string
	for _, group := range query.Groups {
		for _, resource := range group.Resources {
			requested = append(requested, resource.Class)
		}
	}
	described := map[string]any{}
	for _, summary := range summaries {
		described[summary.Provider.UUID] = c.summaryView(summary, requested)
	}
	c.modified(c.now())
	return c.write(http.StatusOK, map[string]any{
		"allocation_requests": requests, "provider_summaries": described,
	})
}

// candidateView has the form that the same microversion takes in
// PUT /allocations/{consumer_uuid}.
func (c *call) candidateView(candidate app.Candidate) map[string]any {
	if c.version < 12 {
		list := make([]map[string]any, len(candidate.Allocations))
		for i, held := range candidate.Allocations {
			list[i] = map[string]any{
				"resource_provider": map[string]string{"uuid": held.ProviderUUID},
				"resources":         resourceMap(held.Resources),
			}
		}
		return map[string]any{"allocations": list}
	}
	allocations := map[string]any{}
	for _, held := range candidate.Allocations {
		allocations[held.ProviderUUID] = map[string]any{"resources": resourceMap(held.Resources)}
	}
	view := map[string]any{"allocations": allocations}
	if c.version >= 34 {
		mappings := map[string][]string{}
		for _, mapping := range candidate.Mappings {
			mappings[mapping.Suffix] = mapping.Providers
		}
		view["mappings"] = mappings
	}
	return view
}

func (c *call) summaryView(summary app.ProviderSummary, requested []string) map[string]any {
	resources := map[string]any{}
	for _, resource := range summary.Resources {
		if c.version >= 27 || slices.Contains(requested, resource.Class) {
			resources[resource.Class] = map[string]any{"capacity": resource.Capacity, "used": resource.Used}
		}
	}
	view := map[string]any{"resources": resources}
	if c.version >= 17 {
		view["traits"] = append([]string{}, summary.Traits...)
	}
	if c.version >= 29 {
		view["parent_provider_uuid"] = nil
		if summary.Provider.ParentUUID != "" {
			view["parent_provider_uuid"] = summary.Provider.ParentUUID
		}
		view["root_provider_uuid"] = summary.Provider.RootUUID
	}
	return view
}
