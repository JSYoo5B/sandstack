package loadbalancer

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// Description names a provider or one of the settings it supports.
type Description struct {
	Name        string
	Description string
}

// enabledProviders are the providers of Octavia's default configuration.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/config.py#L80-L90
var enabledProviders = []Description{
	{Name: ProviderAmphora, Description: "The Octavia Amphora driver."},
	{Name: ProviderOctavia, Description: "Deprecated alias of the Octavia Amphora driver."},
}

// setting is one key of the metadata that the amphora driver accepts. Its kind
// is the JSON schema type, and values limits a string when it is not empty.
type setting struct {
	name        string
	kind        string
	description string
	values      []string
}

const (
	settingTopology      = "loadbalancer_topology"
	settingComputeFlavor = "compute_flavor"
	settingImageTag      = "amp_image_tag"
	settingDirectVIP     = "sriov_vip"
	settingDirectMembers = "allow_member_sriov"

	settingComputeZone       = "compute_zone"
	settingVolumeZone        = "volume_zone"
	settingManagementNetwork = "management_network"
	settingVIPNetworks       = "valid_vip_networks"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/flavor_schema.py
var flavorSettings = []setting{
	{
		name: settingTopology, kind: "string",
		description: "The load balancer topology. One of: SINGLE - One amphora per load balancer. " +
			"ACTIVE_STANDBY - Two amphora per load balancer.",
		values: []string{"ACTIVE_STANDBY", "SINGLE"},
	},
	{name: settingComputeFlavor, kind: "string", description: "The compute driver flavor ID."},
	{name: settingImageTag, kind: "string", description: "The amphora image tag."},
	{
		name: settingDirectVIP, kind: "boolean",
		description: "When true, the VIP port will be created using an SR-IOV VF port.",
	},
	{
		name: settingDirectMembers, kind: "boolean",
		description: "When true, users can request a member port be SR-IOV enabled at member creation time.",
	},
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/availability_zone_schema.py
var zoneSettings = []setting{
	{name: settingComputeZone, kind: "string", description: "The compute availability zone."},
	{name: settingVolumeZone, kind: "string", description: "The volume availability zone."},
	{
		name: settingManagementNetwork, kind: "string",
		description: "The management network ID for the amphora.",
	},
	{
		name: settingVIPNetworks, kind: "array",
		description: "List of network IDs that are allowed for VIP use. This overrides/replaces the list " +
			"of allowed networks configured in `octavia.conf`.",
	},
}

// ListProviders returns the enabled providers.
func (s *Service) ListProviders(caller Credentials) ([]Description, error) {
	if err := s.policy.authorize(caller, providerPolicy+actionGetAll, caller.ProjectID); err != nil {
		return nil, err
	}
	return slices.Clone(enabledProviders), nil
}

// ListCapabilities returns the settings a provider supports in the profiles of
// flavors or availability zones.
func (s *Service) ListCapabilities(caller Credentials, kind OfferingKind, provider string) ([]Description, error) {
	about := kind.describe()
	if err := s.policy.authorize(caller, about.capabilityPolicy+actionGetAll, caller.ProjectID); err != nil {
		return nil, err
	}
	if _, err := enabledProvider(provider); err != nil {
		return nil, err
	}
	capabilities := []Description{}
	for _, supported := range about.settings {
		capabilities = append(capabilities, Description{Name: supported.name, Description: supported.description})
	}
	return capabilities, nil
}

// enabledProvider returns the name of the driver that serves a provider.
// Octavia takes an empty name for the amphora provider.
func enabledProvider(name string) (string, error) {
	if name == "" {
		return ProviderAmphora, nil
	}
	if !slices.ContainsFunc(enabledProviders, func(known Description) bool { return known.Name == name }) {
		return "", refuse(KindInvalid, "Provider '%s' is not enabled.", name)
	}
	return name, nil
}

func decodeSettings(data string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON value")
	}
	return decoded, nil
}

// checkSettings validates profile data as the amphora driver does.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/v2/driver.py
func (s *Service) checkSettings(provider string, kind OfferingKind, decoded any) error {
	if complaint := schemaComplaint(kind.describe().settings, decoded); complaint != "" {
		return refuse(KindUnsupported, "Provider '%s' does not support a requested option: %s", provider, complaint)
	}
	given := decoded.(map[string]any)
	text := func(name string) string {
		value, _ := given[name].(string)
		return value
	}
	if id := text(settingComputeFlavor); id != "" && !s.hosting.HasComputeFlavor(id) {
		return driverError(provider, "Nova flavor %s not found.", id)
	}
	if tag := text(settingImageTag); tag != "" && !s.hosting.HasImageTag(tag) {
		return driverError(provider, "Failed to find an image with tag %s due to: "+
			"Failed to retrieve image with %s tag.", tag, tag)
	}
	if zone := text(settingComputeZone); zone != "" && !s.hosting.HasComputeZone(zone) {
		return driverError(provider, "Nova availability zone %s not found.", zone)
	}
	networks, _ := given[settingVIPNetworks].([]any)
	if management := text(settingManagementNetwork); management != "" {
		networks = append(slices.Clone(networks), management)
	}
	for _, network := range networks {
		id, ok := network.(string)
		if !ok {
			id = pythontext.ValueRepr(network)
		}
		if _, found := s.networking.Network(Viewer{Admin: true}, id); !found {
			return driverError(provider, "network not found (network id: %s).", id)
		}
	}
	return nil
}

// schemaComplaint words the first violation as Python's jsonschema does.
func schemaComplaint(settings []setting, decoded any) string {
	given, ok := decoded.(map[string]any)
	if !ok {
		return pythontext.ValueRepr(decoded) + " is not of type 'object'"
	}
	unknown := []string{}
	for name := range given {
		if !slices.ContainsFunc(settings, func(known setting) bool { return known.name == name }) {
			unknown = append(unknown, pythontext.Repr(name))
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		verb := "was"
		if len(unknown) > 1 {
			verb = "were"
		}
		return "Additional properties are not allowed (" + strings.Join(unknown, ", ") + " " + verb + " unexpected)"
	}
	for _, known := range settings {
		value, present := given[known.name]
		if !present {
			continue
		}
		var fits bool
		switch known.kind {
		case "string":
			_, fits = value.(string)
		case "boolean":
			_, fits = value.(bool)
		case "array":
			_, fits = value.([]any)
		}
		if !fits {
			return known.name + " " + pythontext.ValueRepr(value) + " is not of type '" + known.kind + "'"
		}
		if text, _ := value.(string); len(known.values) > 0 && !slices.Contains(known.values, text) {
			return known.name + " " + pythontext.Repr(text) + " is not one of ['" +
				strings.Join(known.values, "', '") + "']"
		}
	}
	return ""
}
