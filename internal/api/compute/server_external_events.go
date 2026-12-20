package compute

import (
	"maps"
	"net/http"
	"slices"
	"strconv"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_external_events.py#L17-L71
var externalEventNames = []struct {
	name    string
	minimum int
}{
	{"network-changed", 0},
	{"network-vif-plugged", 0},
	{"network-vif-unplugged", 0},
	{"network-vif-deleted", 0},
	{appcompute.EventVolumeExtended, 51},
	{appcompute.EventPowerUpdate, 76},
	{appcompute.EventAcceleratorRequestBound, 82},
	{"volume-reimaged", 93},
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/external_event.py#L47
var externalEventStatuses = []pyValue{
	{kind: pyString, text: "failed"},
	{kind: pyString, text: "completed"},
	{kind: pyString, text: "in-progress"},
}

func externalEventsSchema(version microversion) schema {
	var names []pyValue
	for _, event := range externalEventNames {
		if version.atLeast(event.minimum) {
			names = append(names, pyValue{kind: pyString, text: event.name})
		}
	}
	event := schema{
		typeRule("object"),
		propertiesRule(
			property{"name", schema{typeRule("string"), enumRule(names...)}},
			property{"server_uuid", schema{typeRule("string"), uuidFormatRule()}},
			property{"status", schema{typeRule("string"), enumRule(externalEventStatuses...)}},
			property{"tag", schema{typeRule("string"), maxLengthRule(255)}},
		),
		requiredRule("name", "server_uuid"),
		closedRule("name", "server_uuid", "status", "tag"),
	}
	return schema{
		typeRule("object"),
		propertiesRule(property{"events", schema{typeRule("array"), minItemsRule(1), itemsRule(event)}}),
		requiredRule("events"),
		closedRule("events"),
	}
}

func minItemsRule(limit int) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyList || len(value.items) >= limit {
			return nil
		}
		if limit == 1 {
			return invalid(value, path, "%s should be non-empty", value.repr())
		}
		return invalid(value, path, "%s is too short", value.repr())
	}
}

func uuidFormatRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString || isUUIDLike(value.text) {
			return nil
		}
		return invalid(value, path, "%s is not a 'uuid'", value.repr())
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L86-L179
func (h handler) createServerExternalEvents(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "server external events")
	if !ok || !validateNovaBody(w, body, externalEventsSchema(scope.version)) {
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-server-external-events:create", policy.Target{}) {
		return
	}
	items := body.fields["events"].items
	events := make([]appcompute.ExternalEvent, len(items))
	for i, item := range items {
		events[i] = appcompute.ExternalEvent{
			ServerID: item.fields["server_uuid"].text,
			Name:     item.fields["name"].text,
		}
		if tag, ok := item.field("tag"); ok {
			events[i].Tag = &tag.text
		}
	}
	outcomes := h.service.DeliverExternalEvents(scope.actionRequest(), events)
	status := http.StatusOK
	results := make([]pyValue, len(items))
	for i, outcome := range outcomes {
		code, state := externalEventResult(outcome)
		if code != http.StatusOK {
			status = http.StatusMultiStatus
		}
		results[i] = withField(withField(items[i], "status", pyValue{kind: pyString, text: state}),
			"code", pyValue{kind: pyInt, text: strconv.Itoa(code), number: float64(code)})
	}
	writeJSON(w, status, map[string][]pyValue{"events": results})
}

func externalEventResult(outcome appcompute.ExternalEventOutcome) (int, string) {
	switch outcome {
	case appcompute.ExternalEventServerNotFound:
		return http.StatusNotFound, "failed"
	case appcompute.ExternalEventTagMissing:
		return http.StatusBadRequest, "failed"
	case appcompute.ExternalEventServerUnplaced:
		return http.StatusUnprocessableEntity, "failed"
	}
	return http.StatusOK, "completed"
}

func withField(value pyValue, name string, item pyValue) pyValue {
	fields := maps.Clone(value.fields)
	keys := value.keys
	if _, ok := fields[name]; !ok {
		keys = append(slices.Clone(keys), name)
	}
	fields[name] = item
	return pyValue{kind: pyDict, keys: keys, fields: fields}
}
