package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const shortEvent = 255

var (
	briefEventFields    = []string{"uuid", "created_at", "severity", "event"}
	detailedEventFields = []string{
		"uuid", "created_at", "severity", "event_type", "event", "conductor", "user", "project", "state",
		"target_provision_state", "duration_seconds",
	}
	eventFieldVersions = map[string]int{
		"project": 113, "state": 115, "target_provision_state": 115, "duration_seconds": 115,
	}
)

// routeHistory follows Ironic's NodeHistoryController.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (c call) routeHistory(rest []string) error {
	if len(rest) == 0 {
		return c.choose(methods{"GET": call.listHistory})
	}
	return c.choose(methods{"GET": func(c call) error {
		if arguments := c.arguments(); arguments.err != nil {
			return arguments.err
		}
		if !uuids.IsLike(rest[0]) && !app.IsLogicalName(rest[0]) {
			return invalid("Expected UUID or name for event: %s", rest[0])
		}
		node, event, err := c.service.HistoryEvent(c.caller, c.path[0], rest[0])
		if err != nil {
			return err
		}
		return c.reply(http.StatusOK, c.renderEvent(node, event, true))
	}})
}

func (c call) renderEvent(node string, event domain.Event, detailed bool) map[string]any {
	view := app.EventAttributes(event)
	fields := detailedEventFields
	if !detailed {
		fields = briefEventFields
		if text := []rune(event.Message); len(text) > shortEvent {
			view["event"] = string(text[:251]) + "..."
		}
	}
	for name, minor := range eventFieldVersions {
		if c.caller.Minor < minor {
			delete(view, name)
		}
	}
	view["links"] = c.links("nodes", node+"/history/"+event.UUID)[:1]
	return pick(view, fields)
}

func (c call) listHistory() error {
	arguments := c.arguments(append([]string{"detail"}, pageArguments...)...)
	detail, page := arguments.boolean("detail"), arguments.page()
	if arguments.err != nil {
		return arguments.err
	}
	if _, given := arguments.values["sort_key"]; !given {
		page.SortKey = "created_at"
	}
	node, events, err := c.service.History(c.caller, c.path[0], page)
	if err != nil {
		return err
	}
	detailed := detail != nil && *detail
	fields := briefEventFields
	if detailed {
		fields = detailedEventFields
	}
	items, markers := make([]map[string]any, len(events)), make([]string, len(events))
	for i, event := range events {
		items[i], markers[i] = c.renderEvent(node, event, detailed), event.UUID
	}
	return c.collection("history", "nodes/"+c.path[0]+"/history", items, markers, page, fields)
}

func (c call) listChildren() error {
	parent, children, err := c.service.Children(c.caller, c.path[0])
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, map[string]any{
		"children": children,
		"links":    map[string]any{"href": c.url() + "/v1/nodes?parent_node=" + parent, "rel": "children"},
	})
}

func (c call) showVirtualMedia() error {
	if c.caller.Minor < 93 {
		return abort(http.StatusNotFound)
	}
	return c.service.VirtualMedia(c.caller, c.path[0])
}

func (c call) attachVirtualMedia() error {
	body, err := c.document()
	if err != nil {
		return err
	}
	return c.empty(http.StatusNoContent, c.service.AttachVirtualMedia(c.caller, c.path[0], body))
}

func (c call) detachVirtualMedia() error {
	arguments := c.arguments("device_types")
	if len(c.path) == 3 {
		arguments.values["device_types"] = c.path[2]
	}
	devices := arguments.list("device_types")
	if arguments.err != nil {
		return arguments.err
	}
	return c.empty(http.StatusNoContent, c.service.DetachVirtualMedia(c.caller, c.path[0], devices))
}
