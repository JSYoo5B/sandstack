package placement

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func (c *call) capacityRule() app.CapacityRule { return c.version >= 26 }

// inventoryFrom fills in the defaults of a request.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/inventory.py#L43-L81
func inventoryFrom(class string, document *object) domain.Inventory {
	inventory := domain.Inventory{
		ResourceClass: class, MinUnit: 1, MaxUnit: domain.MaxInt, StepSize: 1, AllocationRatio: 1,
	}
	for name, field := range map[string]*int{
		"total": &inventory.Total, "reserved": &inventory.Reserved, "min_unit": &inventory.MinUnit,
		"max_unit": &inventory.MaxUnit, "step_size": &inventory.StepSize,
	} {
		if value := document.optionalInteger(name); value != nil {
			*field = *value
		}
	}
	if ratio, ok := document.values["allocation_ratio"].(json.Number); ok {
		inventory.AllocationRatio, _ = ratio.Float64()
	}
	return inventory
}

func inventoriesFrom(document *object) []domain.Inventory {
	members := document.object("inventories")
	inventories := make([]domain.Inventory, len(members.keys))
	for i, class := range members.keys {
		inventories[i] = inventoryFrom(class, members.object(class))
	}
	return inventories
}

func inventoryView(inventory domain.Inventory) map[string]any {
	return map[string]any{
		"total": inventory.Total, "reserved": inventory.Reserved, "min_unit": inventory.MinUnit,
		"max_unit": inventory.MaxUnit, "step_size": inventory.StepSize,
		"allocation_ratio": json.RawMessage(pythontext.FloatRepr(inventory.AllocationRatio)),
	}
}

func (c *call) writeInventory(status int, provider domain.ResourceProvider, inventory domain.Inventory) error {
	view := inventoryView(inventory)
	if provider.Generation != 0 {
		view["resource_provider_generation"] = provider.Generation
	}
	at := inventory.ModifiedAt()
	if at.IsZero() {
		at = c.now()
	}
	c.modified(at)
	return c.write(status, view)
}

func (c *call) writeInventories(
	provider domain.ResourceProvider, inventories []domain.Inventory,
) error {
	views, last := map[string]any{}, time.Time{}
	for _, inventory := range inventories {
		views[inventory.ResourceClass] = inventoryView(inventory)
		at := inventory.ModifiedAt()
		if at.IsZero() {
			at = c.now()
		}
		if at.After(last) {
			last = at
		}
	}
	c.modified(last)
	return c.write(http.StatusOK, map[string]any{
		"resource_provider_generation": provider.Generation, "inventories": views,
	})
}

func listInventories(c *call) error {
	provider, inventories, err := c.service.Inventories(c.path("uuid"))
	if err != nil {
		return notFound("%s : %s", err, err)
	}
	return c.writeInventories(provider, inventories)
}

func showInventory(c *call) error {
	uuid, class := c.path("uuid"), c.path("resource_class")
	provider, inventories, err := c.service.Inventories(uuid)
	if err != nil {
		return notFound("%s : %s", err, err)
	}
	index := slices.IndexFunc(inventories, func(inventory domain.Inventory) bool {
		return inventory.ResourceClass == class
	})
	if index < 0 {
		return notFound("No inventory of class %s for %s", class, uuid)
	}
	return c.writeInventory(http.StatusOK, provider, inventories[index])
}

func createInventory(c *call) error {
	uuid := c.path("uuid")
	if _, err := c.service.Provider(uuid); err != nil {
		return err
	}
	document, err := c.objectBody(createInventorySchema)
	if err != nil {
		return err
	}
	inventory := inventoryFrom(document.text("resource_class"), document)
	provider, err := c.service.AddInventory(uuid, inventory, c.capacityRule())
	switch {
	case errors.Is(err, app.ErrInventoryExists):
		return conflict("Update conflict: %s", err).coded(codeConcurrentUpdate)
	case errors.Is(err, app.ErrInvalidCapacity), errors.Is(err, app.ErrNotFound):
		return badRequest("Unable to create inventory for resource provider %s: %s", uuid, err)
	case err != nil:
		return err
	}
	c.located("/resource_providers/" + uuid + "/inventories/" + inventory.ResourceClass)
	return c.writeInventory(http.StatusCreated, provider, inventory)
}

func (c *call) checkGeneration(uuid string, document *object) (int, error) {
	provider, err := c.service.Provider(uuid)
	if err != nil {
		return 0, err
	}
	given := integer(document.values["resource_provider_generation"])
	if given != provider.Generation {
		return 0, conflict("resource provider generation conflict").coded(codeConcurrentUpdate)
	}
	return given, nil
}

func setInventories(c *call) error {
	uuid := c.path("uuid")
	if _, err := c.service.Provider(uuid); err != nil {
		return err
	}
	document, err := c.objectBody(setInventoriesSchema)
	if err != nil {
		return err
	}
	generation, err := c.checkGeneration(uuid, document)
	if err != nil {
		return err
	}
	inventories := inventoriesFrom(document)
	provider, err := c.service.SetInventories(uuid, generation, inventories, c.capacityRule())
	switch {
	case errors.Is(err, app.ErrResourceClassNotFound):
		return badRequest("Unknown resource class in inventory for resource provider %s: %s", uuid, err)
	case errors.Is(err, app.ErrInventoryInUse):
		return conflict("update conflict: %s", err).coded(codeInventoryInUse)
	case errors.Is(err, app.ErrInvalidCapacity):
		return badRequest("Unable to update inventory for resource provider %s: %s", uuid, err)
	case errors.Is(err, app.ErrProviderGeneration):
		return conflict("update conflict: %s", err).coded(codeConcurrentUpdate)
	case err != nil:
		return err
	}
	return c.writeInventories(provider, inventories)
}

func updateInventory(c *call) error {
	uuid, class := c.path("uuid"), c.path("resource_class")
	if _, err := c.service.Provider(uuid); err != nil {
		return err
	}
	document, err := c.objectBody(updateInventorySchema)
	if err != nil {
		return err
	}
	generation, err := c.checkGeneration(uuid, document)
	if err != nil {
		return err
	}
	inventory := inventoryFrom(class, document)
	provider, err := c.service.UpdateInventory(uuid, generation, inventory, c.capacityRule())
	switch {
	case errors.Is(err, app.ErrInventoryNotFound):
		return badRequest("No inventory record with resource class for resource provider %s: %s", uuid, err)
	case errors.Is(err, app.ErrInvalidCapacity):
		return badRequest("Unable to update inventory for resource provider %s: %s", uuid, err)
	case errors.Is(err, app.ErrProviderGeneration):
		return conflict("update conflict: %s", err).coded(codeConcurrentUpdate)
	case err != nil:
		return err
	}
	return c.writeInventory(http.StatusOK, provider, inventory)
}

func deleteInventories(c *call) error {
	err := c.service.DeleteInventories(c.path("uuid"))
	if errors.Is(err, app.ErrInventoryInUse) {
		return conflict("%s", err).coded(codeInventoryInUse)
	}
	if err != nil {
		return err
	}
	return c.empty(http.StatusNoContent)
}

func deleteInventory(c *call) error {
	uuid, class := c.path("uuid"), c.path("resource_class")
	if _, err := c.service.Provider(uuid); err != nil {
		return err
	}
	err := c.service.DeleteInventory(uuid, class)
	switch {
	case errors.Is(err, app.ErrInventoryInUse):
		return conflict("Unable to delete inventory of class %s: %s", class, err).coded(codeConcurrentUpdate)
	case errors.Is(err, app.ErrNotFound):
		return notFound("No inventory of class %s found for delete: %s", class, err)
	case err != nil:
		return err
	}
	return c.empty(http.StatusNoContent)
}
