package compute

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	imageBlockDeviceProperty = "block_device_mapping"
	imageMappingsProperty    = "mappings"
)

var (
	ErrImageBlockDeviceFormat = errors.New("image block device mapping is invalid")

	errImageBlockDeviceData = errors.New("image block device property could not be read")

	imageBlockDeviceFields = []string{
		"source_type", "destination_type", "guest_format", "device_type", "disk_bus", "boot_index",
		"device_name", "delete_on_termination", "snapshot_id", "volume_id", "volume_size", "image_id",
		"no_device", "connection_info", "tag", "volume_type", "encrypted", "encryption_secret_uuid",
		"encryption_format", "encryption_options", "id", "instance_uuid", "attachment_id", "uuid",
		"created_at", "updated_at", "deleted_at", "deleted",
	}
	ephemeralName = regexp.MustCompile(`^ephemeral(\d|[1-9]\d+)$`)
)

func invalidImageBlockDevice(detail string) error {
	return createError(ErrImageBlockDeviceFormat, "Block Device Mapping is Invalid: %s", detail)
}

// transformBlockDevices converts legacy entries and adds the block devices of
// the booted image.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L954-L1067
func (s *Servers) transformBlockDevices(
	projectID string, flavor domain.Flavor, spec ServerCreate, source *bootSource,
) ([]BlockDevice, error) {
	metaImageID := cmp.Or(spec.ImageID, source.metaImageID)
	var image imagedomain.Image
	var defined []BlockDevice
	if metaImageID != "" {
		found, err := s.images.Get(projectID, metaImageID)
		if err == nil {
			image = found
			if defined, err = imageDefinedBlockDevices(image, flavor); err != nil {
				return nil, err
			}
		}
	}

	devices := spec.BlockDevices
	imageRoot := slices.ContainsFunc(defined, BlockDevice.boots)
	switch {
	case len(spec.LegacyBlockDevices) > 0:
		var err error
		devices, err = fromLegacyMapping(
			spec.LegacyBlockDevices, spec.ImageID, rootDeviceNameOf(image), imageRoot)
		if err != nil {
			return nil, err
		}
	case imageRoot:
		devices = slices.DeleteFunc(slices.Clone(devices), func(device BlockDevice) bool {
			return device.boots() && device.SourceType == BlockDeviceSourceImage
		})
	case len(devices) == 0 && len(defined) > 0:
		devices = []BlockDevice{imageRootDevice(spec.ImageID)}
	}
	if len(defined) == 0 && len(spec.LegacyBlockDevices) == 0 {
		return devices, nil
	}
	devices = mergeBlockDevices(defined, devices)

	source.root = nil
	for i := range devices {
		if device := &devices[i]; device.boots() && device.onVolume() {
			source.root = device
			if spec.ImageID != "" {
				source.minDiskGiB = image.MinDiskGiB
			}
		}
	}
	return devices, nil
}

func imageRootDevice(imageID string) BlockDevice {
	boot := 0
	return BlockDevice{
		SourceType: BlockDeviceSourceImage, UUID: imageID, BootIndex: &boot, Local: true, DeleteOnTermination: true,
	}
}

func mergeBlockDevices(overridable, overriding []BlockDevice) []BlockDevice {
	names := map[string]bool{}
	for _, device := range overriding {
		if device.DeviceName != "" {
			names[prependDev(device.DeviceName)] = true
		}
	}
	merged := slices.Clone(overriding)
	for _, device := range overridable {
		if !names[prependDev(device.DeviceName)] {
			merged = append(merged, device)
		}
	}
	return merged
}

func prependDev(name string) string {
	if name == "" {
		return ""
	}
	return "/dev/" + strings.TrimPrefix(name, "/dev/")
}

func imageDefinedBlockDevices(image imagedomain.Image, flavor domain.Flavor) ([]BlockDevice, error) {
	var entries []map[string]any
	if encoded, ok := image.Properties[imageBlockDeviceProperty]; ok {
		if json.Unmarshal([]byte(encoded), &entries) != nil {
			return nil, errImageBlockDeviceData
		}
	}
	var devices []BlockDevice
	if image.Properties["bdm_v2"] == "" {
		legacy, err := imageLegacyBlockDevices(entries)
		if err != nil {
			return nil, err
		}
		if devices, err = fromLegacyMapping(legacy, "", rootDeviceNameOf(image), false); err != nil {
			return nil, err
		}
	} else {
		for _, entry := range entries {
			device, err := imageBlockDevice(entry)
			if err != nil {
				return nil, err
			}
			devices = append(devices, device)
		}
	}
	mapped, err := imageMappedDisks(image, flavor)
	if err != nil {
		return nil, err
	}
	return mergeBlockDevices(mapped, devices), nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1893-L1930
func imageMappedDisks(image imagedomain.Image, flavor domain.Flavor) ([]BlockDevice, error) {
	encoded, ok := image.Properties[imageMappingsProperty]
	if !ok {
		return nil, nil
	}
	var entries []struct {
		Virtual     *string `json:"virtual"`
		Device      *string `json:"device"`
		GuestFormat string  `json:"guest_format"`
	}
	if json.Unmarshal([]byte(encoded), &entries) != nil {
		return nil, errImageBlockDeviceData
	}
	var devices []BlockDevice
	for _, entry := range entries {
		if entry.Virtual == nil || entry.Device == nil {
			return nil, errImageBlockDeviceData
		}
		size, format := flavor.EphemeralGiB, entry.GuestFormat
		switch {
		case *entry.Virtual == "swap":
			size, format = flavor.SwapMiB, "swap"
		case !ephemeralName.MatchString(*entry.Virtual):
			continue
		}
		if size == 0 {
			continue
		}
		name := *entry.Device
		if !strings.HasPrefix(name, "/") {
			name = "/dev/" + name
		}
		boot := -1
		devices = append(devices, BlockDevice{
			SourceType: BlockDeviceSourceBlank, Local: true, VolumeSize: size, BootIndex: &boot,
			DeleteOnTermination: true, DeviceName: name,
			Hints: domain.DeviceHints{DeviceType: "disk", GuestFormat: format},
		})
	}
	return devices, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L93-L150
func imageBlockDevice(entry map[string]any) (BlockDevice, error) {
	var unknown []string
	for key := range entry {
		if !slices.Contains(imageBlockDeviceFields, key) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return BlockDevice{}, invalidImageBlockDevice("Following fields are invalid: " + strings.Join(unknown, " "))
	}

	device := BlockDevice{
		NoDevice:            truthy(entry["no_device"]),
		DeleteOnTermination: boolFromString(fmt.Sprint(entry["delete_on_termination"])),
		SourceType:          textValue(entry["source_type"]),
		VolumeType:          textValue(entry["volume_type"]),
		ImageID:             textValue(entry["image_id"]),
		SnapshotID:          textValue(entry["snapshot_id"]),
		VolumeID:            textValue(entry["volume_id"]),
		DeviceName:          textValue(entry["device_name"]),
		Hints: domain.DeviceHints{
			DiskBus: textValue(entry["disk_bus"]), DeviceType: textValue(entry["device_type"]),
			GuestFormat: textValue(entry["guest_format"]),
		},
	}
	if _, ok := entry["source_type"]; !ok && !device.NoDevice {
		return BlockDevice{}, invalidImageBlockDevice("Some required fields are missing")
	}
	if tag, ok := entry["tag"].(string); ok {
		device.Tag = &tag
	}
	if !device.NoDevice {
		if err := checkImageDeviceName(entry); err != nil {
			return BlockDevice{}, err
		}
	}
	device.DeviceName = prependDev(device.DeviceName)
	if value := entry["volume_size"]; truthy(value) {
		size, ok := integerValue(value)
		if !ok || size < 0 {
			return BlockDevice{}, invalidImageBlockDevice("Invalid volume_size.")
		}
		device.VolumeSize = size
	}
	if value := entry["boot_index"]; value != nil {
		index, ok := integerValue(value)
		if !ok {
			return BlockDevice{}, invalidImageBlockDevice("Boot index is invalid.")
		}
		device.BootIndex = &index
	}
	if device.NoDevice {
		return device, nil
	}

	destination := textValue(entry["destination_type"])
	if entry["destination_type"] != nil && destination != "local" && destination != "volume" {
		return BlockDevice{}, errImageBlockDeviceData
	}
	switch device.SourceType {
	case BlockDeviceSourceVolume:
		device.UUID = textValue(entry["volume_id"])
	case BlockDeviceSourceSnapshot:
		device.UUID = textValue(entry["snapshot_id"])
	case BlockDeviceSourceImage:
		device.UUID = textValue(entry["image_id"])
		device.Local = destination == "local"
	case BlockDeviceSourceBlank:
		device.Local = destination == "local"
	default:
		return BlockDevice{}, errImageBlockDeviceData
	}
	device.Unmapped = !device.Local && destination != "volume"
	return device, nil
}

func checkImageDeviceName(entry map[string]any) error {
	name, ok := entry["device_name"].(string)
	switch {
	case !ok:
		return nil
	case name == "" || utf8.RuneCountInString(name) > 255:
		return invalidImageBlockDevice("Device name empty or too long.")
	case strings.Contains(name, " "):
		return invalidImageBlockDevice("Device name contains spaces.")
	}
	return nil
}

func textValue(value any) string {
	text, _ := value.(string)
	return text
}

func integerValue(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		return int(typed), typed == float64(int(typed))
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		return number, err == nil
	}
	return 0, false
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}
	return true
}

// localDisks lists the ephemeral and then the swap disks a server holds.
func localDisks(flavor domain.Flavor, devices []BlockDevice) []domain.LocalDisk {
	var ephemerals, swaps []domain.LocalDisk
	disk := func(device BlockDevice, flavorSize int) domain.LocalDisk {
		return domain.LocalDisk{
			Size: cmp.Or(device.VolumeSize, flavorSize), DeleteOnTermination: device.DeleteOnTermination,
			BootIndex: device.BootIndex, Tag: device.Tag, Hints: device.Hints,
		}
	}
	for _, device := range devices {
		switch {
		case device.ephemeral():
			ephemerals = append(ephemerals, disk(device, flavor.EphemeralGiB))
		case device.swap():
			swaps = append(swaps, disk(device, flavor.SwapMiB))
		}
	}
	flavorDisk := func(size int, format string) domain.LocalDisk {
		boot := -1
		return domain.LocalDisk{
			Size: size, DeleteOnTermination: true, BootIndex: &boot,
			Hints: domain.DeviceHints{DeviceType: "disk", GuestFormat: format},
		}
	}
	if len(ephemerals) == 0 && flavor.EphemeralGiB > 0 {
		ephemerals = append(ephemerals, flavorDisk(flavor.EphemeralGiB, ""))
	}
	if len(swaps) == 0 && flavor.SwapMiB > 0 {
		swaps = append(swaps, flavorDisk(flavor.SwapMiB, "swap"))
	}
	return append(ephemerals, swaps...)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L347-L362
func imageRootDeviceName(image imagedomain.Image) string {
	if name, ok := image.Properties["root_device_name"]; ok {
		return name
	}
	var entries []map[string]any
	if json.Unmarshal([]byte(image.Properties[imageMappingsProperty]), &entries) != nil {
		return ""
	}
	name := ""
	for _, entry := range entries {
		if entry["virtual"] == "root" {
			name = textValue(entry["device"])
		}
	}
	return name
}

func rootDeviceNameOf(image imagedomain.Image) string {
	return cmp.Or(imageRootDeviceName(image), "vda")
}
