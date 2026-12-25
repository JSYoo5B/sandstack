package compute

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	hostsRemovedMicroversion    = 43
	aggregateImagesMicroversion = 81
	hostsPolicyPrefix           = "os_compute_api:os-hosts:"
	methodNotFoundFault         = "The resource could not be found."
)

var (
	hostSwitch = schema{typeRule("string"), enumRule(
		pyValue{kind: pyString, text: "enable"}, pyValue{kind: pyString, text: "disable"},
		pyValue{kind: pyString, text: "Enable"}, pyValue{kind: pyString, text: "Disable"},
		pyValue{kind: pyString, text: "ENABLE"}, pyValue{kind: pyString, text: "DISABLE"},
	)}
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/hosts.py#L17-L36
	hostUpdateSchema = schema{
		typeRule("object"),
		propertiesRule(property{"status", hostSwitch}, property{"maintenance_mode", hostSwitch}),
		anyOfRequiredRule("status", "maintenance_mode"),
		closedRule("status", "maintenance_mode"),
	}
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/aggregate_images.py#L18-L37
	aggregateImagesSchema = schema{
		typeRule("object"),
		propertiesRule(property{"cache", schema{
			typeRule("array"), nonEmptyArrayRule(),
			itemsRule(schema{
				typeRule("object"),
				propertiesRule(property{"id", schema{typeRule("string"), uuidFormatRule()}}),
				closedRule("id"),
				requiredRule("id"),
			}),
		}}),
		requiredRule("cache"),
		closedRule("cache"),
	}
)

func anyOfRequiredRule(names ...string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict {
			return nil
		}
		for _, name := range names {
			if _, ok := value.field(name); ok {
				return nil
			}
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

func nonEmptyArrayRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyList || len(value.items) > 0 {
			return nil
		}
		return invalid(value, path, "%s should be non-empty", value.repr())
	}
}

func (h handler) registerHostAdministration(router chi.Router, prefix string) {
	hosts := prefix + "/os-hosts"
	router.Get(hosts, h.withProject(h.listHosts))
	router.Get(hosts+"/{hostName}", h.withProject(emptyQuerySchema(hostsRemovedMicroversion, h.showHost)))
	router.Put(hosts+"/{hostName}", h.withProject(h.updateHost))
	for action, rule := range map[string]string{"startup": "start", "shutdown": "shutdown", "reboot": "reboot"} {
		router.Get(hosts+"/{hostName}/"+action,
			h.withProject(emptyQuerySchema(hostsRemovedMicroversion, h.hostPowerAction(action, rule))))
	}
	router.Delete(prefix+"/os-services/{serviceID}", h.withProject(h.deleteComputeService))
	router.Post(prefix+"/os-aggregates/{aggregateID}/images", h.withProject(h.cacheAggregateImages))
}

func servesHosts(w http.ResponseWriter, scope requestScope) bool {
	if !scope.version.atLeast(hostsRemovedMicroversion) {
		return true
	}
	writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
	return false
}

func (h handler) authorizeHosts(w http.ResponseWriter, scope requestScope, action string) bool {
	return servesHosts(w, scope) && h.authorize(w, scope, hostsPolicyPrefix+action, policy.Target{})
}

func (h handler) requireMappedHost(w http.ResponseWriter, host string) bool {
	if h.service.MappedHost(host) {
		return true
	}
	writeFault(w, http.StatusNotFound, "itemNotFound", "Host '"+host+"' is not mapped to any cell")
	return false
}

type hostSummaryBody struct {
	Name    string `json:"host_name"`
	Service string `json:"service"`
	Zone    string `json:"zone"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hosts.py#L42-L91
func (h handler) listHosts(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeHosts(w, scope, "list") {
		return
	}
	zone := lastValue(webob.Query(r.URL.RawQuery)["zone"])
	hosts := []hostSummaryBody{}
	for _, service := range h.service.ListComputeServices() {
		if service.Disabled || (zone != "" && service.Zone != zone) {
			continue
		}
		hosts = append(hosts, hostSummaryBody{
			Name: service.Host, Service: strings.TrimPrefix(service.Binary, "nova-"), Zone: service.Zone,
		})
	}
	writeJSON(w, http.StatusOK, map[string][]hostSummaryBody{"hosts": hosts})
}

type hostResourceBody struct {
	Host     string `json:"host"`
	Project  string `json:"project"`
	CPU      int    `json:"cpu"`
	MemoryMB int    `json:"memory_mb"`
	DiskGB   int    `json:"disk_gb"`
}

func (h handler) showHost(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeHosts(w, scope, "show") {
		return
	}
	host := pathParam(r, "hostName")
	node, servers, err := h.service.HostUsage(host)
	if err != nil {
		h.requireMappedHost(w, host)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]map[string]hostResourceBody{"host": hostResources(node, servers)})
}

func hostResources(node appcompute.Hypervisor, servers []appcompute.HostServer) []map[string]hostResourceBody {
	maximum := hostResourceBody{Host: node.Host, Project: "(used_max)"}
	var projects []hostResourceBody
	for _, server := range servers {
		index := slices.IndexFunc(projects, func(p hostResourceBody) bool { return p.Project == server.ProjectID })
		if index < 0 {
			index = len(projects)
			projects = append(projects, hostResourceBody{Host: node.Host, Project: server.ProjectID})
		}
		for _, total := range []*hostResourceBody{&maximum, &projects[index]} {
			total.CPU += server.VCPUs
			total.MemoryMB += server.MemoryMiB
			total.DiskGB += server.DiskGiB
		}
	}
	bodies := append([]hostResourceBody{
		{Host: node.Host, Project: "(total)", CPU: node.VCPUs, MemoryMB: node.MemoryMiB, DiskGB: node.LocalGiB},
		{Host: node.Host, Project: "(used_now)", CPU: node.VCPUsUsed, MemoryMB: node.MemoryMiBUsed,
			DiskGB: node.LocalGiBUsed},
		maximum,
	}, projects...)
	resources := make([]map[string]hostResourceBody, len(bodies))
	for i, body := range bodies {
		resources[i] = map[string]hostResourceBody{"resource": body}
	}
	return resources
}

// The fake virt driver answers these calls without changing the service.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hosts.py#L93-L184
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L656-L672
func (h handler) updateHost(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "host")
	if !ok || !servesHosts(w, scope) || !validateNovaBody(w, body, hostUpdateSchema) ||
		!h.authorizeHosts(w, scope, "update") {
		return
	}
	host := pathParam(r, "hostName")
	if !h.requireMappedHost(w, host) {
		return
	}
	result := map[string]string{"host": host}
	if status, present := body.field("status"); present {
		result["status"] = "disabled"
		if strings.EqualFold(status.text, "enable") {
			result["status"] = "enabled"
		}
	}
	if mode, present := body.field("maintenance_mode"); present {
		result["maintenance_mode"] = "off_maintenance"
		if strings.EqualFold(mode.text, "enable") {
			result["maintenance_mode"] = "on_maintenance"
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h handler) hostPowerAction(action, rule string) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if !h.authorizeHosts(w, scope, rule) {
			return
		}
		host := pathParam(r, "hostName")
		if !h.requireMappedHost(w, host) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"host": host, "power_action": action})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L242-L325
func (h handler) deleteComputeService(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-services:delete", policy.Target{}) {
		return
	}
	rawID := pathParam(r, "serviceID")
	var service appcompute.ComputeService
	var err error
	switch {
	case scope.version.atLeast(serviceUUIDMicroversion):
		if !isUUIDLike(rawID) {
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid uuid "+rawID)
			return
		}
		service, err = h.service.GetComputeService(rawID)
	default:
		id, ok := parseAggregateID(w, rawID)
		if !ok {
			return
		}
		service, err = h.service.FindComputeServiceByID(id)
	}
	if err != nil {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Service "+rawID+" not found.")
		return
	}
	if err := h.service.DeleteComputeService(service.ID); err != nil {
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
		return
	}
	writeEmpty(w, http.StatusNoContent)
}

// No compute host of the sandbox keeps an image cache, so a valid request
// is only accepted.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L293-L327
func (h handler) cacheAggregateImages(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "aggregate images")
	if !ok {
		return
	}
	if !scope.version.atLeast(aggregateImagesMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
		return
	}
	if !validateNovaBody(w, body, aggregateImagesSchema) || !h.authorizeAggregate(w, scope, "images") {
		return
	}
	rawID := pathParam(r, "aggregateID")
	id, ok := parseAggregateID(w, rawID)
	if !ok {
		return
	}
	seen := map[string]bool{}
	cache, _ := body.field("cache")
	for _, item := range cache.items {
		image := item.fields["id"].text
		if seen[image] {
			writeFault(w, http.StatusBadRequest, "badRequest", "Duplicate images in request")
			return
		}
		seen[image] = true
	}
	if _, err := h.aggregates.Get(id); err != nil {
		writeAggregateError(w, err, rawID, domaincompute.Aggregate{}, aggregateEdit)
		return
	}
	writeEmpty(w, http.StatusAccepted)
}
