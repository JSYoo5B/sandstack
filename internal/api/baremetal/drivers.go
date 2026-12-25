package baremetal

import (
	"net/http"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
)

// routeDrivers serves the one hardware type that SandStack enables.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/driver.py
func (c call) routeDrivers() error {
	switch {
	case len(c.path) == 0:
		return c.choose(methods{"GET": call.listDrivers})
	case len(c.path) == 1:
		return c.choose(methods{"GET": call.showDriver})
	case len(c.path) == 2 && c.path[1] == "properties":
		return c.choose(methods{"GET": func(c call) error {
			return c.answerDriver("driver:get_properties", map[string]string{})
		}})
	case len(c.path) == 3 && c.path[1] == "raid" && c.path[2] == "logical_disk_properties":
		return c.choose(methods{"GET": func(c call) error {
			if err := c.service.AuthorizeDrivers(
				c.caller, "driver:get_raid_logical_disk_properties"); err != nil {
				return err
			}
			if c.caller.Minor < 12 {
				return notAcceptable()
			}
			return c.answerDriver("driver:get_raid_logical_disk_properties", app.LogicalDiskProperties)
		}})
	case len(c.path) == 3 && c.path[1] == "vendor_passthru" && c.path[2] == "methods":
		return c.choose(methods{"GET": func(c call) error {
			return c.answerDriver("driver:vendor_passthru", map[string]string{})
		}})
	case len(c.path) <= 3 && c.path[1] == "vendor_passthru":
		return c.callDriverVendor()
	default:
		return abort(http.StatusNotFound)
	}
}

// answerDriver answers a request that Ironic sends to a conductor, which it
// chooses by the driver.
func (c call) answerDriver(action string, view map[string]string) error {
	if err := c.service.AuthorizeDrivers(c.caller, action); err != nil {
		return err
	}
	if c.path[0] != app.DriverName {
		return notFound("The driver '" + c.path[0] + "' is unknown.")
	}
	return c.reply(http.StatusOK, view)
}

func (c call) callDriverVendor() error {
	method := ""
	if len(c.path) == 3 {
		method = c.path[2]
	} else {
		arguments := c.givenArguments()
		arguments.require("method")
		if given := arguments.text("method"); given != nil {
			method = *given
		}
		if arguments.err != nil {
			return arguments.err
		}
	}
	return c.service.DriverVendorPassthru(c.caller, c.path[0], method)
}

func (c call) renderDriver(detailed bool) map[string]any {
	view := map[string]any{
		"name": app.DriverName, "hosts": []string{app.ConductorHost}, "links": c.links("drivers", app.DriverName),
	}
	if c.caller.Minor >= 14 {
		view["properties"] = c.links("drivers", app.DriverName+"/properties")
	}
	if c.caller.Minor < 30 {
		return view
	}
	view["type"] = "dynamic"
	if !detailed {
		return view
	}
	for _, kind := range app.InterfaceTypes {
		if c.caller.Minor < map[string]int{"storage": 33, "rescue": 38, "bios": 40, "firmware": 86}[kind] {
			continue
		}
		view["default_"+kind+"_interface"] = app.EnabledInterface(kind)
		view["enabled_"+kind+"_interfaces"] = []string{app.EnabledInterface(kind)}
	}
	return view
}

func (c call) listDrivers() error {
	arguments := c.arguments("type", "detail", "fields")
	kind, detail, fields := arguments.text("type"), arguments.boolean("detail"), arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	detailed := detail != nil && *detail
	if len(fields) > 0 && detailed {
		return invalid("Can not specify ?detail=True and fields in the same request.")
	}
	if err := c.service.AuthorizeDrivers(c.caller, "driver:get"); err != nil {
		return err
	}
	switch {
	case c.caller.Minor < 30 && (detail != nil || kind != nil), c.caller.Minor < 77 && fields != nil:
		return notAcceptable()
	case kind != nil && *kind != "classic" && *kind != "dynamic":
		return invalid(`"type" filter must be one of "classic" or "dynamic", if specified.`)
	}
	drivers := []map[string]any{}
	if kind == nil || *kind == "dynamic" {
		view := pick(c.renderDriver(detailed), fields)
		if err := checkKnown(view, fields); err != nil {
			return err
		}
		drivers = append(drivers, view)
	}
	return c.reply(http.StatusOK, map[string]any{"drivers": drivers})
}

func (c call) showDriver() error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	if err := c.service.AuthorizeDrivers(c.caller, "driver:get"); err != nil {
		return err
	}
	if c.caller.Minor < 77 && fields != nil {
		return notAcceptable()
	}
	if c.path[0] != app.DriverName {
		return app.UnknownDriver(c.path[0])
	}
	view := pick(c.renderDriver(true), fields)
	if err := checkKnown(view, fields); err != nil {
		return err
	}
	return c.reply(http.StatusOK, view)
}

// routeConductors serves the one conductor that SandStack pretends to run.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/conductor.py
func (c call) routeConductors() error {
	if len(c.path) > 1 {
		return abort(http.StatusNotFound)
	}
	return c.choose(methods{"GET": call.readConductors})
}

func (c call) readConductors() error {
	if c.caller.Minor < 49 {
		return notFound("The API is not supported for this version")
	}
	declared := []string{"fields"}
	if len(c.path) == 0 {
		declared = append([]string{"fields", "detail"}, pageArguments...)
	}
	arguments := c.arguments(declared...)
	marker := arguments.text("marker")
	delete(arguments.values, "marker")
	if marker != nil && *marker == "" {
		arguments.refuse(invalid("Missing host in marker"))
	}
	page, fields, detail := arguments.page(), arguments.list("fields"), arguments.boolean("detail")
	if arguments.err != nil {
		return arguments.err
	}
	if err := c.service.AuthorizeDrivers(c.caller, "conductor:get"); err != nil {
		return err
	}
	started := c.service.Started()
	view := map[string]any{
		"hostname": app.ConductorHost, "conductor_group": "", "drivers": []string{app.DriverName}, "alive": true,
		"created_at": started, "updated_at": started, "links": c.links("conductors", app.ConductorHost),
	}
	if len(c.path) == 1 {
		if c.path[0] != app.ConductorHost {
			return notFound("Conductor " + c.path[0] + " could not be found.")
		}
		if err := checkKnown(view, fields); err != nil {
			return err
		}
		return c.reply(http.StatusOK, pick(view, fields))
	}
	fields, err := c.returnFields(fields, detail, []string{"hostname", "conductor_group", "alive"})
	if err != nil {
		return err
	}
	if err := page.Check(
		[]string{"alive", "drivers"},
		[]string{"id", "hostname", "conductor_group", "created_at", "updated_at"}); err != nil {
		return err
	}
	if err := checkKnown(view, fields); err != nil {
		return err
	}
	if marker != nil && *marker != app.ConductorHost {
		return notFound("Conductor " + *marker + " could not be found.")
	}
	items := []map[string]any{pick(view, fields)}
	if marker != nil {
		items = items[:0]
	}
	return c.collection("conductors", "conductors", items, slices.Repeat([]string{app.ConductorHost}, len(items)),
		page, fields, flags(map[string]*bool{"detail": detail})...)
}
