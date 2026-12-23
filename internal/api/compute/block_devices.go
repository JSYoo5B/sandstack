package compute

import (
	"cmp"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	blockDeviceField              = "block_device_mapping_v2"
	legacyBlockDeviceField        = "block_device_mapping"
	maxBlockDeviceConnectionInfo  = 16777215
	maxVolumeSize                 = 0x7FFFFFFF
	blockDeviceVolumeTypeVersion  = 67
	maxBlockDeviceVolumeTypeChars = 255
)

var (
	blockDeviceSchemaFields = []string{
		"virtual_name", "volume_id", "snapshot_id", "volume_size", "device_name", "delete_on_termination",
		"no_device", "connection_info", "source_type", "uuid", "image_id", "destination_type", "guest_format",
		"device_type", "disk_bus", "boot_index",
	}
	supportedBlockDeviceFields = []string{
		"source_type", "uuid", "destination_type", "boot_index", "delete_on_termination", "volume_size", "tag",
		"volume_type", "device_name", "disk_bus", "device_type", "guest_format", "no_device",
	}
	legacyBlockDeviceFields = []string{
		"virtual_name", "volume_id", "snapshot_id", "volume_size", "device_name", "delete_on_termination",
		"no_device", "connection_info",
	}
	blockDeviceNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._/-]*$`)
	blockDeviceUUIDPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]*$`)
	signedIntegerPattern   = regexp.MustCompile(`^-?[0-9]+$`)
	unsignedIntegerPattern = regexp.MustCompile(`^[0-9]+$`)
	booleanValues          = map[string]bool{
		"True": true, "TRUE": true, "true": true, "1": true, "ON": true, "On": true, "on": true,
		"YES": true, "Yes": true, "yes": true,
		"False": false, "FALSE": false, "false": false, "0": false, "OFF": false, "Off": false, "off": false,
		"NO": false, "No": false, "no": false,
	}
)

type blockDeviceItem struct {
	fields          map[string]json.RawMessage
	sourceType      *string
	uuid            *string
	destinationType *string
	device          appcompute.BlockDevice
	floatSize       bool
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L394-L404
func (item blockDeviceItem) checkVolumeSize() error {
	if item.floatSize && !pythonTruthy(item.fields["no_device"]) {
		return badCreateRequest("Block Device Mapping is Invalid: Invalid volume_size.")
	}
	return nil
}

func isFloatLiteral(raw json.RawMessage) bool {
	var text string
	return json.Unmarshal(raw, &text) != nil && strings.ContainsAny(string(raw), ".eE")
}

func parseBlockDeviceItems(raw json.RawMessage, version microversion) ([]blockDeviceItem, error) {
	if raw == nil {
		return nil, nil
	}
	invalid := badCreateRequest("Invalid input for field '" + blockDeviceField + "'.")
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil || values == nil {
		return nil, invalid
	}
	items := make([]blockDeviceItem, 0, len(values))
	for _, value := range values {
		fields, err := readUniqueObject(value)
		if err != nil {
			return nil, invalid
		}
		item := blockDeviceItem{fields: fields}
		for key, field := range fields {
			known := slices.Contains(blockDeviceSchemaFields, key) ||
				(key == "tag" && (version == microversion{2, 32} || version.atLeast(42))) ||
				(key == "volume_type" && version.atLeast(blockDeviceVolumeTypeVersion))
			if !known || !validBlockDeviceField(key, field, &item) {
				return nil, invalid
			}
		}
		items = append(items, item)
	}
	for _, item := range items {
		if err := item.checkVolumeSize(); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func validBlockDeviceField(key string, raw json.RawMessage, item *blockDeviceItem) bool {
	switch key {
	case "source_type":
		var value string
		ok := json.Unmarshal(raw, &value) == nil &&
			slices.Contains([]string{"volume", "image", "snapshot", "blank"}, value)
		item.sourceType = &value
		return ok
	case "destination_type":
		var value string
		ok := json.Unmarshal(raw, &value) == nil && (value == "local" || value == "volume")
		item.destinationType = &value
		return ok
	case "uuid":
		var value string
		ok := json.Unmarshal(raw, &value) == nil && value != "" && len(value) <= 255 &&
			blockDeviceUUIDPattern.MatchString(value)
		item.uuid = &value
		return ok
	case "device_name":
		var value *string
		if json.Unmarshal(raw, &value) != nil || value == nil || *value == "" ||
			utf8.RuneCountInString(*value) > maxBlockDeviceVolumeTypeChars || !blockDeviceNamePattern.MatchString(*value) {
			return false
		}
		item.device.DeviceName = *value
		return true
	case "disk_bus":
		return parseDeviceHint(raw, &item.device.Hints.DiskBus)
	case "device_type":
		return parseDeviceHint(raw, &item.device.Hints.DeviceType)
	case "guest_format":
		return parseDeviceHint(raw, &item.device.Hints.GuestFormat)
	case "no_device":
		item.device.NoDevice = pythonTruthy(raw)
		return true
	case "boot_index":
		return parseBootIndex(raw, item)
	case "delete_on_termination":
		var flag bool
		if json.Unmarshal(raw, &flag) == nil {
			item.device.DeleteOnTermination = flag
			return true
		}
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return false
		}
		flag, known := booleanValues[text]
		item.device.DeleteOnTermination = flag
		return known
	case "tag":
		var tag string
		if json.Unmarshal(raw, &tag) != nil || !domaincompute.ValidTag(tag) {
			return false
		}
		item.device.Tag = &tag
		return true
	case "volume_type":
		var volumeType *string
		if json.Unmarshal(raw, &volumeType) != nil {
			return false
		}
		if volumeType != nil {
			item.device.VolumeType = *volumeType
		}
		return volumeType == nil || utf8.RuneCountInString(*volumeType) <= maxBlockDeviceVolumeTypeChars
	case "volume_size":
		size, ok := parseSchemaInteger(raw, unsignedIntegerPattern)
		item.device.VolumeSize = int(size)
		item.floatSize = isFloatLiteral(raw)
		return ok && size >= 1 && size <= maxVolumeSize
	default:
		return true
	}
}

func parseDeviceHint(raw json.RawMessage, hint *string) bool {
	var value *string
	if json.Unmarshal(raw, &value) != nil || value == nil || utf8.RuneCountInString(*value) > 255 {
		return false
	}
	*hint = *value
	return true
}

func pythonTruthy(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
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

func parseBootIndex(raw json.RawMessage, item *blockDeviceItem) bool {
	if string(raw) == "null" {
		return true
	}
	index, ok := parseSchemaInteger(raw, signedIntegerPattern)
	if ok {
		value := int(index)
		item.device.BootIndex = &value
	}
	return ok
}

func parseSchemaInteger(raw json.RawMessage, pattern *regexp.Regexp) (int64, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if !pattern.MatchString(text) {
			return 0, false
		}
	} else {
		var number json.Number
		if json.Unmarshal(raw, &number) != nil {
			return 0, false
		}
		return integralNumber(number)
	}
	value, err := strconv.ParseInt(text, 10, 64)
	return value, err == nil
}

func integralNumber(number json.Number) (int64, bool) {
	if value, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
		return value, true
	}
	value, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || value != math.Trunc(value) {
		return 0, false
	}
	if value >= math.MaxInt64 {
		return math.MaxInt64, true
	}
	return int64(max(value, math.MinInt64)), true
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L21-L44
func parseLegacyBlockDevices(raw json.RawMessage) ([]appcompute.LegacyBlockDevice, error) {
	if raw == nil {
		return nil, nil
	}
	invalid := badCreateRequest("Invalid input for field '" + legacyBlockDeviceField + "'.")
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil || values == nil {
		return nil, invalid
	}
	devices := make([]appcompute.LegacyBlockDevice, 0, len(values))
	var sizeFault error
	for _, value := range values {
		fields, err := readUniqueObject(value)
		if err != nil {
			return nil, invalid
		}
		item := blockDeviceItem{fields: fields}
		var device appcompute.LegacyBlockDevice
		for key, field := range fields {
			if !slices.Contains(legacyBlockDeviceFields, key) || !validLegacyField(key, field, &item, &device) {
				return nil, invalid
			}
		}
		device.DeviceName, device.NoDevice = item.device.DeviceName, item.device.NoDevice
		device.VolumeSize, device.DeleteOnTermination = item.device.VolumeSize, item.device.DeleteOnTermination
		devices = append(devices, device)
		sizeFault = cmp.Or(sizeFault, item.checkVolumeSize())
	}
	if sizeFault != nil {
		return nil, sizeFault
	}
	return devices, nil
}

func validLegacyField(
	key string, raw json.RawMessage, item *blockDeviceItem, device *appcompute.LegacyBlockDevice,
) bool {
	switch key {
	case "virtual_name":
		return parseDeviceHint(raw, &device.VirtualName)
	case "volume_id", "snapshot_id":
		var value *string
		if json.Unmarshal(raw, &value) != nil || value == nil || !isUUIDLike(*value) {
			return false
		}
		if key == "volume_id" {
			device.VolumeID = *value
		} else {
			device.SnapshotID = *value
		}
		return true
	case "connection_info":
		var value *string
		return json.Unmarshal(raw, &value) == nil && value != nil &&
			utf8.RuneCountInString(*value) <= maxBlockDeviceConnectionInfo
	default:
		return validBlockDeviceField(key, raw, item)
	}
}

func requestedBlockDevices(items []blockDeviceItem, imageRef string) ([]appcompute.BlockDevice, error) {
	if len(items) == 0 {
		return nil, nil
	}
	devices := make([]appcompute.BlockDevice, 0, len(items))
	for _, item := range items {
		sourceType := ""
		if item.sourceType != nil {
			sourceType = *item.sourceType
		}
		uuid := ""
		if item.uuid != nil {
			uuid = *item.uuid
		}
		if item.device.NoDevice {
			devices = append(devices, item.device)
			continue
		}
		switch {
		case sourceType == "blank" && uuid != "":
			return nil, badCreateRequest("Block Device Mapping is Invalid: Invalid device UUID.")
		case sourceType != "blank" && uuid == "":
			return nil, badCreateRequest("Block Device Mapping is Invalid: Missing device UUID.")
		}
		destinationType := ""
		if item.destinationType != nil {
			destinationType = *item.destinationType
		}
		if sourceType == "image" && destinationType == "local" &&
			(imageRef == "" || item.device.BootIndex == nil || *item.device.BootIndex != 0) {
			return nil, badCreateRequest("Block Device Mapping is Invalid: Mapping image to local is not supported.")
		}
		if destinationType == "local" && item.device.VolumeType != "" {
			return nil, badCreateRequest("Block Device Mapping is Invalid: Specifying a volume_type with " +
				"destination_type=local is not supported.")
		}
		if sourceType == "volume" && item.device.VolumeType != "" {
			return nil, badCreateRequest("Block Device Mapping is Invalid: Specifying volume type to existing " +
				"volume is not supported.")
		}
		if item.sourceType == nil {
			return nil, badCreateRequest("Block Device Mapping is Invalid: Following fields are invalid: None_id")
		}
		device := item.device
		device.SourceType = sourceType
		device.UUID = uuid
		device.Local = destinationType == "local" && (sourceType == "image" || sourceType == "blank")
		devices = append(devices, device)
	}

	unsupported := badCreateRequest("SandStack supports block devices with destination_type 'volume', " +
		"the image entry for imageRef, and local blank disks.")
	for i, item := range items {
		for key := range item.fields {
			if !slices.Contains(supportedBlockDeviceFields, key) {
				return nil, badCreateRequest("The block device field '" + key + "' is not supported.")
			}
		}
		unrooted := imageRef == "" && devices[i].BootIndex != nil && *devices[i].BootIndex == 0
		if devices[i].NoDevice {
			if unrooted {
				return nil, badCreateRequest("SandStack does not support no_device at boot_index 0 without imageRef.")
			}
			continue
		}
		if unrooted && devices[i].Local && devices[i].SourceType == appcompute.BlockDeviceSourceBlank {
			return nil, badCreateRequest("SandStack does not support a blank local root disk without imageRef.")
		}
		if !devices[i].Local && (item.destinationType == nil || *item.destinationType != "volume") {
			return nil, unsupported
		}
	}
	return devices, nil
}
