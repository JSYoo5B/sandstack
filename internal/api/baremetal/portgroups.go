package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// routePortgroups serves /portgroups, and the same below a node, where only
// the lists are allowed.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/portgroup.py
func (c call) routePortgroups(node string) error {
	supported := func(operate operation) operation {
		return func(c call) error {
			if c.caller.Minor < 23 {
				return notFound("The API is not supported for this version")
			}
			return operate(c)
		}
	}
	list := func(detailed bool) operation {
		return supported(func(c call) error { return c.listPortgroups(node, detailed) })
	}
	if len(c.path) == 0 {
		missing := func(call) error { return invalid("Missing mandatory parameter: portgroup_ident") }
		return c.choose(methods{
			"GET": list(false), "PATCH": missing, "DELETE": missing,
			"POST": supported(func(c call) error { return c.createPortgroup(node != "") }),
		})
	}
	ident := c.path[0]
	if ident == "detail" && len(c.path) == 1 {
		return c.choose(methods{"GET": list(true)})
	}
	if !uuids.IsLike(ident) && !app.IsLogicalName(ident) {
		return abort(http.StatusBadRequest, "Expected UUID or name for portgroup: "+ident)
	}
	if len(c.path) == 1 {
		return c.choose(methods{
			"GET":   supported(func(c call) error { return c.showPortgroup(node != "") }),
			"PATCH": supported(func(c call) error { return c.updatePortgroup(node != "") }),
			"DELETE": supported(func(c call) error {
				return c.empty(http.StatusNoContent, c.service.DeletePortgroup(c.caller, ident, node != ""))
			}),
		})
	}
	if c.path[1] != "ports" || c.caller.Minor < 24 || len(c.path) > 3 {
		return abort(http.StatusNotFound)
	}
	ports := func(c call) error {
		return c.portList(app.PortFilter{ParentNode: node, ParentPortgroup: ident}, len(c.path) == 3)
	}
	switch {
	case len(c.path) == 2:
		return c.choose(methods{
			"GET": ports, "POST": malformed, "PATCH": missingPortIdent, "DELETE": missingPortUUID,
		})
	case c.path[2] == "detail":
		return c.choose(methods{"GET": ports})
	default:
		return c.choose(methods{"GET": malformed, "PATCH": malformed, "DELETE": malformed})
	}
}

func (c call) renderPortgroup(group domain.Portgroup) map[string]any {
	view := app.PortgroupAttributes(group)
	delete(view, "id")
	view["links"] = c.links("portgroups", group.UUID)
	view["ports"] = c.links("portgroups", group.UUID+"/ports")
	return view
}

func (c call) adaptPortgroup(view map[string]any, fields []string) map[string]any {
	for name := range view {
		if app.HidesPortgroupField(c.caller.Minor, name) {
			delete(view, name)
		}
	}
	return pick(view, fields)
}

func (c call) listPortgroups(parent string, detailed bool) error {
	declared := append([]string{"node", "address", "shard", "conductor_groups"}, pageArguments...)
	if !detailed {
		declared = append(declared, "fields", "detail")
	}
	arguments := c.arguments(declared...)
	filter := app.PortgroupFilter{ParentNode: parent}
	if address := arguments.text("address"); address != nil && *address != "" {
		filter.Address = address
	}
	page := arguments.pageByName()
	filter.Node = arguments.listedNode()
	resource := "portgroups/detail"
	var fields []string
	var detail *bool
	if !detailed {
		resource = "portgroups"
		fields, detail = arguments.list("fields"), arguments.boolean("detail")
	}
	filter.Shards = arguments.list("shard")
	filter.ConductorGroups = arguments.list("conductor_groups")
	if arguments.err != nil {
		return arguments.err
	}
	groups, err := c.service.Portgroups(c.caller, filter, page)
	if err != nil {
		return err
	}
	if err := c.checkFields(fields, app.RefusesPortgroupField); err != nil {
		return err
	}
	if !detailed {
		if fields, err = c.returnFields(fields, detail, []string{"uuid", "address", "name"}); err != nil {
			return err
		}
	}
	items, markers := make([]map[string]any, len(groups)), make([]string, len(groups))
	for i, group := range groups {
		view := c.renderPortgroup(group)
		if err := checkKnown(view, fields); err != nil {
			return err
		}
		// Unlike the view of one group, a list keeps the fields that are newer
		// than the microversion.
		items[i], markers[i] = pick(view, fields), group.UUID
	}
	return c.collection("portgroups", resource, items, markers, page, fields,
		flags(map[string]*bool{"detail": detail})...)
}

func (c call) createPortgroup(nested bool) error {
	body, err := c.object("portgroup")
	if err != nil {
		return err
	}
	group, err := c.service.CreatePortgroup(c.caller, body, nested)
	if err != nil {
		return err
	}
	return c.created("portgroups", group.UUID, c.adaptPortgroup(c.renderPortgroup(group), nil))
}

func (c call) showPortgroup(nested bool) error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	group, err := c.service.Portgroup(c.caller, c.path[0], nested)
	if err != nil {
		return err
	}
	if err := c.checkFields(fields, app.RefusesPortgroupField); err != nil {
		return err
	}
	view := c.renderPortgroup(group)
	if err := checkKnown(view, fields); err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.adaptPortgroup(view, fields))
}

func (c call) updatePortgroup(nested bool) error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	group, err := c.service.UpdatePortgroup(c.caller, c.path[0], patch, nested)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.adaptPortgroup(c.renderPortgroup(group), nil))
}
