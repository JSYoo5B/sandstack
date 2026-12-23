package compute

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	computeRoot   = "/compute"
	isoTimeLayout = "2006-01-02T15:04:05Z"
	usageLayout   = "2006-01-02T15:04:05.000000"
)

const (
	extendedAttributesRule  = "os_compute_api:os-extended-server-attributes"
	hostStatusRule          = "os_compute_api:servers:show:host_status"
	flavorExtraSpecsRule    = "os_compute_api:servers:show:flavor-extra-specs"
	embeddedFlavorVersion   = 47
	serverGroupsViewVersion = 71
)

type serverResponse struct {
	Server any `json:"server"`
}

type serverBody struct {
	serverCore
	AvailabilityZone string              `json:"OS-EXT-AZ:availability_zone"`
	ConfigDrive      string              `json:"config_drive"`
	LaunchedAt       *string             `json:"OS-SRV-USG:launched_at"`
	TerminatedAt     *string             `json:"OS-SRV-USG:terminated_at"`
	KeyName          *string             `json:"key_name"`
	SecurityGroups   []securityGroupName `json:"security_groups,omitempty"`
	VMState          string              `json:"OS-EXT-STS:vm_state"`
	PowerState       int                 `json:"OS-EXT-STS:power_state"`
	TaskState        *string             `json:"OS-EXT-STS:task_state"`
	Volumes          []attachedVolume    `json:"os-extended-volumes:volumes_attached"`
}

type serverCore struct {
	ID         string                     `json:"id"`
	Name       string                     `json:"name"`
	ProjectID  string                     `json:"tenant_id"`
	UserID     string                     `json:"user_id"`
	Created    string                     `json:"created"`
	Updated    string                     `json:"updated"`
	Status     string                     `json:"status"`
	Progress   *int                       `json:"progress,omitempty"`
	HostID     string                     `json:"hostId"`
	AccessIPv4 string                     `json:"accessIPv4"`
	AccessIPv6 string                     `json:"accessIPv6"`
	DiskConfig string                     `json:"OS-DCF:diskConfig"`
	Fault      *instanceFault             `json:"fault,omitempty"`
	Links      []resourceLink             `json:"links"`
	Flavor     any                        `json:"flavor"`
	Image      any                        `json:"image"`
	Metadata   map[string]string          `json:"metadata"`
	Addresses  map[string][]serverAddress `json:"addresses"`
}

type securityGroupName struct {
	Name string `json:"name"`
}

type serverAddress struct {
	Version int    `json:"version"`
	Address string `json:"addr"`
	Type    string `json:"OS-EXT-IPS:type,omitempty"`
	MAC     string `json:"OS-EXT-IPS-MAC:mac_addr,omitempty"`
}

type attachedVolume struct {
	ID                  string `json:"id"`
	DeleteOnTermination *bool  `json:"delete_on_termination,omitempty"`
}

type instanceFault struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Created string `json:"created"`
	Details string `json:"details,omitempty"`
}

type resourceLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

type resourceRef struct {
	ID    string         `json:"id"`
	Links []resourceLink `json:"links"`
}

type embeddedFlavor struct {
	VCPUs        int                `json:"vcpus"`
	RAM          int                `json:"ram"`
	Disk         int                `json:"disk"`
	Ephemeral    int                `json:"ephemeral"`
	Swap         int                `json:"swap"`
	OriginalName string             `json:"original_name"`
	ExtraSpecs   *map[string]string `json:"extra_specs,omitempty"`
}

func (h handler) showServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:show")
	if !allowed {
		return
	}
	server, err := h.servers.Get(scope.projectID, pathParam(r, "serverID"))
	if errors.Is(err, appcompute.ErrDetailUnavailable) {
		writeFault(w, http.StatusServiceUnavailable, "serviceUnavailable",
			"Server details are temporarily unavailable.")
		return
	}
	if errors.Is(err, appcompute.ErrServerNotFound) {
		writeServerNotFound(w, r)
		return
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the server.")
		return
	}

	view := h.fullView(scope, server.ProjectID)
	writeJSON(w, http.StatusOK, serverResponse{Server: h.detailedServer(r, server, scope.pathProject, view)})
}

func (h handler) fullView(scope requestScope, projectID string) serverView {
	target := policy.Target{"project_id": projectID}
	view := h.memberView(scope, projectID)
	view.extended = h.policy.Authorize(extendedAttributesRule, scope.credentials, target) == nil
	view.hostStatus = h.policy.Authorize(hostStatusRule, scope.credentials, target) == nil
	return view
}

type serverView struct {
	version          microversion
	extended         bool
	hostStatus       bool
	flavorExtraSpecs bool
	serverGroups     bool
	rebuilding       bool
	admin            bool
}

func (h handler) memberView(scope requestScope, projectID string) serverView {
	view := h.serverView(scope, projectID)
	view.serverGroups = scope.version.atLeast(serverGroupsViewVersion)
	return view
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L271-L278
func (h handler) serverView(scope requestScope, projectID string) serverView {
	view := serverView{version: scope.version, admin: scope.admin}
	if !scope.version.atLeast(embeddedFlavorVersion) {
		return view
	}
	var target policy.Target
	if projectID != "" {
		target = policy.Target{"project_id": projectID}
	}
	view.flavorExtraSpecs = h.policy.Authorize(flavorExtraSpecsRule, scope.credentials, target) == nil
	return view
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L388
func (h handler) detailedServer(
	r *http.Request, server appcompute.ServerDetail, pathProject string, view serverView,
	extra ...viewField,
) any {
	body := h.serverBody(r, server, pathProject, view)
	if view.rebuilding {
		progress := 0
		taskState := "rebuilding"
		body.Status = "REBUILD"
		body.Progress = &progress
		body.TaskState = &taskState
	}
	if view.version.atLeast(3) {
		for i := range body.Volumes {
			deleteOnTermination := server.BootVolume != nil && server.BootVolume.VolumeID == body.Volumes[i].ID &&
				server.BootVolume.DeleteOnTermination
			for _, mapping := range server.AttachedVolumes {
				if mapping.VolumeID == body.Volumes[i].ID {
					deleteOnTermination = mapping.DeleteOnTermination
				}
			}
			body.Volumes[i].DeleteOnTermination = &deleteOnTermination
		}
	}
	var fields []viewField
	if view.extended {
		fields = hostFields(server)
	}
	if view.extended && view.version.atLeast(3) {
		fields = append(fields, extendedFields(server, view)...)
	} else if view.version.atLeast(hostnameMicroversion) {
		fields = append(fields, viewField{key: "OS-EXT-SRV-ATTR:hostname", value: appcompute.Hostname(server.Server)})
	}
	fields = append(fields, mutationFields(server, view)...)
	if view.hostStatus && view.version.atLeast(16) {
		fields = append(fields, viewField{key: "host_status", value: h.service.HostStatus(server.Server)})
	}
	fields = append(fields, extra...)
	return versionedView(body, fields)
}

func (h handler) serverBody(
	r *http.Request, server appcompute.ServerDetail, pathProject string, view serverView,
) serverBody {
	volumes := make([]attachedVolume, len(server.AttachedVolumeIDs))
	for i, volumeID := range server.AttachedVolumeIDs {
		volumes[i] = attachedVolume{ID: volumeID}
	}
	vmState, powerState, taskState := appcompute.ServerStates(server.Server)
	body := serverBody{
		serverCore:       h.serverCore(r, server, pathProject, view),
		AvailabilityZone: server.AvailabilityZone,
		VMState:          vmState,
		PowerState:       powerState,
		TaskState:        taskState,
		Volumes:          volumes,
	}
	if !server.LaunchedAt.IsZero() {
		launchedAt := server.LaunchedAt.UTC().Format(usageLayout)
		body.LaunchedAt = &launchedAt
	}
	if !server.TerminatedAt.IsZero() {
		terminatedAt := server.TerminatedAt.UTC().Format(usageLayout)
		body.TerminatedAt = &terminatedAt
	}
	if server.Status() != domaincompute.StatusBuild {
		body.Addresses = serverAddresses(server.Networks, true)
	}
	if server.ConfigDrive {
		body.ConfigDrive = "True"
	}
	if server.KeyName != "" {
		keyName := server.KeyName
		body.KeyName = &keyName
	}
	for _, name := range server.SecurityGroups {
		body.SecurityGroups = append(body.SecurityGroups, securityGroupName{Name: name})
	}
	return body
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L40-L60
func serverStatus(status domaincompute.Status, taskState string) string {
	if status == domaincompute.StatusActive {
		switch taskState {
		case "updating_password":
			return "PASSWORD"
		}
	}
	return strings.ToUpper(string(status))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L50-L57
func showsProgress(status string) bool {
	switch status {
	case "ACTIVE", "BUILD", "REBUILD", "RESIZE", "VERIFY_RESIZE", "MIGRATING":
		return true
	}
	return false
}

func (h handler) serverCore(
	r *http.Request, server appcompute.ServerDetail, pathProject string, view serverView,
) serverCore {
	projectPath := computeProjectPath(pathProject)
	bookmark := computeRoot + projectPath
	status := server.Status()
	metadata := server.Metadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	body := serverCore{
		AccessIPv4: server.AccessIPv4,
		AccessIPv6: server.AccessIPv6,
		ID:         server.ID,
		Name:       server.Name,
		ProjectID:  server.ProjectID,
		UserID:     server.UserID,
		Created:    server.CreatedAt.UTC().Format(isoTimeLayout),
		Updated:    server.UpdatedAt.UTC().Format(isoTimeLayout),
		Status:     serverStatus(status, server.TaskState),
		HostID:     hostID(server.Server),
		DiskConfig: "MANUAL",
		Links:      h.serverLinks(r, server.ID, projectPath),
		Flavor: resourceRef{
			ID: server.FlavorID,
			Links: []resourceLink{{
				Rel: "bookmark", Href: h.endpointURL(r, bookmark+"/flavors/"+server.FlavorID),
			}},
		},
		Image:     "",
		Metadata:  metadata,
		Addresses: map[string][]serverAddress{},
	}
	if status != domaincompute.StatusBuild {
		body.Addresses = serverAddresses(server.Networks, false)
	}
	if view.version.atLeast(embeddedFlavorVersion) {
		body.Flavor = describeEmbeddedFlavor(server.Flavor, view.flavorExtraSpecs)
	}
	if server.ImageID != "" {
		image := resourceRef{
			ID: server.ImageID,
			Links: []resourceLink{{
				Rel: "bookmark", Href: h.endpointURL(r, bookmark+"/images/"+server.ImageID),
			}},
		}
		body.Image = image
		if view.version.atLeast(imagePropertiesVersion) {
			body.Image = serverImage{resourceRef: image, Properties: embeddedImageProperties(server.ImageMeta)}
		}
	}
	if status == domaincompute.StatusError || status == domaincompute.StatusDeleted {
		body.Fault = describeFault(server.LatestFault(), view.admin)
	}
	if server.AutoDiskConfig {
		body.DiskConfig = "AUTO"
	}
	if showsProgress(body.Status) {
		progress := 0
		body.Progress = &progress
	}
	return body
}

// Nova records a traceback only for code 500 and shows it to administrators.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L701-L725
func describeFault(fault *domaincompute.Fault, admin bool) *instanceFault {
	if fault == nil {
		return nil
	}
	body := &instanceFault{
		Code:    fault.Code,
		Message: fault.Message,
		Created: fault.CreatedAt.UTC().Format(isoTimeLayout),
	}
	if admin && fault.Code == http.StatusInternalServerError && fault.Exception != "" {
		body.Details = "Traceback (most recent call last):\nnova.exception." +
			fault.Exception + ": " + fault.Message + "\n"
	}
	return body
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L652-L663
func describeEmbeddedFlavor(flavor domaincompute.InstanceFlavor, extraSpecs bool) embeddedFlavor {
	body := embeddedFlavor{
		VCPUs:        flavor.VCPUs,
		RAM:          flavor.RAMMiB,
		Disk:         flavor.DiskGiB,
		Ephemeral:    flavor.EphemeralGiB,
		Swap:         flavor.SwapMiB,
		OriginalName: flavor.Name,
	}
	if extraSpecs {
		specs := flavor.ExtraSpecs
		if specs == nil {
			specs = map[string]string{}
		}
		body.ExtraSpecs = &specs
	}
	return body
}

func hostID(server domaincompute.Server) string {
	if !server.Placed {
		return ""
	}
	return hostIDOf(server.ProjectID)
}

func hostIDOf(projectID string) string {
	sum := sha256.Sum224([]byte(projectID + appcompute.ComputeHost))
	return hex.EncodeToString(sum[:])
}

func writeServerNotFound(w http.ResponseWriter, r *http.Request) {
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Instance "+pathParam(r, "serverID")+" could not be found.")
}

func computeProjectPath(projectID string) string {
	if projectID == "" {
		return ""
	}
	return "/" + projectID
}

func (h handler) serverLinks(r *http.Request, serverID, projectPath string) []resourceLink {
	resourcePath := projectPath + "/servers/" + serverID
	return []resourceLink{
		{Rel: "self", Href: h.endpointURL(r, Path+resourcePath)},
		{Rel: "bookmark", Href: h.endpointURL(r, computeRoot+resourcePath)},
	}
}

func serverAddresses(networks []appcompute.ServerNetwork, extended bool) map[string][]serverAddress {
	addresses := make(map[string][]serverAddress, len(networks))
	for _, network := range networks {
		entries := make([]serverAddress, len(network.Addresses))
		for i, address := range network.Addresses {
			entries[i] = serverAddress{Version: 4, Address: address.Address.String()}
			if address.Address.Is6() {
				entries[i].Version = 6
			}
			if extended {
				entries[i].Type = "fixed"
				entries[i].MAC = address.MAC
			}
			if extended && address.Floating {
				entries[i].Type = "floating"
			}
		}
		addresses[network.Label] = entries
	}
	return addresses
}
