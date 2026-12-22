package compute

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	maxUserData                 = 65535
	createTagsMicroversion      = 52
	requestedDestinationVersion = 74
)

var fqdnPattern = regexp.MustCompile(`^[a-zA-Z0-9-._]*$`)

var novaBooleanStrings = []string{
	"True", "TRUE", "true", "1", "ON", "On", "on", "YES", "Yes", "yes",
	"False", "FALSE", "false", "0", "OFF", "Off", "off", "NO", "No", "no",
}

var schedulerHintFields = []string{"os:scheduler_hints", "OS-SCH-HNT:scheduler_hints"}

var supportedCreateFields = []string{
	"name", "imageRef", "flavorRef", "adminPass", "metadata", "networks", "key_name",
	"security_groups", "OS-DCF:diskConfig", "user_data", "min_count", "max_count", blockDeviceField,
	"availability_zone", legacyBlockDeviceField,
	"return_reservation_id",
	"config_drive", accessIPv4Field, accessIPv6Field,
}

type createdServerBody struct {
	ID             string            `json:"id"`
	Links          []resourceLink    `json:"links"`
	DiskConfig     string            `json:"OS-DCF:diskConfig"`
	SecurityGroups []json.RawMessage `json:"security_groups"`
	AdminPass      string            `json:"adminPass"`
}

type badCreateRequest string

func (e badCreateRequest) Error() string { return string(e) }

func (h handler) createServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "server create")
	if !ok {
		return
	}
	request, err := parseServerCreate(data, scope.version)
	if errors.Is(err, errIncompletePersonality) {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the server.")
		return
	}
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	spec, securityGroups := request.spec, request.securityGroups
	target := policy.Target{"project_id": scope.projectID, "user_id": scope.userID, "availability_zone": nil}
	if spec.Zone != "" {
		target["availability_zone"] = spec.Zone
	}
	if !h.authorize(w, scope, "os_compute_api:servers:create", target) {
		return
	}
	if len(spec.TrustedCerts) > 0 && !h.authorize(w, scope, "os_compute_api:servers:create:trusted_certs", target) {
		return
	}
	if spec.Zone, spec.ForcedHost, spec.ForcedNode, err = parseForcedDestination(spec.Zone); err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	forced := spec.Forced()
	if forced && !h.authorize(w, scope, "os_compute_api:servers:create:forced_host", target) {
		return
	}
	requested := spec.Host != "" || spec.HypervisorHostname != ""
	if requested && !h.authorize(w, scope, "compute:servers:create:requested_destination", target) {
		return
	}
	if requested && forced {
		writeFault(w, http.StatusBadRequest, "badRequest", "One mechanism with host and/or "+
			"hypervisor_hostname and another mechanism with zone:host:node are mutually exclusive.")
		return
	}
	spec.LegacyBlockDevices = request.legacyBlockDevices
	if len(spec.LegacyBlockDevices) > 0 && len(request.blockDevices) > 0 {
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Using different block_device_mapping syntaxes is not allowed in the same request.")
		return
	}
	if spec.BlockDevices, err = requestedBlockDevices(request.blockDevices, request.imageRef); err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	mapped := len(spec.BlockDevices) > 0 || len(spec.LegacyBlockDevices) > 0
	if mapped && !h.authorize(w, scope, "os_compute_api:servers:create:attach_volume", target) {
		return
	}
	if request.imageRef == "" && !mapped {
		writeFault(w, http.StatusBadRequest, "badRequest", "Missing imageRef attribute")
		return
	}
	spec.ImageID = request.imageRef
	if spec.Networks, err = requestedNetworks(request.networks); err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	attachNetwork := len(spec.Networks) > 0 || spec.Allocation == appcompute.NetworkAllocationAuto
	if attachNetwork && !h.authorize(w, scope, "os_compute_api:servers:create:attach_network", target) {
		return
	}
	created, err := h.servers.Create(scope.actionRequest(), spec)
	if err != nil {
		writeCreateError(w, err)
		return
	}

	if request.returnReservationID {
		writeJSON(w, http.StatusAccepted, struct {
			ReservationID string `json:"reservation_id"`
		}{ReservationID: appcompute.ReservationID(created.Server)})
		return
	}

	links := h.serverLinks(r, created.Server.ID, computeProjectPath(scope.pathProject))
	body := createdServerBody{
		ID:             created.Server.ID,
		Links:          links,
		DiskConfig:     "MANUAL",
		SecurityGroups: securityGroups,
		AdminPass:      created.AdminPass,
	}
	if created.Server.AutoDiskConfig {
		body.DiskConfig = "AUTO"
	}
	w.Header().Set("Location", links[0].Href)
	writeJSON(w, http.StatusAccepted, struct {
		Server createdServerBody `json:"server"`
	}{Server: body})
}

func writeCreateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appcompute.ErrSecurityGroupAmbiguous), errors.Is(err, appcompute.ErrNetworkAmbiguous),
		errors.Is(err, appcompute.ErrPortInUse):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerMetadataQuota), errors.Is(err, appcompute.ErrServerGroupMemberQuota),
		errors.Is(err, appcompute.ErrQuotaExceeded), errors.Is(err, appcompute.ErrZeroDiskFlavor),
		errors.Is(err, appcompute.ErrPortLimitExceeded), errors.Is(err, appcompute.ErrPersonalityQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, new(*appcompute.CreateError)):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the server.")
	}
}

func (h handler) deleteServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:delete")
	if !allowed {
		return
	}
	err := h.servers.Delete(scope.actionRequest(), pathParam(r, "serverID"))
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrServerLocked):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to delete the server.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusNoContent)
	}
}

type serverCreateRequest struct {
	spec           appcompute.ServerCreate
	securityGroups []json.RawMessage
	imageRef       string
	networks       []networkItem
	blockDevices   []blockDeviceItem

	returnReservationID bool
	legacyBlockDevices  []appcompute.LegacyBlockDevice
}

// parseServerCreate applies the v2.1 create schema. Nova checks imageRef,
// block devices, and networks after the create policy.
func parseServerCreate(data []byte, version microversion) (serverCreateRequest, error) {
	envelope, err := readUniqueObject(data)
	if err != nil || !utf8.Valid(data) {
		return serverCreateRequest{}, badCreateRequest("Expected a JSON object with a server object.")
	}
	for key := range envelope {
		if key != "server" && !slices.Contains(schedulerHintFields, key) {
			return serverCreateRequest{}, badCreateRequest("Additional properties are not allowed ('" + key +
				"' was unexpected).")
		}
	}
	groupID, err := parseSchedulerHints(envelope)
	if err != nil {
		return serverCreateRequest{}, err
	}
	fields, err := readUniqueObject(envelope["server"])
	if err != nil {
		return serverCreateRequest{}, badCreateRequest("Expected a JSON object with a server object.")
	}
	for key := range fields {
		if !slices.Contains(supportedCreateFields, key) && !versionedCreateField(key, version) {
			return serverCreateRequest{}, badCreateRequest("Additional properties are not allowed ('" + key +
				"' was unexpected).")
		}
	}

	spec := appcompute.ServerCreate{GroupID: groupID}
	if spec.Name, err = parseNameField(fields, "name", true); err != nil {
		return serverCreateRequest{}, err
	}
	if version.atLeast(19) {
		if value, ok := fields["description"]; ok {
			description, valid := parseDescription(value)
			if !valid {
				return serverCreateRequest{}, badCreateRequest("Invalid input for field 'description'.")
			}
			spec.Description = description
		}
	} else {
		name := spec.Name
		spec.Description = &name
	}
	if spec.FlavorID, err = parseFlavorRef(fields["flavorRef"]); err != nil {
		return serverCreateRequest{}, err
	}
	imageRef, err := parseImageRef(fields["imageRef"])
	if err != nil {
		return serverCreateRequest{}, err
	}
	if raw, ok := fields["adminPass"]; ok && json.Unmarshal(raw, &spec.AdminPass) != nil {
		return serverCreateRequest{}, badCreateRequest("Invalid input for field 'adminPass'.")
	}
	if raw, ok := fields["metadata"]; ok {
		if spec.Metadata, err = parseMetadataObject(raw); err != nil {
			return serverCreateRequest{}, badCreateRequest("Invalid input for field 'metadata'.")
		}
	}
	if spec.KeyName, err = parseNameField(fields, "key_name", false); err != nil {
		return serverCreateRequest{}, err
	}
	if spec.Zone, err = parseNameField(fields, "availability_zone", false); err != nil {
		return serverCreateRequest{}, err
	}
	if spec.Host, err = parseDestinationField(fields, "host"); err != nil {
		return serverCreateRequest{}, err
	}
	if spec.HypervisorHostname, err = parseDestinationField(fields, "hypervisor_hostname"); err != nil {
		return serverCreateRequest{}, err
	}
	securityGroups, err := parseSecurityGroups(fields["security_groups"], &spec)
	if err != nil {
		return serverCreateRequest{}, err
	}
	if raw, ok := fields["OS-DCF:diskConfig"]; ok {
		var diskConfig string
		if json.Unmarshal(raw, &diskConfig) != nil || (diskConfig != "AUTO" && diskConfig != "MANUAL") {
			return serverCreateRequest{}, badCreateRequest("Invalid input for field 'OS-DCF:diskConfig'.")
		}
		spec.AutoDiskConfig = diskConfig == "AUTO"
	}
	if spec.UserData, err = checkUserData(fields["user_data"]); err != nil {
		return serverCreateRequest{}, err
	}
	hostname, err := parseHostname(fields["hostname"], version)
	if err != nil {
		return serverCreateRequest{}, badCreateRequest(err.Error())
	}
	spec.Hostname = hostname
	if spec.MinCount, spec.MaxCount, err = parseCounts(fields["min_count"], fields["max_count"]); err != nil {
		return serverCreateRequest{}, err
	}
	if spec.Tags, err = parseCreateTags(fields["tags"]); err != nil {
		return serverCreateRequest{}, err
	}
	if raw, ok := fields[trustedCertsField]; ok {
		if spec.TrustedCerts, err = parseTrustedCerts(raw); err != nil {
			return serverCreateRequest{}, err
		}
	}
	if spec.ConfigDrive, err = parseConfigDrive(fields["config_drive"]); err != nil {
		return serverCreateRequest{}, err
	}
	ipv4, ipv6, err := parseAccessIPs(fields)
	if err != nil {
		return serverCreateRequest{}, err
	}
	if ipv4 != nil {
		spec.AccessIPv4 = *ipv4
	}
	if ipv6 != nil {
		spec.AccessIPv6 = *ipv6
	}
	if spec.InjectedFiles, err = parsePersonality(fields); err != nil {
		return serverCreateRequest{}, err
	}
	networks, err := parseNetworks(fields, version, &spec)
	if err != nil {
		return serverCreateRequest{}, err
	}
	blockDevices, err := parseBlockDeviceItems(fields[blockDeviceField], version)
	if err != nil {
		return serverCreateRequest{}, err
	}

	returnReservationID, err := parseReturnReservationID(fields["return_reservation_id"])
	if err != nil {
		return serverCreateRequest{}, err
	}
	legacyBlockDevices, err := parseLegacyBlockDevices(fields[legacyBlockDeviceField])
	if err != nil {
		return serverCreateRequest{}, err
	}

	return serverCreateRequest{
		spec: spec, securityGroups: securityGroups, imageRef: imageRef, networks: networks, blockDevices: blockDevices,
		returnReservationID: returnReservationID,
		legacyBlockDevices:  legacyBlockDevices,
	}, nil
}

func versionedCreateField(key string, version microversion) bool {
	switch key {
	case "description":
		return version.atLeast(19)
	case "tags":
		return version.atLeast(createTagsMicroversion)
	case trustedCertsField:
		return version.atLeast(trustedCertsMicroversion)
	case "host", "hypervisor_hostname":
		return version.atLeast(requestedDestinationVersion)
	case "hostname":
		return version.atLeast(hostnameMicroversion)
	case personalityField:
		return !version.atLeast(personalityMicroversion)
	}
	return false
}

// parseForcedDestination splits the zone:host, zone:host:node, and zone::node
// forms. A nil host means that no host position was given.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L653-L681
func parseForcedDestination(value string) (zone string, host *string, node string, err error) {
	parts := strings.Split(value, ":")
	switch {
	case len(parts) == 1:
		return value, nil, "", nil
	case len(parts) == 2:
		return parts[0], &parts[1], "", nil
	case len(parts) == 3 && strings.Contains(value, "::"):
		zone, node, _ = strings.Cut(value, "::")
		return zone, nil, node, nil
	case len(parts) == 3:
		return parts[0], &parts[1], parts[2], nil
	}
	return "", nil, "", badCreateRequest("Invalid input received: Unable to parse availability_zone")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L268-L278
func parseDestinationField(fields map[string]json.RawMessage, field string) (string, error) {
	raw, ok := fields[field]
	if !ok {
		return "", nil
	}
	value, valid := jsonString(raw)
	if !valid || value == "" || utf8.RuneCountInString(value) > 255 || !fqdnPattern.MatchString(value) {
		return "", badCreateRequest("Invalid input for field '" + field + "'.")
	}
	return value, nil
}

func parseCreateTags(raw json.RawMessage) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var tags []string
	if json.Unmarshal(raw, &tags) != nil || tags == nil || len(tags) > domaincompute.MaxServerTags {
		return nil, badCreateRequest("Invalid input for field 'tags'.")
	}
	for _, tag := range tags {
		if !domaincompute.ValidTag(tag) {
			return nil, badCreateRequest("Invalid input for field 'tags'.")
		}
	}
	return tags, nil
}

func parseNameField(fields map[string]json.RawMessage, field string, required bool) (string, error) {
	raw, ok := fields[field]
	if !ok {
		if required {
			return "", badCreateRequest("'" + field + "' is a required property.")
		}
		return "", nil
	}
	var name string
	if json.Unmarshal(raw, &name) != nil || !validServerName(name) {
		return "", badCreateRequest("Invalid input for field '" + field + "'.")
	}
	return name, nil
}

func parseFlavorRef(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", badCreateRequest("'flavorRef' is a required property.")
	}
	var ref string
	if json.Unmarshal(raw, &ref) != nil {
		var number json.Number
		if json.Unmarshal(raw, &number) != nil {
			return "", badCreateRequest("Invalid input for field 'flavorRef'.")
		}
		if _, err := strconv.ParseInt(number.String(), 10, 64); err != nil {
			return "", badCreateRequest("Invalid input for field 'flavorRef'.")
		}
		ref = number.String()
	}
	if ref == "" {
		return "", badCreateRequest("Invalid input for field 'flavorRef'.")
	}
	parsed, err := url.Parse(ref)
	path := ref
	if err == nil {
		path = parsed.Path
	}
	return path[strings.LastIndex(path, "/")+1:], nil
}

func parseImageRef(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", nil
	}
	var ref string
	if json.Unmarshal(raw, &ref) != nil || (ref != "" && !isUUIDLike(ref)) {
		return "", badCreateRequest("Invalid input for field 'imageRef'.")
	}
	return ref, nil
}

func parseSecurityGroups(raw json.RawMessage, spec *appcompute.ServerCreate) ([]json.RawMessage, error) {
	if raw == nil {
		return []json.RawMessage{json.RawMessage(`{"name":"default"}`)}, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, badCreateRequest("Invalid input for field 'security_groups'.")
	}
	for _, item := range items {
		group, err := readUniqueObject(item)
		if err != nil || len(group) > 1 || (len(group) == 1 && group["name"] == nil) {
			return nil, badCreateRequest("Invalid input for field 'security_groups'.")
		}
		name, err := parseNameField(group, "name", false)
		if err != nil {
			return nil, badCreateRequest("Invalid input for field 'security_groups'.")
		}
		if name != "" && !slices.Contains(spec.SecurityGroups, name) {
			spec.SecurityGroups = append(spec.SecurityGroups, name)
		}
	}
	return items, nil
}

func checkUserData(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	var userData string
	if json.Unmarshal(raw, &userData) != nil || len(userData) > maxUserData {
		return nil, badCreateRequest("Invalid input for field 'user_data'.")
	}
	if _, err := base64.StdEncoding.DecodeString(userData); err != nil {
		return nil, badCreateRequest("Invalid input for field 'user_data'.")
	}
	if string(raw) == "null" {
		return nil, nil
	}
	return &userData, nil
}

func parseCounts(minRaw, maxRaw json.RawMessage) (int, int, error) {
	minCount, err := parsePositiveInteger(minRaw, "min_count")
	if err != nil {
		return 0, 0, err
	}
	maxCount, err := parsePositiveInteger(maxRaw, "max_count")
	if err != nil {
		return 0, 0, err
	}
	if maxRaw == nil {
		maxCount = minCount
	}
	if minCount > maxCount {
		return 0, 0, badCreateRequest("min_count must be <= max_count")
	}
	return int(min(minCount, math.MaxInt32)), int(min(maxCount, math.MaxInt32)), nil
}

// parseReturnReservationID follows Nova's truthiness test, under which every
// accepted string requests the reservation ID.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L911-L913
func parseReturnReservationID(raw json.RawMessage) (bool, error) {
	if raw == nil {
		return false, nil
	}
	flag, text, valid := parseNovaBoolean(raw)
	if !valid {
		return false, badCreateRequest("Invalid input for field 'return_reservation_id'.")
	}
	return flag || text != "", nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L707-L720
func parseConfigDrive(raw json.RawMessage) (bool, error) {
	if raw == nil {
		return false, nil
	}
	flag, text, valid := parseNovaBoolean(raw)
	if !valid {
		return false, badCreateRequest("Invalid input for field 'config_drive'.")
	}
	enabled, _ := strictBoolean(text)
	return flag || enabled, nil
}

// parseNovaBoolean reads a value of Nova's boolean schema, returning the JSON
// boolean or the accepted string.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L206-L212
func parseNovaBoolean(raw json.RawMessage) (flag bool, text string, valid bool) {
	if string(raw) != "null" && json.Unmarshal(raw, &flag) == nil {
		return flag, "", true
	}
	text, ok := jsonString(raw)
	if !ok || !slices.Contains(novaBooleanStrings, text) {
		return false, "", false
	}
	return false, text, true
}

func parsePositiveInteger(raw json.RawMessage, field string) (int64, error) {
	if raw == nil {
		return 1, nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var number json.Number
		if json.Unmarshal(raw, &number) != nil {
			return 0, badCreateRequest("Invalid input for field '" + field + "'.")
		}
		text = number.String()
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 1 || strings.ContainsAny(text, "+-") {
		return 0, badCreateRequest("Invalid input for field '" + field + "'.")
	}
	return value, nil
}

type networkItem struct {
	uuid    *string
	port    *string
	fixedIP *netip.Addr
	tag     *string
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L250-L326
func parseNetworks(
	fields map[string]json.RawMessage, version microversion, spec *appcompute.ServerCreate,
) ([]networkItem, error) {
	raw, present := fields["networks"]
	if !version.atLeast(37) {
		return parseNetworkItems(raw, version)
	}
	if !present {
		return nil, badCreateRequest("'networks' is a required property.")
	}
	var allocation string
	if json.Unmarshal(raw, &allocation) == nil {
		switch allocation {
		case "auto":
			spec.Allocation = appcompute.NetworkAllocationAuto
		case "none":
			spec.Allocation = appcompute.NetworkAllocationNone
		default:
			return nil, badCreateRequest("Invalid input for field 'networks'.")
		}
		return nil, nil
	}
	return parseNetworkItems(raw, version)
}

func parseNetworkItems(raw json.RawMessage, version microversion) ([]networkItem, error) {
	if raw == nil {
		return nil, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, badCreateRequest("Invalid input for field 'networks'.")
	}
	taggable := version.atLeast(32) && !version.atLeast(37) || version.atLeast(42)
	networks := make([]networkItem, 0, len(items))
	for _, item := range items {
		fields, err := readUniqueObject(item)
		if err != nil {
			return nil, badCreateRequest("Invalid input for field 'networks'.")
		}
		var network networkItem
		for key, value := range fields {
			var text *string
			if json.Unmarshal(value, &text) != nil {
				return nil, badCreateRequest("Invalid input for field 'networks'.")
			}
			switch {
			case key == "uuid" && text != nil && (!version.atLeast(37) || isUUIDLike(*text)):
				network.uuid = text
			case key == "tag" && taggable && text != nil && domaincompute.ValidTag(*text):
				network.tag = text
			case key == "port" && (text == nil || isUUIDLike(*text)):
				network.port = text
			case key == "fixed_ip" && text != nil:
				address, err := netip.ParseAddr(*text)
				if err != nil || address.Zone() != "" {
					return nil, badCreateRequest("Invalid input for field 'networks'.")
				}
				network.fixedIP = &address
			default:
				return nil, badCreateRequest("Invalid input for field 'networks'.")
			}
		}
		networks = append(networks, network)
	}
	return networks, nil
}

func requestedNetworks(items []networkItem) ([]appcompute.NetworkRequest, error) {
	if items == nil {
		return nil, nil
	}
	requests := make([]appcompute.NetworkRequest, 0, len(items))
	var ports []string
	for _, item := range items {
		if item.port != nil && *item.port != "" {
			port := *item.port
			if slices.Contains(ports, port) {
				return nil, badCreateRequest("Port ID '" + port +
					"' was specified twice: you cannot attach a port multiple times.")
			}
			if item.fixedIP != nil {
				return nil, badCreateRequest("Specified Fixed IP '" + item.fixedIP.String() +
					"' cannot be used with port '" + port + "': the two cannot be specified together.")
			}
			ports = append(ports, port)
			requests = append(requests, appcompute.NetworkRequest{PortID: port, Tag: item.tag})
			continue
		}
		if item.uuid == nil {
			return nil, badCreateRequest("Bad network format: missing 'uuid'")
		}
		if !isUUIDLike(*item.uuid) {
			return nil, badCreateRequest("Bad networks format: network uuid is not in proper format (" +
				*item.uuid + ")")
		}
		requests = append(requests, appcompute.NetworkRequest{
			NetworkID: *item.uuid, FixedIP: item.fixedIP, Tag: item.tag,
		})
	}
	return requests, nil
}

// isUUIDLike follows oslo.utils, which ignores case, hyphens, braces, and URN prefixes.
func isUUIDLike(value string) bool {
	normalized := strings.NewReplacer("urn:", "", "uuid:", "", "-", "").Replace(value)
	normalized = strings.Trim(normalized, "{}")
	if len(normalized) != 32 {
		return false
	}
	for _, char := range normalized {
		if !strings.ContainsRune("0123456789abcdefABCDEF", char) {
			return false
		}
	}
	return true
}

func parseSchedulerHints(envelope map[string]json.RawMessage) (string, error) {
	groups := make(map[string]string, len(schedulerHintFields))
	for _, field := range schedulerHintFields {
		raw, ok := envelope[field]
		if !ok {
			continue
		}
		hints, err := readUniqueObject(raw)
		if err != nil {
			return "", badCreateRequest("Invalid input for field '" + field + "'.")
		}
		for key, value := range hints {
			if key != "group" {
				return "", badCreateRequest("The scheduler hint '" + key + "' is not supported.")
			}
			if len(value) == 0 || value[0] != '"' {
				return "", badCreateRequest("The scheduler hint 'group' must be a single server group ID.")
			}
			var group string
			if json.Unmarshal(value, &group) != nil || !isUUIDLike(group) {
				return "", badCreateRequest("Invalid input for field 'group'.")
			}
			groups[field] = group
		}
	}
	if _, ok := envelope[schedulerHintFields[0]]; ok {
		return groups[schedulerHintFields[0]], nil
	}
	return groups[schedulerHintFields[1]], nil
}
