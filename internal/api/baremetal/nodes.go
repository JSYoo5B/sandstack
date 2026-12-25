package baremetal

import (
	"cmp"
	"maps"
	"net/http"
	"net/url"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var (
	defaultNodeFields = []string{
		"instance_uuid", "maintenance", "power_state", "provision_state", "uuid", "name",
	}
	// nodeCollections are subresources that cannot be a node name in a path.
	nodeCollections = []string{
		"ports", "portgroups", "vifs", "volume", "traits", "bios", "allocation", "history", "inventory",
		"children", "firmware", "vmedia",
	}
	nodeFilters = append([]string{
		"chassis_uuid", "instance_uuid", "associated", "maintenance", "retired", "provision_state", "driver",
		"resource_class", "fault", "conductor_group", "conductor", "owner", "description_contains", "lessee",
		"project", "shard", "sharded", "include_children", "parent_node", "instance_name",
	}, pageArguments...)
	nodeVersions = map[string]int{
		"vifs": 28, "bios": 40, "allocation": 52, "inventory": 81, "firmware": 86, "traits": 37,
		"portgroups": 24, "history": 78, "children": 83, "vmedia": 89,
	}
)

// routeNodes follows Ironic's NodesController and its lookup of subresources.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (c call) routeNodes() error {
	if len(c.path) == 0 {
		return c.choose(methods{
			"GET": call.listNodes, "POST": call.createNode, "PATCH": missingNodeIdent, "DELETE": missingNodeIdent,
		})
	}
	switch c.path[0] {
	case "detail":
		if len(c.path) == 1 {
			return c.choose(methods{"GET": call.listNodeDetails})
		}
	case "validate":
		if len(c.path) == 1 {
			return c.choose(methods{"GET": call.validateNode})
		}
	}
	if path := nestedNodePath(c.request.Method, c.path); path != nil && !c.namesNestedTrait() {
		c.path = path
		return c.routeNestedNode()
	}
	ident := c.path[0]
	if slices.Contains(nodeCollections, ident) {
		return abort(http.StatusNotFound)
	}
	if !uuids.IsLike(ident) && !app.IsLogicalName(ident) {
		if len(c.path) == 1 {
			return invalid("Expected UUID or name for node_ident: %s", ident)
		}
		return abort(http.StatusBadRequest, "Expected UUID or name for node: "+ident)
	}
	if len(c.path) == 1 {
		return c.choose(methods{"GET": call.showNode, "PATCH": call.updateNode, "DELETE": call.deleteNode})
	}
	child, rest := c.path[1], c.path[2:]
	if child == "traits" && c.caller.Minor < nodeVersions[child] {
		// Ironic takes the name of this subresource for a list of fields then.
		return c.choose(methods{
			"GET":    func(c call) error { return cmp.Or(c.service.CheckNode(c.caller, ident, "node:get"), notAcceptable()) },
			"DELETE": func(call) error { return abort(http.StatusNotFound) },
		})
	}
	if c.caller.Minor < nodeVersions[child] {
		return abort(http.StatusNotFound)
	}
	return c.routeNodeChild(child, rest)
}

// nestedNodePath puts the node in front of a controller that Ironic nests in the
// one of all nodes. Pecan finds the name of such a controller at any place of
// the path and hands it the other parts as arguments. The node is empty when
// the path has none, and the result is nil without such a controller.
//
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/rest.py#L203-L305
func nestedNodePath(method string, path []string) []string {
	at := slices.IndexFunc(path, func(part string) bool {
		return slices.Contains([]string{"states", "vendor_passthru", "management", "maintenance"}, part)
	})
	if at < 0 {
		return nil
	}
	operation, arguments := []string{path[at]}, slices.Concat(path[:at], path[at+1:])
	take := func(i int) {
		operation = append(operation, arguments[i])
		arguments = slices.Delete(arguments, i, i+1)
	}
	switch path[at] {
	case "states":
		if console := slices.Index(arguments[at:], "console"); console >= 0 {
			take(at + console)
		} else if method == http.MethodPut && len(arguments) > at {
			take(at)
		}
	case "management":
		if len(arguments) > at {
			take(at)
		}
		last := len(arguments) - 1
		if operation[len(operation)-1] == "boot_device" && method == http.MethodGet &&
			last >= at && arguments[last] == "supported" {
			take(last)
		}
	}
	if len(arguments) == 0 {
		return append([]string{""}, operation...)
	}
	return slices.Concat(arguments[:1], operation, arguments[1:])
}

// namesNestedTrait reports a request for a trait with the name of a nested
// controller that takes no PUT at that place. Pecan then goes on to the traits.
//
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/routing.py#L107-L183
func (c call) namesNestedTrait() bool {
	return c.request.Method == http.MethodPut && len(c.path) == 3 && c.path[1] == "traits" &&
		(c.path[2] == "states" || c.path[2] == "management") && c.caller.Minor >= nodeVersions["traits"]
}

func (c call) routeNestedNode() error {
	ident, child := c.path[0], c.path[1]
	switch {
	case ident == "" && child == "vendor_passthru":
		return missingNodeIdent(c)
	case ident != "" && !uuids.IsLike(ident) && !app.IsLogicalName(ident):
		return invalid("Expected UUID or name for node_ident: %s", ident)
	}
	return c.routeNodeChild(child, c.path[2:])
}

func missingNodeIdent(call) error { return invalid("Missing mandatory parameter: node_ident") }

func (c call) routeNodeChild(child string, rest []string) error {
	named := len(rest) == 1
	switch {
	case child == "validate" && len(rest) == 0:
		return c.choose(methods{"GET": call.validateNode})
	case child == "states":
		return c.routeStates(rest)
	case child == "management":
		return c.routeManagement(rest)
	case child == "maintenance" && len(rest) == 0:
		return c.choose(methods{"PUT": call.setMaintenance, "DELETE": call.setMaintenance})
	case child == "maintenance" && named && c.request.Method == http.MethodPut:
		return c.setMaintenance()
	case child == "vendor_passthru" && named && rest[0] == "methods":
		return c.choose(methods{"GET": func(c call) error {
			return c.answerNode("node:vendor_passthru", map[string]any{})
		}})
	case child == "vendor_passthru" && len(rest) <= 1:
		return c.callVendor(rest)
	case child == "ports" && len(rest) == 0:
		return c.choose(methods{
			"GET": call.listNodePorts, "POST": malformed, "PATCH": missingPortIdent, "DELETE": missingPortUUID,
		})
	case child == "ports" && named && rest[0] == "detail":
		return c.choose(methods{"GET": call.listNodePorts})
	case child == "ports" && named:
		return c.choose(methods{"GET": malformed, "PATCH": malformed, "DELETE": malformed})
	case child == "traits" && len(rest) == 0:
		return c.choose(methods{"GET": call.listTraits, "PUT": call.putTraits, "DELETE": call.removeTrait})
	case child == "traits" && named:
		return c.choose(methods{"PUT": call.putTraits, "DELETE": call.removeTrait})
	case child == "vifs" && len(rest) == 0:
		return c.choose(methods{
			"GET":    func(c call) error { return c.answerNode("node:vif:list", map[string]any{"vifs": []any{}}) },
			"POST":   call.attachVIF,
			"DELETE": func(call) error { return invalid("Missing mandatory parameter: vif_id") },
		})
	case child == "vifs" && named:
		return c.choose(methods{"DELETE": call.detachVIF})
	case child == "allocation" && len(rest) == 0:
		return c.choose(methods{"GET": call.showNodeAllocation, "DELETE": func(c call) error {
			return c.empty(http.StatusNoContent, c.service.DeleteNodeAllocation(c.caller, c.path[0]))
		}})
	case child == "inventory" && len(rest) == 0:
		return c.choose(methods{"GET": func(c call) error { return c.service.Inventory(c.caller, c.path[0]) }})
	case child == "allocation" && named:
		return c.choose(methods{"DELETE": func(call) error { return abort(http.StatusNotFound) }})
	case child == "firmware" && len(rest) == 0:
		return c.choose(methods{"GET": call.listFirmware})
	case child == "bios" && len(rest) == 0:
		return c.choose(methods{"GET": call.listBIOS})
	case child == "bios" && named:
		return c.choose(methods{"GET": func(c call) error {
			return c.service.BIOSSetting(c.caller, c.path[0], c.path[2])
		}})
	case child == "portgroups":
		node := c.path[0]
		c.path = rest
		return c.routePortgroups(node)
	case child == "volume":
		node := c.path[0]
		c.path = rest
		return c.routeVolume(node)
	case child == "history" && len(rest) <= 1:
		return c.routeHistory(rest)
	case child == "children" && len(rest) == 0:
		return c.choose(methods{"GET": call.listChildren})
	case child == "vmedia" && len(rest) == 0:
		return c.choose(methods{
			"GET": call.showVirtualMedia, "POST": call.attachVirtualMedia, "DELETE": call.detachVirtualMedia,
		})
	case child == "vmedia" && named && c.request.Method == http.MethodDelete:
		return c.detachVirtualMedia()
	default:
		return abort(http.StatusNotFound)
	}
}

func malformed(call) error { return invalid("Malformed request URI.") }

func (c call) routeStates(rest []string) error {
	if len(rest) == 0 {
		return c.choose(methods{"GET": call.showStates})
	}
	operations := map[string]methods{
		"power": {"PUT": call.setPower}, "provision": {"PUT": call.setProvision}, "raid": {"PUT": call.setRAID},
		"boot_mode": {"PUT": call.setBootMode}, "secure_boot": {"PUT": call.setSecureBoot},
		"console": {"GET": call.showConsole, "PUT": call.setConsole},
	}[rest[0]]
	switch {
	case len(rest) > 1, operations == nil && (c.request.Method == http.MethodGet || c.request.Method == http.MethodHead):
		return abort(http.StatusNotFound)
	default:
		return c.choose(operations)
	}
}

func (c call) routeManagement(rest []string) error {
	switch {
	case len(rest) == 1 && rest[0] == "boot_device":
		return c.choose(methods{"PUT": call.setBootDevice, "GET": func(c call) error {
			return c.answerNode("node:get_boot_device", map[string]any{"boot_device": "pxe", "persistent": false})
		}})
	case len(rest) == 2 && rest[0] == "boot_device" && rest[1] == "supported":
		return c.choose(methods{"GET": func(c call) error {
			return c.answerNode("node:get_boot_device", map[string]any{"supported_boot_devices": []string{"pxe"}})
		}})
	case len(rest) == 1 && rest[0] == "inject_nmi":
		return c.choose(methods{"PUT": func(c call) error { return c.service.InjectNMI(c.caller, c.path[0]) }})
	case len(rest) > 0 && rest[0] == "indicators":
		return c.routeIndicators(rest[1:])
	case len(rest) == 0 || rest[0] != "boot_device" && rest[0] != "inject_nmi":
		// Pecan aborts so because the management controller has no method of its own.
		return abort(http.StatusMethodNotAllowed)
	default:
		return abort(http.StatusNotFound)
	}
}

func (c call) showConsole() error {
	enabled, err := c.service.ConsoleEnabled(c.caller, c.path[0])
	if err != nil {
		return err
	}
	view := map[string]any{"console_enabled": enabled, "console_info": nil}
	if enabled {
		view["console_info"] = map[string]any{}
	}
	return c.reply(http.StatusOK, view)
}

func (c call) setConsole() error {
	arguments := c.arguments("enabled")
	arguments.require("enabled")
	enabled := arguments.boolean("enabled")
	if arguments.err != nil {
		return arguments.err
	}
	if err := c.service.SetConsole(c.caller, c.path[0], enabled != nil && *enabled); err != nil {
		return err
	}
	c.Header().Set("Location", c.url()+"/v1/nodes/"+url.PathEscape(c.path[0])+"/states/console")
	return c.empty(http.StatusAccepted, nil)
}

// answerNode answers with data that is the same for every node.
func (c call) answerNode(action string, view map[string]any) error {
	if err := c.service.CheckNode(c.caller, c.path[0], action); err != nil {
		return err
	}
	return c.reply(http.StatusOK, view)
}

// nodeView renders a node with all its members.
func (c call) nodeView(node app.NodeView) map[string]any {
	view := app.NodeAttributes(node.Node)
	delete(view, "id")
	view["conductor"] = app.ConductorHost
	view["allocation_uuid"] = nil
	if node.AllocationID != "" {
		view["allocation_uuid"] = node.AllocationID
	}
	view["chassis_uuid"] = nil
	if node.ChassisUUID != nil {
		view["chassis_uuid"] = *node.ChassisUUID
	}
	c.adaptState(view)
	view["links"] = c.links("nodes", node.UUID)
	return view
}

// adaptState shows old microversions the states that they know.
func (c call) adaptState(view map[string]any) {
	switch {
	case c.caller.Minor < 2 && view["provision_state"] == domain.StateAvailable:
		view["provision_state"] = nil
	case c.caller.Minor < 39 && view["provision_state"] == domain.StateInspectWait:
		view["provision_state"] = domain.StateInspecting
	}
}

func (c call) renderNode(node app.NodeView, fields []string) map[string]any {
	view := c.nodeView(node)
	if fields == nil {
		for name, minor := range map[string]int{"ports": 1, "states": 14, "portgroups": 24, "volume": 32} {
			if c.caller.Minor >= minor {
				view[name] = c.links("nodes", node.UUID+"/"+name)
			}
		}
	}
	for name := range view {
		if app.HidesNodeField(c.caller.Minor, name) {
			delete(view, name)
		}
	}
	return pick(view, fields)
}

func (c call) checkNodeFields(fields []string) error {
	known := c.nodeView(app.NodeView{})
	for _, unlisted := range []string{"created_at", "updated_at", "links"} {
		delete(known, unlisted)
	}
	for _, field := range fields {
		if _, ok := known[field]; !ok {
			return invalid("Field %s is not a valid field.", field)
		}
	}
	return nil
}

func (c call) listNodes() error { return c.nodeList("nodes") }

func (c call) listNodeDetails() error { return c.nodeList("nodes/detail") }

func (c call) nodeList(resource string) error {
	detailed := resource == "nodes/detail"
	known := nodeFilters
	if !detailed {
		known = append(slices.Clone(known), "fields", "detail")
	}
	arguments := c.arguments(known...)
	filter := app.NodeFilter{
		ChassisUUID: arguments.uuid("chassis_uuid"), InstanceUUID: arguments.uuid("instance_uuid"),
		Associated: arguments.boolean("associated"), Maintenance: arguments.boolean("maintenance"),
		Retired: arguments.boolean("retired"), ProvisionState: arguments.text("provision_state"),
	}
	page := arguments.page()
	filter.Driver = arguments.text("driver")
	if !detailed {
		filter.Fields = arguments.list("fields")
	}
	filter.ResourceClass, filter.Fault = arguments.text("resource_class"), arguments.text("fault")
	filter.ConductorGroup = arguments.text("conductor_group")
	var detail *bool
	if !detailed {
		detail = arguments.boolean("detail")
	}
	filter.Conductor, filter.Owner = arguments.text("conductor"), arguments.text("owner")
	filter.DescriptionContains, filter.Lessee = arguments.text("description_contains"), arguments.text("lessee")
	filter.Project, filter.Shards = arguments.text("project"), arguments.list("shard")
	filter.Sharded, filter.IncludeChildren = arguments.boolean("sharded"), arguments.boolean("include_children")
	filter.ParentNode, filter.InstanceName = arguments.uuidOrName("parent_node"), arguments.text("instance_name")
	if arguments.err != nil {
		return arguments.err
	}
	if c.chassis != "" {
		filter.ChassisUUID = &c.chassis
	}
	nodes, err := c.service.Nodes(c.caller, filter, page)
	if err != nil {
		return err
	}
	fields := filter.Fields
	if !detailed {
		if fields, err = c.returnFields(fields, detail, defaultNodeFields); err != nil {
			return err
		}
	}
	if err := c.checkNodeFields(fields); err != nil {
		return err
	}
	items, markers := make([]map[string]any, len(nodes)), make([]string, len(nodes))
	for i, node := range nodes {
		items[i], markers[i] = c.renderNode(node, fields), node.UUID
	}
	if filter.InstanceUUID != nil {
		// Ironic turns paging off for this filter.
		return c.reply(http.StatusOK, map[string]any{"nodes": items})
	}
	return c.collection("nodes", resource, items, markers, page, fields, flags(map[string]*bool{
		"associated": onlyTrue(filter.Associated), "maintenance": onlyTrue(filter.Maintenance),
		"retired": onlyTrue(filter.Retired), "detail": detail,
	})...)
}

func onlyTrue(value *bool) *bool {
	if value != nil && *value {
		return value
	}
	return nil
}

// flags repeats the boolean arguments of a request in its next link.
func flags(given map[string]*bool) []pair {
	var parameters []pair
	for _, name := range slices.Sorted(maps.Keys(given)) {
		if value := given[name]; value != nil {
			parameters = append(parameters, pair{name, app.Repr(*value)})
		}
	}
	return parameters
}

func (c call) createNode() error {
	body, err := c.object("node")
	if err != nil {
		return err
	}
	node, err := c.service.CreateNode(c.caller, body)
	if err != nil {
		return err
	}
	return c.created("nodes", node.UUID, c.renderNode(node, nil))
}

func (c call) showNode() error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	node, err := c.service.Node(c.caller, c.path[0])
	if err != nil {
		return err
	}
	if err := c.checkFields(fields, app.HidesNodeField); err != nil {
		return err
	}
	if err := c.checkNodeFields(fields); err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderNode(node, fields))
}

func (c call) updateNode() error {
	arguments := c.arguments("reset_interfaces")
	reset := arguments.boolean("reset_interfaces")
	if arguments.err != nil {
		return arguments.err
	}
	patch, err := c.document()
	if err != nil {
		return err
	}
	node, err := c.service.UpdateNode(c.caller, c.path[0], patch, reset)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderNode(node, nil))
}

func (c call) deleteNode() error {
	return c.empty(http.StatusNoContent, c.service.DeleteNode(c.caller, c.path[0]))
}

func (c call) validateNode() error {
	arguments := c.arguments("node", "node_uuid")
	if len(c.path) == 2 {
		// Pecan passes the path of a custom action as its first argument.
		arguments.values["node"] = c.path[0]
	}
	ident, uuid := arguments.uuidOrName("node"), arguments.uuid("node_uuid")
	if arguments.err != nil {
		return arguments.err
	}
	if ident != nil && c.caller.Minor < 5 && !uuids.IsLike(*ident) {
		return notAcceptable()
	}
	if uuid != nil {
		ident = uuid
	}
	if ident == nil {
		ident = new(string)
	}
	results, err := c.service.ValidateNode(c.caller, *ident)
	if err != nil {
		return err
	}
	view := map[string]any{}
	for name, result := range results {
		interfaceView := map[string]any{"result": result.OK}
		if !result.OK {
			interfaceView["reason"] = result.Reason
		}
		view[name] = interfaceView
	}
	return c.reply(http.StatusOK, view)
}

func (c call) setMaintenance() error {
	enabled := c.request.Method == http.MethodPut
	var known []string
	if enabled {
		known = []string{"reason"}
	}
	arguments := c.arguments(known...)
	reason := arguments.text("reason")
	if arguments.err != nil {
		return arguments.err
	}
	if len(c.path) > 2 {
		// The method takes the reason as its second argument.
		reason = &c.path[2]
	}
	return c.empty(http.StatusAccepted, c.service.SetMaintenance(c.caller, c.path[0], enabled, reason))
}

func (c call) showStates() error {
	node, err := c.service.NodeStates(c.caller, c.path[0])
	if err != nil {
		return err
	}
	attributes := app.NodeAttributes(node.Node)
	view := map[string]any{}
	for name, minor := range map[string]int{
		"console_enabled": 1, "last_error": 1, "power_state": 1, "provision_state": 1, "target_power_state": 1,
		"target_provision_state": 1, "provision_updated_at": 1, "raid_config": 12, "target_raid_config": 12,
		"boot_mode": 75, "secure_boot": 75,
	} {
		if c.caller.Minor >= minor {
			view[name] = attributes[name]
		}
	}
	c.adaptState(view)
	return c.reply(http.StatusOK, view)
}

// accepted answers a state change with the place to poll.
func (c call) accepted(err error) error {
	if err == nil {
		c.Header().Set("Location", c.url()+"/v1/nodes/"+url.PathEscape(c.path[0])+"/states")
	}
	return c.empty(http.StatusAccepted, err)
}

func (c call) setPower() error {
	arguments := c.arguments("target", "timeout")
	arguments.require("target")
	target, timeout := arguments.text("target"), arguments.integer("timeout")
	if arguments.err != nil {
		return arguments.err
	}
	return c.accepted(c.service.SetPower(c.caller, c.path[0], textOrNone(target), timeout))
}

func textOrNone(value *string) string {
	if value == nil {
		return "None"
	}
	return *value
}

func (c call) setProvision() error {
	arguments := c.arguments("target", "configdrive", "clean_steps", "deploy_steps", "rescue_password",
		"disable_ramdisk", "service_steps", "runbook")
	arguments.require("target")
	request := app.ProvisionRequest{Target: textOrNone(arguments.text("target"))}
	switch drive := arguments.values["configdrive"].(type) {
	case nil, string, map[string]any:
		request.ConfigDrive = drive
	default:
		arguments.refuse(invalid("Expected types <class 'NoneType'>, <class 'dict'>, <class 'str'> for "+
			"configdrive: %s", plain(drive)))
	}
	request.CleanSteps, request.DeploySteps = arguments.steps("clean_steps"), arguments.steps("deploy_steps")
	request.RescuePassword = arguments.text("rescue_password")
	request.DisableRamdisk = arguments.boolean("disable_ramdisk")
	request.ServiceSteps = arguments.steps("service_steps")
	switch runbook := arguments.values["runbook"].(type) {
	case nil:
	case string:
		request.Runbook = runbook
	default:
		arguments.refuse(invalid("Expected types <class 'NoneType'>, <class 'str'> for runbook: %s", plain(runbook)))
	}
	if arguments.err != nil {
		return arguments.err
	}
	return c.accepted(c.service.Provision(c.caller, c.path[0], request))
}

func (c call) setRAID() error {
	value, err := c.document()
	if err != nil {
		return err
	}
	config, ok := value.(map[string]any)
	if !ok {
		return invalid("Expected types <class 'dict'> for target_raid_config: %s", plain(value))
	}
	return c.empty(http.StatusNoContent, c.service.SetRAIDConfig(c.caller, c.path[0], config))
}

func (c call) setBootMode() error {
	arguments := c.arguments("target")
	arguments.require("target")
	target := arguments.text("target")
	if arguments.err != nil {
		return arguments.err
	}
	return c.accepted(c.service.SetBootMode(c.caller, c.path[0], textOrNone(target)))
}

func (c call) setSecureBoot() error {
	arguments := c.arguments("target")
	arguments.require("target")
	target := arguments.boolean("target")
	if arguments.err != nil {
		return arguments.err
	}
	return c.accepted(c.service.SetSecureBoot(c.caller, c.path[0], target))
}

func (c call) setBootDevice() error {
	arguments := c.arguments("boot_device", "persistent")
	arguments.require("boot_device")
	device := arguments.text("boot_device")
	arguments.boolean("persistent")
	if arguments.err != nil {
		return arguments.err
	}
	return c.empty(http.StatusNoContent, c.service.SetBootDevice(c.caller, c.path[0], textOrNone(device)))
}

func (c call) callVendor(rest []string) error {
	method := ""
	if len(rest) == 1 {
		method = rest[0]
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
	return c.service.VendorPassthru(c.caller, c.path[0], method)
}

func (c call) listTraits() error {
	traits, err := c.service.Traits(c.caller, c.path[0])
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, map[string]any{"traits": append([]string{}, traits...)})
}

func (c call) trait() string {
	if len(c.path) == 3 {
		return c.path[2]
	}
	return ""
}

func (c call) putTraits() error {
	body, err := c.document()
	if err != nil {
		return err
	}
	if err := c.service.PutTraits(c.caller, c.path[0], c.trait(), body); err != nil {
		return err
	}
	if trait := c.trait(); trait != "" {
		c.Header().Set("Location", c.url()+"/v1/nodes/"+c.path[0]+"/traits/"+trait)
	}
	return c.empty(http.StatusNoContent, nil)
}

func (c call) removeTrait() error {
	return c.empty(http.StatusNoContent, c.service.RemoveTrait(c.caller, c.path[0], c.trait()))
}

func (c call) attachVIF() error {
	body, err := c.document()
	if err != nil {
		return err
	}
	return c.empty(http.StatusNoContent, c.service.ChangeVIF(c.caller, c.path[0], body, true))
}

func (c call) detachVIF() error {
	if id := c.path[2]; !uuids.IsLike(id) && !app.IsLogicalName(id) {
		return invalid("Expected UUID or name for vif_id: %s", id)
	}
	return c.empty(http.StatusNoContent, c.service.ChangeVIF(c.caller, c.path[0], nil, false))
}
