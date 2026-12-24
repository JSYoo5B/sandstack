package baremetal

import (
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
)

var (
	biosFields = []string{
		"allowable_values", "attribute_type", "created_at", "lower_bound", "links", "max_length", "min_length",
		"name", "node_uuid", "read_only", "reset_required", "unique", "updated_at", "value",
	}
	firmwareFields = []string{
		"created_at", "updated_at", "component", "initial_version", "current_version", "last_version_flashed",
		"vendor", "model", "serial_number",
	}
	// firmwareIdentity came with microversion 1.114.
	firmwareIdentity = []string{"model", "serial_number", "vendor"}
)

// listBIOS lists no settings, but refuses the queries that Ironic refuses.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/bios.py
func (c call) listBIOS() error {
	arguments := c.arguments("fields", "detail")
	fields, detail := arguments.list("fields"), arguments.boolean("detail")
	if arguments.err != nil {
		return arguments.err
	}
	if c.caller.Minor < 74 {
		for _, name := range []string{"detail", "fields"} {
			if _, given := arguments.values[name]; given {
				return invalid("Schema error: Additional properties are not allowed ('%s' was unexpected)", name)
			}
		}
	}
	if err := checkListed(fields, biosFields); err != nil {
		return err
	}
	if err := c.service.CheckNode(c.caller, c.path[0], "node:bios:get"); err != nil {
		return err
	}
	if fields != nil && detail != nil && *detail {
		return invalid("Can not specify ?detail=True and fields in the same request.")
	}
	return c.reply(http.StatusOK, map[string]any{"bios": []any{}})
}

// listFirmware lists no components. Ironic never turns "detail" into the
// boolean that its schema wants.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/firmware.py
func (c call) listFirmware() error {
	arguments := c.arguments("fields", "detail")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	if detail, given := arguments.values["detail"]; given {
		return invalid("Schema error: %s is not of type 'boolean'", app.Repr(detail))
	}
	if err := checkListed(fields, firmwareFields); err != nil {
		return err
	}
	if err := c.service.CheckNode(c.caller, c.path[0], "node:firmware:get"); err != nil {
		return err
	}
	var early []string
	for _, field := range firmwareIdentity {
		if c.caller.Minor < 114 && slices.Contains(fields, field) {
			early = append(early, field)
		}
	}
	if len(early) > 0 {
		return invalid("Fields %s are not allowed in this API version. They require at least API version 1.114.",
			strings.Join(early, ", "))
	}
	return c.reply(http.StatusOK, map[string]any{"firmware": []any{}})
}

func checkListed(fields, allowed []string) error {
	for _, field := range fields {
		if !slices.Contains(allowed, field) {
			return invalid("Schema error: %s is not one of %s", app.Repr(field), app.Repr(allowed))
		}
	}
	return nil
}
