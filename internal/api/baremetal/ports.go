package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

func (c call) routePorts() error {
	switch {
	case len(c.path) == 0:
		return c.choose(methods{
			"GET": call.listPorts, "POST": call.createPort, "PATCH": missingPortIdent, "DELETE": missingPortUUID,
		})
	case len(c.path) == 1 && c.path[0] == "detail":
		return c.choose(methods{"GET": call.listPorts})
	case len(c.path) == 1:
		return c.choose(methods{"GET": call.showPort, "PATCH": call.updatePort, "DELETE": call.deletePort})
	default:
		return abort(http.StatusNotFound)
	}
}

func missingPortIdent(call) error { return invalid("Missing mandatory parameter: port_ident") }

func missingPortUUID(call) error { return invalid("Missing mandatory parameter: port_uuid") }

func (c call) renderPort(port domain.Port) map[string]any {
	view := app.PortAttributes(port)
	delete(view, "id")
	view["links"] = c.links("ports", port.UUID)
	return view
}

func (c call) adaptPort(view map[string]any, fields []string) map[string]any {
	// Ironic empties a link to an OVN switch where it does not know the switch.
	link, _ := view["local_link_connection"].(map[string]any)
	if link["vtep-logical-switch"] != nil && !app.AllowsOVNSwitches(c.caller.Minor) {
		view["local_link_connection"] = map[string]any{}
	}
	for name := range view {
		if app.HidesPortField(c.caller.Minor, name) {
			delete(view, name)
		}
	}
	return pick(view, fields)
}

func (c call) showsPortFields(fields []string) error {
	return c.checkFields(fields, func(minor int, field string) bool {
		return field != "internal_info" && app.HidesPortField(minor, field)
	})
}

func (c call) listPorts() error { return c.portList(app.PortFilter{}, len(c.path) == 1) }

func (c call) listNodePorts() error {
	return c.portList(app.PortFilter{ParentNode: c.path[0]}, len(c.path) == 3)
}

// portList serves the lists of all ports and of those below a node or a group.
func (c call) portList(filter app.PortFilter, detailed bool) error {
	resource := "ports"
	if detailed {
		resource = "ports/detail"
	}
	declared := append([]string{
		"node", "node_uuid", "address", "portgroup", "shard", "description_contains", "conductor_groups",
	}, pageArguments...)
	if !detailed {
		declared = append(declared, "fields", "detail")
	}
	arguments := c.arguments(declared...)
	node, nodeUUID := arguments.uuidOrName("node"), arguments.uuid("node_uuid")
	filter.Address = arguments.address("address")
	page := arguments.page()
	var fields []string
	if !detailed {
		fields = arguments.list("fields")
	}
	if group := arguments.uuidOrName("portgroup"); group != nil {
		filter.Portgroup = *group
	}
	var detail *bool
	if !detailed {
		detail = arguments.boolean("detail")
	}
	filter.Shards = arguments.list("shard")
	filter.DescriptionContains = arguments.text("description_contains")
	filter.ConductorGroups = arguments.list("conductor_groups")
	if arguments.err != nil {
		return arguments.err
	}
	switch {
	case filter.ParentNode != "":
	case nodeUUID != nil:
		filter.Node = *nodeUUID
	case node != nil:
		filter.Node = *node
	}
	ports, err := c.service.Ports(c.caller, filter, page)
	if err != nil {
		return err
	}
	if err := c.showsPortFields(fields); err != nil {
		return err
	}
	if !detailed {
		if fields, err = c.returnFields(fields, detail, []string{"uuid", "address"}); err != nil {
			return err
		}
	}
	items, markers := make([]map[string]any, len(ports)), make([]string, len(ports))
	for i, port := range ports {
		view := c.renderPort(port)
		if err := checkKnown(view, fields); err != nil {
			return err
		}
		items[i], markers[i] = c.adaptPort(view, fields), port.UUID
	}
	return c.collection("ports", resource, items, markers, page, fields, flags(map[string]*bool{"detail": detail})...)
}

func (c call) createPort() error {
	body, err := c.object("port")
	if err != nil {
		return err
	}
	port, err := c.service.CreatePort(c.caller, body)
	if err != nil {
		return err
	}
	return c.created("ports", port.UUID, c.adaptPort(c.renderPort(port), nil))
}

func (c call) checkPortIdent() error {
	if ident := c.path[0]; !uuids.IsLike(ident) && !app.IsLogicalName(ident) {
		return invalid("Expected UUID or name for port_ident: %s", ident)
	}
	return nil
}

func (c call) showPort() error {
	if err := c.checkPortIdent(); err != nil {
		return err
	}
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	port, err := c.service.Port(c.caller, c.path[0])
	if err != nil {
		return err
	}
	if err := c.showsPortFields(fields); err != nil {
		return err
	}
	view := c.renderPort(port)
	if err := checkKnown(view, fields); err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.adaptPort(view, fields))
}

func (c call) updatePort() error {
	if err := c.checkPortIdent(); err != nil {
		return err
	}
	patch, err := c.document()
	if err != nil {
		return err
	}
	port, err := c.service.UpdatePort(c.caller, c.path[0], patch)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.adaptPort(c.renderPort(port), nil))
}

func (c call) deletePort() error {
	if !uuids.IsLike(c.path[0]) {
		return invalid("Expected UUID for port_uuid: %s", c.path[0])
	}
	return c.empty(http.StatusNoContent, c.service.DeletePort(c.caller, c.path[0]))
}
