package compute

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	hypervisorCPUInfoMicroversion      = 28
	hypervisorPagingMicroversion       = 33
	hypervisorUUIDMicroversion         = 53
	hypervisorEmptyServersMicroversion = 75
	hypervisorUptimeMicroversion       = 88
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L229-L234
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L268-L278
var (
	nonNegativeIntegerParameter = schema{
		typeRule("integer", "string"),
		patternRule(anchoredPattern("^[0-9]*$", `^[0-9]*$`)),
		minLengthRule(1),
	}
	fqdnParameter = schema{
		typeRule("string"),
		patternRule(anchoredPattern("^[a-zA-Z0-9-._]*$", `^[a-zA-Z0-9\-._]*$`)),
		minLengthRule(1),
		maxLengthRule(255),
	}
	stringParameter = schema{typeRule("string")}
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/hypervisors.py#L19-L65
var (
	hypervisorListQueryV233 = schema{propertiesRule(
		property{"limit", multiParam(nonNegativeIntegerParameter)},
		property{"marker", multiParam(stringParameter)},
	)}
	hypervisorListQueryV253 = schema{
		propertiesRule(
			property{"limit", singleParam(nonNegativeIntegerParameter)},
			property{"marker", singleParam(stringParameter)},
			property{"hypervisor_hostname_pattern", singleParam(fqdnParameter)},
			property{"with_servers", singleParam(booleanParameter)},
		),
		closedRule("limit", "marker", "hypervisor_hostname_pattern", "with_servers"),
	}
	hypervisorShowQueryV253 = schema{
		propertiesRule(property{"with_servers", singleParam(booleanParameter)}),
		closedRule("with_servers"),
	}
)

func multiParam(items schema) schema {
	return schema{typeRule("array"), itemsRule(items)}
}

func singleParam(items schema) schema {
	return schema{typeRule("array"), itemsRule(items), maxItemsRule(1)}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/validators.py#L286-L322
func checkQuerySchema(r *http.Request, rules schema) string {
	query := webob.Query(r.URL.RawQuery)
	value := pyValue{kind: pyDict, fields: map[string]pyValue{}}
	for _, key := range webob.QueryNames(r.URL.RawQuery) {
		values, ok := query[key]
		if !ok {
			continue
		}
		items := make([]pyValue, len(values))
		for i, text := range values {
			items[i] = pyValue{kind: pyString, text: text}
		}
		value.keys = append(value.keys, key)
		value.fields[key] = pyValue{kind: pyList, items: items}
	}
	err := rules.check(value, nil)
	switch {
	case err == nil:
		return ""
	case len(err.path) > 0:
		return fmt.Sprintf("Invalid input for query parameters %s. Value: %s. %s",
			err.path[0], err.instance.str(), err.message)
	default:
		return err.message
	}
}

type hypervisorBody struct {
	ID       any    `json:"id"`
	Hostname string `json:"hypervisor_hostname"`
	State    string `json:"state"`
	Status   string `json:"status"`
	*hypervisorDetailBody
	Servers *[]hypervisorServerBody `json:"servers,omitempty"`
}

type hypervisorDetailBody struct {
	Type    string                `json:"hypervisor_type"`
	Version int                   `json:"hypervisor_version"`
	HostIP  string                `json:"host_ip"`
	Service hypervisorServiceBody `json:"service"`
	Uptime  json.RawMessage       `json:"uptime,omitempty"`
	*hypervisorUsageBody
}

type hypervisorUsageBody struct {
	VCPUs              int `json:"vcpus"`
	MemoryMiB          int `json:"memory_mb"`
	LocalGiB           int `json:"local_gb"`
	VCPUsUsed          int `json:"vcpus_used"`
	MemoryMiBUsed      int `json:"memory_mb_used"`
	LocalGiBUsed       int `json:"local_gb_used"`
	FreeRAMMiB         int `json:"free_ram_mb"`
	FreeDiskGiB        int `json:"free_disk_gb"`
	CurrentWorkload    int `json:"current_workload"`
	RunningVMs         int `json:"running_vms"`
	DiskAvailableLeast int `json:"disk_available_least"`
	CPUInfo            any `json:"cpu_info"`
}

type hypervisorServiceBody struct {
	ID             any     `json:"id"`
	Host           string  `json:"host"`
	DisabledReason *string `json:"disabled_reason"`
}

type hypervisorServerBody struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

type hypervisorView struct {
	version     microversion
	detail      bool
	servers     bool
	withServers bool
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L51-L127
func describeHypervisor(hypervisor appcompute.Hypervisor, view hypervisorView) hypervisorBody {
	uuidIDs := view.version.atLeast(hypervisorUUIDMicroversion)
	body := hypervisorBody{
		ID:       any(hypervisor.ID),
		Hostname: hypervisor.Hostname,
		State:    "up",
		Status:   "enabled",
	}
	if hypervisor.ServiceForcedDown {
		body.State = "down"
	}
	if hypervisor.ServiceDisabled {
		body.Status = "disabled"
	}
	serviceID := any(hypervisor.ServiceID)
	if uuidIDs {
		body.ID = hypervisor.UUID
		serviceID = hypervisor.ServiceUUID
	}
	if view.detail {
		body.hypervisorDetailBody = &hypervisorDetailBody{
			Type:    hypervisor.Type,
			Version: hypervisor.Version,
			HostIP:  hypervisor.HostIP,
			Service: hypervisorServiceBody{
				ID: serviceID, Host: hypervisor.Host, DisabledReason: hypervisor.DisabledReason,
			},
		}
		if view.version.atLeast(hypervisorUptimeMicroversion) {
			body.Uptime = json.RawMessage("null")
		} else {
			body.hypervisorUsageBody = describeHypervisorUsage(hypervisor, view.version)
		}
	}
	if view.servers && (len(hypervisor.Servers) > 0 ||
		(view.withServers && view.version.atLeast(hypervisorEmptyServersMicroversion))) {
		servers := make([]hypervisorServerBody, len(hypervisor.Servers))
		for i, server := range hypervisor.Servers {
			servers[i] = hypervisorServerBody{Name: server.Name, UUID: server.ID}
		}
		body.Servers = &servers
	}
	return body
}

// fakeCPUInfo is the CPU description of Nova's fake virt driver as Python
// serializes it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/fake.py#L507-L539
const fakeCPUInfo = `{"arch": "x86_64", "model": "Nehalem", "vendor": "Intel", ` +
	`"features": ["pge", "clflush"], "topology": {"cores": 1, "threads": 1, "sockets": 4}}`

func describeHypervisorUsage(hypervisor appcompute.Hypervisor, version microversion) *hypervisorUsageBody {
	var cpuInfo any = fakeCPUInfo
	if version.atLeast(hypervisorCPUInfoMicroversion) {
		cpuInfo = json.RawMessage(fakeCPUInfo)
	}
	return &hypervisorUsageBody{
		VCPUs:              hypervisor.VCPUs,
		MemoryMiB:          hypervisor.MemoryMiB,
		LocalGiB:           hypervisor.LocalGiB,
		VCPUsUsed:          hypervisor.VCPUsUsed,
		MemoryMiBUsed:      hypervisor.MemoryMiBUsed,
		LocalGiBUsed:       hypervisor.LocalGiBUsed,
		FreeRAMMiB:         hypervisor.FreeRAMMiB(),
		FreeDiskGiB:        hypervisor.FreeDiskGiB(),
		CurrentWorkload:    hypervisor.CurrentWorkload,
		RunningVMs:         hypervisor.RunningVMs,
		DiskAvailableLeast: hypervisor.DiskAvailableLeast,
		CPUInfo:            cpuInfo,
	}
}

func (h handler) listHypervisorsBasic(w http.ResponseWriter, r *http.Request, scope requestScope) {
	h.listHypervisors(w, r, scope, false)
}

func (h handler) listHypervisorsDetailed(w http.ResponseWriter, r *http.Request, scope requestScope) {
	h.listHypervisors(w, r, scope, true)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L138-L310
func (h handler) listHypervisors(w http.ResponseWriter, r *http.Request, scope requestScope, detail bool) {
	paged := scope.version.atLeast(hypervisorPagingMicroversion)
	searchable := scope.version.atLeast(hypervisorUUIDMicroversion)
	switch {
	case searchable:
		if fault := checkQuerySchema(r, hypervisorListQueryV253); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	case paged:
		if fault := checkQuerySchema(r, hypervisorListQueryV233); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	}
	rule := "os_compute_api:os-hypervisors:list"
	if detail {
		rule = "os_compute_api:os-hypervisors:list-detail"
	}
	if !h.authorize(w, scope, rule, policy.Target{}) {
		return
	}

	query := webob.Query(r.URL.RawQuery)
	var request appcompute.HypervisorQuery
	limit := maxServerListLimit
	if paged {
		if values := query["limit"]; len(values) > 0 {
			limit, _ = parseServerListLimit(values[len(values)-1])
		}
		request.Limit = &limit
		if values := query["marker"]; len(values) > 0 {
			request.Marker = &values[len(values)-1]
		}
	}
	view := hypervisorView{version: scope.version, detail: detail, servers: true}
	if searchable {
		view.withServers, _ = strictBoolean(query.Get("with_servers"))
		if query.Has("hypervisor_hostname_pattern") {
			pattern := query.Get("hypervisor_hostname_pattern")
			if query.Has("limit") || (request.Marker != nil && *request.Marker != "") {
				writeFault(w, http.StatusBadRequest, "badRequest",
					"Paging over hypervisors with the hypervisor_hostname_pattern query parameter is not supported.")
				return
			}
			request = appcompute.HypervisorQuery{Pattern: &pattern}
			paged = false
		}
	}
	hypervisors, err := h.service.ListHypervisors(request)
	switch {
	case errors.Is(err, appcompute.ErrHypervisorNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"No hypervisor matching '"+*request.Pattern+"' could be found.")
		return
	case errors.Is(err, appcompute.ErrHypervisorMarkerNotFound):
		writeFault(w, http.StatusBadRequest, "badRequest", "marker ["+*request.Marker+"] not found")
		return
	}
	if !view.withServers {
		for i := range hypervisors {
			hypervisors[i].Servers = nil
		}
	}
	response := struct {
		Hypervisors []hypervisorBody `json:"hypervisors"`
		Links       []resourceLink   `json:"hypervisors_links,omitempty"`
	}{Hypervisors: make([]hypervisorBody, len(hypervisors))}
	for i, hypervisor := range hypervisors {
		response.Hypervisors[i] = describeHypervisor(hypervisor, view)
	}
	if paged && limit > 0 && len(response.Hypervisors) == limit {
		response.Links = h.hypervisorListLinks(r, scope, detail, response.Hypervisors[limit-1].ID)
	}
	writeJSON(w, http.StatusOK, response)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/hypervisors.py#L19-L27
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L388-L396
func (h handler) hypervisorListLinks(r *http.Request, scope requestScope, detail bool, marker any) []resourceLink {
	names := []string{"limit"}
	if scope.version.atLeast(hypervisorUUIDMicroversion) {
		names = append(names, "with_servers")
	}
	query := nextLinkQuery(webob.Query(r.URL.RawQuery), fmt.Sprint(marker), names...)
	collection := "/os-hypervisors"
	if detail {
		collection += "/detail"
	}
	href := h.endpointURL(r, Path+computeProjectPath(scope.pathProject)+collection) + "?" + query.Encode()
	return []resourceLink{{Rel: "next", Href: href}}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L312-L388
func (h handler) showHypervisor(w http.ResponseWriter, r *http.Request, scope requestScope) {
	uuidIDs := scope.version.atLeast(hypervisorUUIDMicroversion)
	view := hypervisorView{version: scope.version, detail: true, servers: true}
	if uuidIDs {
		if fault := checkQuerySchema(r, hypervisorShowQueryV253); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
		view.withServers, _ = strictBoolean(webob.Query(r.URL.RawQuery).Get("with_servers"))
	}
	if !h.authorize(w, scope, "os_compute_api:os-hypervisors:show", policy.Target{}) {
		return
	}
	id, ok := validHypervisorID(w, r, scope)
	if !ok {
		return
	}
	hypervisor, err := h.service.GetHypervisor(id)
	if err != nil {
		writeHypervisorNotFound(w, id)
		return
	}
	if !view.withServers {
		hypervisor.Servers = nil
	}
	writeJSON(w, http.StatusOK, struct {
		Hypervisor hypervisorBody `json:"hypervisor"`
	}{Hypervisor: describeHypervisor(hypervisor, view)})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L294-L316
func validHypervisorID(w http.ResponseWriter, r *http.Request, scope requestScope) (string, bool) {
	id := pathParam(r, "hypervisorID")
	uuidIDs := scope.version.atLeast(hypervisorUUIDMicroversion)
	if uuidIDs && !uuids.IsLike(id) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid uuid "+id)
		return "", false
	}
	if _, valid := integers.Parse(id); !uuidIDs && !valid {
		writeHypervisorNotFound(w, id)
		return "", false
	}
	return id, true
}

func writeHypervisorNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Hypervisor with ID '"+id+"' could not be found.")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L381-L442
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L491-L494
func (h handler) showHypervisorUptime(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if scope.version.atLeast(hypervisorUptimeMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-hypervisors:uptime", policy.Target{}) {
		return
	}
	id, ok := validHypervisorID(w, r, scope)
	if !ok {
		return
	}
	_, err := h.service.HypervisorUptime(id)
	switch {
	case errors.Is(err, appcompute.ErrComputeServiceUnavailable):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	case errors.Is(err, appcompute.ErrHypervisorUptimeUnsupported):
		writeFault(w, http.StatusNotImplemented, "notImplemented", "The requested functionality is not supported.")
		return
	}
	writeHypervisorNotFound(w, id)
}

type hypervisorStatisticsBody struct {
	Count              int `json:"count"`
	VCPUs              int `json:"vcpus"`
	MemoryMiB          int `json:"memory_mb"`
	LocalGiB           int `json:"local_gb"`
	VCPUsUsed          int `json:"vcpus_used"`
	MemoryMiBUsed      int `json:"memory_mb_used"`
	LocalGiBUsed       int `json:"local_gb_used"`
	FreeRAMMiB         int `json:"free_ram_mb"`
	FreeDiskGiB        int `json:"free_disk_gb"`
	CurrentWorkload    int `json:"current_workload"`
	RunningVMs         int `json:"running_vms"`
	DiskAvailableLeast int `json:"disk_available_least"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L540-L553
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L925-L1001
func (h handler) showHypervisorStatistics(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if scope.version.atLeast(hypervisorUptimeMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-hypervisors:statistics", policy.Target{}) {
		return
	}
	hypervisors, _ := h.service.ListHypervisors(appcompute.HypervisorQuery{})
	var body hypervisorStatisticsBody
	for _, hypervisor := range hypervisors {
		if hypervisor.ServiceDisabled {
			continue
		}
		body.Count++
		body.VCPUs += hypervisor.VCPUs
		body.MemoryMiB += hypervisor.MemoryMiB
		body.LocalGiB += hypervisor.LocalGiB
		body.VCPUsUsed += hypervisor.VCPUsUsed
		body.MemoryMiBUsed += hypervisor.MemoryMiBUsed
		body.LocalGiBUsed += hypervisor.LocalGiBUsed
		body.FreeRAMMiB += hypervisor.FreeRAMMiB()
		body.FreeDiskGiB += hypervisor.FreeDiskGiB()
		body.CurrentWorkload += hypervisor.CurrentWorkload
		body.RunningVMs += hypervisor.RunningVMs
		body.DiskAvailableLeast += hypervisor.DiskAvailableLeast
	}
	writeJSON(w, http.StatusOK, struct {
		Statistics hypervisorStatisticsBody `json:"hypervisor_statistics"`
	}{Statistics: body})
}

func (h handler) searchHypervisors(w http.ResponseWriter, r *http.Request, scope requestScope) {
	h.searchHypervisorsByPattern(w, r, scope, "os_compute_api:os-hypervisors:search", false)
}

func (h handler) listHypervisorServers(w http.ResponseWriter, r *http.Request, scope requestScope) {
	h.searchHypervisorsByPattern(w, r, scope, "os_compute_api:os-hypervisors:servers", true)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L443-L538
func (h handler) searchHypervisorsByPattern(
	w http.ResponseWriter, r *http.Request, scope requestScope, rule string, servers bool,
) {
	if scope.version.atLeast(hypervisorUUIDMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	if !h.authorize(w, scope, rule, policy.Target{}) {
		return
	}
	pattern := pathParam(r, "hypervisorID")
	hypervisors, err := h.service.ListHypervisors(appcompute.HypervisorQuery{Pattern: &pattern})
	if err != nil {
		writeFault(w, http.StatusNotFound, "itemNotFound", "No hypervisor matching '"+pattern+"' could be found.")
		return
	}
	view := hypervisorView{version: scope.version, servers: servers}
	response := struct {
		Hypervisors []hypervisorBody `json:"hypervisors"`
	}{Hypervisors: make([]hypervisorBody, len(hypervisors))}
	for i, hypervisor := range hypervisors {
		response.Hypervisors[i] = describeHypervisor(hypervisor, view)
	}
	writeJSON(w, http.StatusOK, response)
}
