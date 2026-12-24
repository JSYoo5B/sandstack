package baremetal

import (
	"net/http"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

func (c call) routeAllocations() error {
	const minimum = 52
	method := c.request.Method
	if c.caller.Minor < minimum && slices.Contains([]string{"GET", "HEAD"}, method) {
		return notFound("The API version does not allow allocations")
	}
	if c.caller.Minor < minimum && (method == http.MethodPost || method == http.MethodDelete) {
		return fault{status: http.StatusMethodNotAllowed, detail: "The API version does not allow allocations"}
	}
	if c.caller.Minor < 57 && method == http.MethodPatch {
		return fault{status: http.StatusMethodNotAllowed, detail: "The API version does not allow updating allocations"}
	}
	switch len(c.path) {
	case 0:
		return c.choose(methods{"GET": call.listAllocations, "POST": call.createAllocation})
	case 1:
		return c.choose(methods{"GET": call.showAllocation, "PATCH": call.updateAllocation, "DELETE": func(c call) error {
			return c.empty(http.StatusNoContent, c.service.DeleteAllocation(c.caller, c.path[0]))
		}})
	default:
		return abort(http.StatusNotFound)
	}
}

func (c call) renderAllocation(allocation domain.Allocation, fields []string) (map[string]any, error) {
	view := app.AllocationAttributes(allocation)
	delete(view, "id")
	view["links"] = c.links("allocations", allocation.UUID)
	if err := checkKnown(view, fields); err != nil {
		return nil, err
	}
	if c.caller.Minor < 60 {
		delete(view, "owner")
	}
	return pick(view, fields), nil
}

func hidesAllocationField(minor int, field string) bool { return field == "owner" && minor < 60 }

func (c call) listAllocations() error {
	arguments := c.arguments(append([]string{
		"node", "resource_class", "state", "fields", "owner",
	}, pageArguments...)...)
	filter := app.AllocationFilter{}
	if node := arguments.uuidOrName("node"); node != nil {
		filter.Node = *node
	}
	filter.ResourceClass, filter.State = arguments.text("resource_class"), arguments.text("state")
	page := arguments.page()
	fields := arguments.list("fields")
	filter.Owner = arguments.text("owner")
	if arguments.err != nil {
		return arguments.err
	}
	if err := c.checkFields(fields, hidesAllocationField); err != nil {
		return err
	}
	allocations, err := c.service.Allocations(c.caller, filter, page)
	if err != nil {
		return err
	}
	items, markers := make([]map[string]any, len(allocations)), make([]string, len(allocations))
	for i, allocation := range allocations {
		if items[i], err = c.renderAllocation(allocation, fields); err != nil {
			return err
		}
		markers[i] = allocation.UUID
	}
	return c.collection("allocations", "allocations", items, markers, page, fields)
}

func (c call) createAllocation() error {
	value, err := c.document()
	if err != nil {
		return err
	}
	body, ok := value.(map[string]any)
	if !ok {
		return invalid("Schema error: %s is not of type 'object'", app.Repr(value))
	}
	allocation, err := c.service.CreateAllocation(c.caller, body)
	if err != nil {
		return err
	}
	view, err := c.renderAllocation(allocation, nil)
	if err != nil {
		return err
	}
	return c.created("allocations", allocation.UUID, view)
}

func (c call) allocation(find func(app.Caller, string) (domain.Allocation, error)) error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	allocation, err := find(c.caller, c.path[0])
	if err != nil {
		return err
	}
	if err := c.checkFields(fields, hidesAllocationField); err != nil {
		return err
	}
	view, err := c.renderAllocation(allocation, fields)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, view)
}

func (c call) showAllocation() error { return c.allocation(c.service.Allocation) }

func (c call) showNodeAllocation() error { return c.allocation(c.service.NodeAllocation) }

func (c call) updateAllocation() error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	allocation, err := c.service.UpdateAllocation(c.caller, c.path[0], patch)
	if err != nil {
		return err
	}
	view, err := c.renderAllocation(allocation, nil)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, view)
}
