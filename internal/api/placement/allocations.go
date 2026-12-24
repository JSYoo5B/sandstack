package placement

import (
	"errors"
	"net/http"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

func (c *call) latestAllocation(allocations []domain.Allocation) time.Time {
	times := make([]time.Time, len(allocations))
	for i, allocation := range allocations {
		times[i] = allocation.CreatedAt
	}
	return c.latest(times)
}

func consumerType(consumer domain.Consumer) string {
	if consumer.Type == "" {
		return app.UnknownConsumerType
	}
	return consumer.Type
}

func listConsumerAllocations(c *call) error {
	allocations := c.service.ConsumerAllocations(c.path("consumer_uuid"))
	type held struct {
		Generation int            `json:"generation"`
		Resources  map[string]int `json:"resources"`
	}
	byProvider := map[string]held{}
	for _, allocation := range allocations {
		entry, ok := byProvider[allocation.ProviderUUID]
		if !ok {
			entry = held{Generation: allocation.ProviderGeneration, Resources: map[string]int{}}
			byProvider[allocation.ProviderUUID] = entry
		}
		entry.Resources[allocation.ResourceClass] = allocation.Used
	}
	view := map[string]any{"allocations": byProvider}
	if len(allocations) > 0 && c.version >= 12 {
		consumer := allocations[0].Consumer
		view["project_id"], view["user_id"] = consumer.ProjectID, consumer.UserID
		if c.version >= 28 {
			view["consumer_generation"] = consumer.Generation
		}
		if c.version >= 38 {
			view["consumer_type"] = consumerType(consumer)
		}
	}
	c.modified(c.latestAllocation(allocations))
	return c.write(http.StatusOK, view)
}

func listProviderAllocations(c *call) error {
	uuid := c.path("uuid")
	provider, allocations, err := c.service.ProviderAllocations(uuid)
	if err != nil {
		return notFound("Resource provider '%s' not found: %s", uuid, err)
	}
	type held struct {
		Resources  map[string]int `json:"resources"`
		Generation *int           `json:"consumer_generation,omitempty"`
	}
	byConsumer := map[string]held{}
	for _, allocation := range allocations {
		entry, ok := byConsumer[allocation.Consumer.UUID]
		if !ok {
			entry = held{Resources: map[string]int{}}
			if c.version >= 28 {
				entry.Generation = &allocation.Consumer.Generation
			}
			byConsumer[allocation.Consumer.UUID] = entry
		}
		entry.Resources[allocation.ResourceClass] = allocation.Used
	}
	c.modified(c.latestAllocation(allocations))
	return c.write(http.StatusOK, map[string]any{
		"allocations": byConsumer, "resource_provider_generation": provider.Generation,
	})
}

func (c *call) generationRule() app.GenerationRule { return c.version >= 28 }

// consumerFrom reads what one consumer is to hold.
func consumerFrom(uuid string, document *object) app.ConsumerAllocations {
	request := app.ConsumerAllocations{
		ConsumerUUID: uuid, ProjectID: document.text("project_id"), UserID: document.text("user_id"),
		Type: document.text("consumer_type"), Generation: document.optionalInteger("consumer_generation"),
	}
	providers := document.object("allocations")
	if list, ok := document.values["allocations"].([]any); ok {
		// Before microversion 1.12 the allocations are a list. The last entry
		// of a provider counts.
		providers = newObject()
		for _, item := range list {
			if entry, ok := item.(*object); ok {
				providers.set(entry.object("resource_provider").text("uuid"), entry)
			}
		}
	}
	for _, provider := range providers.keys {
		resources := providers.object(provider).object("resources")
		wanted := app.ProviderResources{ProviderUUID: provider}
		for _, class := range resources.keys {
			wanted.Resources = append(wanted.Resources,
				app.ResourceAmount{Class: class, Amount: integer(resources.values[class])})
		}
		request.Providers = append(request.Providers, wanted)
	}
	return request
}

func consumersFrom(document *object) []app.ConsumerAllocations {
	requests := make([]app.ConsumerAllocations, len(document.keys))
	for i, uuid := range document.keys {
		requests[i] = consumerFrom(uuid, document.object(uuid))
	}
	return requests
}

func setAllocations(c *call) error {
	uuid := c.path("consumer_uuid")
	if !uuids.IsLike(uuid) {
		return badRequest("Malformed consumer_uuid: %s", uuid)
	}
	uuid = canonicalUUID(uuid)
	document, err := c.objectBody(setAllocationsSchema(c.version))
	if err != nil {
		return err
	}
	err = c.service.ReplaceAllocations(
		[]app.ConsumerAllocations{consumerFrom(uuid, document)}, c.generationRule())
	if errors.Is(err, app.ErrNotFound) {
		return badRequest("Unable to allocate inventory for consumer %s: %s", uuid, err)
	}
	if err != nil {
		return allocationError(err)
	}
	return c.empty(http.StatusNoContent)
}

func manageAllocations(c *call) error {
	document, err := c.objectBody(manageAllocationsSchema(c.version))
	if err != nil {
		return err
	}
	err = c.service.ReplaceAllocations(consumersFrom(document), c.generationRule())
	if errors.Is(err, app.ErrNotFound) {
		return badRequest("Unable to allocate inventory %s", err)
	}
	if err != nil {
		return allocationError(err)
	}
	return c.empty(http.StatusNoContent)
}

func allocationError(err error) error {
	switch {
	case errors.Is(err, app.ErrUnknownProvider):
		return badRequest("%s", err)
	case errors.Is(err, app.ErrConsumerGeneration):
		return conflict("%s", err).coded(codeConcurrentUpdate)
	case errors.Is(err, app.ErrInvalidInventory):
		return conflict("Unable to allocate inventory: %s", err)
	}
	return err
}

func deleteAllocations(c *call) error {
	if err := c.service.DeleteAllocations(c.path("consumer_uuid")); err != nil {
		return notFound("%s", err)
	}
	return c.empty(http.StatusNoContent)
}

func reshape(c *call) error {
	document, err := c.objectBody(reshapeSchema(c.version))
	if err != nil {
		return err
	}
	members := document.object("inventories")
	inventories := make([]app.ProviderInventories, len(members.keys))
	for i, uuid := range members.keys {
		entry := members.object(uuid)
		inventories[i] = app.ProviderInventories{
			ProviderUUID: uuid, Generation: integer(entry.values["resource_provider_generation"]),
			Inventories: inventoriesFrom(entry),
		}
	}
	err = c.service.Reshape(inventories, consumersFrom(document.object("allocations")))
	switch {
	case errors.Is(err, app.ErrReshapedProviderNotFound):
		return badRequest("%s", err).coded(codeProviderNotFound)
	case errors.Is(err, app.ErrProviderGeneration):
		return conflict("%s", err).coded(codeConcurrentUpdate)
	case errors.Is(err, app.ErrNotFound):
		return badRequest("malformed reshaper data: %s", err)
	case errors.Is(err, app.ErrInventoryInUse):
		return conflict("update conflict: %s", err).coded(codeInventoryInUse)
	case err != nil:
		return allocationError(err)
	}
	return c.empty(http.StatusNoContent)
}

func resourceMap(resources []app.ResourceAmount) map[string]int {
	amounts := make(map[string]int, len(resources))
	for _, resource := range resources {
		amounts[resource.Class] = resource.Amount
	}
	return amounts
}

func showProviderUsages(c *call) error {
	provider, usages, err := c.service.ProviderUsages(c.path("uuid"))
	if err != nil {
		return notFound("%s: %s", err, err)
	}
	c.modified(c.now())
	return c.write(http.StatusOK, map[string]any{
		"resource_provider_generation": provider.Generation, "usages": resourceMap(usages),
	})
}

// showTotalUsages checks the policy before the query, and against the project
// that the query names.
func showTotalUsages(c *call) error {
	project, named := c.query.last("project_id")
	target := &project
	if !named {
		target = nil
	}
	if err := c.authorize(app.ActionTotalUsages, target); err != nil {
		return err
	}
	if err := c.query.check(usagesQuery(c.version)); err != nil {
		return err
	}
	filter := app.UsageFilter{ProjectID: project}
	filter.UserID, _ = c.query.last("user_id")
	if c.version < 38 {
		filter.ConsumerType = app.AllConsumerTypes
	} else {
		filter.ConsumerType, _ = c.query.last("consumer_type")
	}
	usages := c.service.Usages(filter)
	view := map[string]any{}
	for _, usage := range usages {
		if c.version < 38 {
			view = map[string]any{}
			for class, amount := range resourceMap(usage.Resources) {
				view[class] = amount
			}
			break
		}
		group := resourceMap(usage.Resources)
		group["consumer_count"] = usage.ConsumerCount
		view[usage.ConsumerType] = group
	}
	c.modified(c.now())
	return c.write(http.StatusOK, map[string]any{"usages": view})
}
