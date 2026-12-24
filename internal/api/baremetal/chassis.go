package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// routeChassis follows Ironic's ChassisController, which also lists the nodes
// of a chassis.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/chassis.py
func (c call) routeChassis() error {
	if len(c.path) == 0 {
		missing := func(call) error { return invalid("Missing mandatory parameter: chassis_uuid") }
		return c.choose(methods{
			"GET":  func(c call) error { return c.listChassis(false) },
			"POST": call.createChassis, "PATCH": missing, "DELETE": missing,
		})
	}
	uuid := c.path[0]
	missingNode := func(call) error { return invalid("Missing mandatory parameter: node_ident") }
	switch {
	case uuid == "detail" && len(c.path) == 1:
		return c.choose(methods{"GET": func(c call) error { return c.listChassis(true) }})
	case uuid == "nodes" && len(c.path) == 1:
		return c.choose(methods{
			"GET":  func(call) error { return invalid("Chassis id not specified.") },
			"POST": malformed, "PATCH": missingNode, "DELETE": missingNode,
		})
	case len(c.path) == 1:
		return c.choose(methods{
			"PATCH": call.updateChassis,
			"GET":   func(c call) error { return c.withChassisUUID(call.showChassis) },
			"DELETE": func(c call) error {
				return c.withChassisUUID(func(c call) error {
					return c.empty(http.StatusNoContent, c.service.DeleteChassis(c.caller, uuid))
				})
			},
		})
	case c.path[1] != "nodes" || len(c.path) > 3:
		return abort(http.StatusNotFound)
	}
	c.chassis = uuid
	nodes := func(resource string) operation {
		return func(c call) error {
			return c.withChassisUUID(func(c call) error { return c.nodeList(resource) })
		}
	}
	switch {
	case len(c.path) == 2:
		return c.choose(methods{
			"GET": nodes("nodes"), "POST": malformed, "PATCH": missingNode, "DELETE": missingNode,
		})
	case c.path[2] == "detail":
		return c.choose(methods{"GET": nodes("nodes/detail")})
	default:
		return c.choose(methods{"GET": malformed, "PATCH": malformed, "DELETE": malformed})
	}
}

func (c call) withChassisUUID(operate operation) error {
	if !uuids.IsLike(c.path[0]) {
		return invalid("Expected UUID for chassis_uuid: %s", c.path[0])
	}
	return operate(c)
}

func (c call) renderChassis(chassis domain.Chassis) map[string]any {
	view := app.ChassisAttributes(chassis)
	delete(view, "id")
	view["links"] = c.links("chassis", chassis.UUID)
	view["nodes"] = c.links("chassis", chassis.UUID+"/nodes")
	return view
}

func showsEveryField(int, string) bool { return false }

func (c call) listChassis(detailed bool) error {
	declared := pageArguments
	if !detailed {
		declared = append([]string{"fields", "detail"}, pageArguments...)
	}
	arguments := c.arguments(declared...)
	page := arguments.page()
	resource := "chassis/detail"
	var fields []string
	var detail *bool
	if !detailed {
		resource = "chassis"
		fields, detail = arguments.list("fields"), arguments.boolean("detail")
	}
	if arguments.err != nil {
		return arguments.err
	}
	listed, err := c.service.AllChassis(c.caller, page)
	if err != nil {
		return err
	}
	if err := c.checkFields(fields, showsEveryField); err != nil {
		return err
	}
	if !detailed {
		if fields, err = c.returnFields(fields, detail, []string{"uuid", "description"}); err != nil {
			return err
		}
	}
	items, markers := make([]map[string]any, len(listed)), make([]string, len(listed))
	for i, chassis := range listed {
		view := c.renderChassis(chassis)
		if err := checkKnown(view, fields); err != nil {
			return err
		}
		items[i], markers[i] = pick(view, fields), chassis.UUID
	}
	return c.collection("chassis", resource, items, markers, page, fields,
		flags(map[string]*bool{"detail": detail})...)
}

func (c call) createChassis() error {
	body, err := c.object("chassis")
	if err != nil {
		return err
	}
	chassis, err := c.service.CreateChassis(c.caller, body)
	if err != nil {
		return err
	}
	return c.created("chassis", chassis.UUID, c.renderChassis(chassis))
}

func (c call) showChassis() error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	chassis, err := c.service.Chassis(c.caller, c.path[0])
	if err != nil {
		return err
	}
	if err := c.checkFields(fields, showsEveryField); err != nil {
		return err
	}
	view := c.renderChassis(chassis)
	if err := checkKnown(view, fields); err != nil {
		return err
	}
	return c.reply(http.StatusOK, pick(view, fields))
}

func (c call) updateChassis() error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	chassis, err := c.service.UpdateChassis(c.caller, c.path[0], patch)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderChassis(chassis))
}

func (c call) routeShards() error {
	return c.choose(methods{"GET": func(c call) error {
		if c.caller.Minor < 82 {
			return notFound("The API version does not allow shards")
		}
		if len(c.path) > 0 {
			return abort(http.StatusNotFound)
		}
		shards, err := c.service.Shards(c.caller)
		if err != nil {
			return err
		}
		return c.reply(http.StatusOK, map[string]any{"shards": shards})
	}})
}
