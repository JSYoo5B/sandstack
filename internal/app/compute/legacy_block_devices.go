package compute

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var ErrLegacyBlockDevice = errors.New("legacy block device mapping is invalid")

// LegacyBlockDevice is one entry of the block_device_mapping syntax.
type LegacyBlockDevice struct {
	VirtualName         string
	VolumeID            string
	SnapshotID          string
	VolumeSize          int
	DeviceName          string
	DeleteOnTermination bool
	NoDevice            bool
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L106-L150
func (l LegacyBlockDevice) blockDevice() (BlockDevice, error) {
	device := BlockDevice{
		VolumeSize: l.VolumeSize, DeviceName: prependDev(l.DeviceName),
		DeleteOnTermination: l.DeleteOnTermination, NoDevice: l.NoDevice,
		SnapshotID: l.SnapshotID, VolumeID: l.VolumeID,
	}
	switch {
	case l.VirtualName == "swap" || ephemeralName.MatchString(l.VirtualName):
		device.SourceType, device.Local, device.DeleteOnTermination = BlockDeviceSourceBlank, true, true
		if l.VirtualName == "swap" {
			device.Hints.GuestFormat = "swap"
		}
	case l.SnapshotID != "":
		device.SourceType, device.UUID = BlockDeviceSourceSnapshot, l.SnapshotID
	case l.VolumeID != "":
		device.SourceType, device.UUID = BlockDeviceSourceVolume, l.VolumeID
	case !l.NoDevice:
		return BlockDevice{}, createError(ErrLegacyBlockDevice,
			"Block Device Mapping is Invalid: Unrecognized legacy format.")
	}
	return device, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L305-L344
func fromLegacyMapping(
	entries []LegacyBlockDevice, imageID, rootName string, noRoot bool,
) ([]BlockDevice, error) {
	devices := make([]BlockDevice, 0, len(entries)+1)
	volumeBacked := false
	for _, entry := range entries {
		device, err := entry.blockDevice()
		if err != nil {
			return nil, err
		}
		index := -1
		rooted := device.SourceType == BlockDeviceSourceVolume || device.SourceType == BlockDeviceSourceSnapshot
		switch {
		case noRoot:
			device.BootIndex = &index
		case rooted && strings.TrimPrefix(device.DeviceName, "/dev/") == strings.TrimPrefix(rootName, "/dev/"):
			index, volumeBacked = 0, true
			device.BootIndex = &index
		case !device.NoDevice:
			device.BootIndex = &index
		}
		devices = append(devices, device)
	}
	if !noRoot && !volumeBacked && imageID != "" {
		devices = append([]BlockDevice{imageRootDevice(imageID)}, devices...)
	}
	return devices, nil
}

var (
	deviceNamePrefix = regexp.MustCompile(`^((x?v|s|h)d)`)
	deviceNumbers    = regexp.MustCompile(`\d+`)
)

func rootDeviceLetter(name string) bool {
	letter := deviceNamePrefix.ReplaceAllString(strings.TrimPrefix(name, "/dev/"), "")
	return deviceNumbers.ReplaceAllString(letter, "") == "a"
}

// Without imageRef Nova reads the boot metadata of a legacy mapping from the
// first volume or snapshot on device letter a.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L615-L667
func (s *Servers) legacyBootSource(admin bool, projectID string, entries []LegacyBlockDevice) (bootSource, error) {
	for _, entry := range entries {
		if !rootDeviceLetter(entry.DeviceName) || (entry.SnapshotID == "" && entry.VolumeID == "") {
			continue
		}
		boot := 0
		device := BlockDevice{SourceType: BlockDeviceSourceVolume, UUID: entry.VolumeID, BootIndex: &boot}
		if entry.SnapshotID != "" {
			device.SourceType, device.UUID = BlockDeviceSourceSnapshot, entry.SnapshotID
		}
		return s.volumeBootSource(admin, projectID, []BlockDevice{device})
	}
	return bootSource{}, nil
}

func imageLegacyBlockDevices(entries []map[string]any) ([]LegacyBlockDevice, error) {
	devices := make([]LegacyBlockDevice, 0, len(entries))
	for _, entry := range entries {
		device := LegacyBlockDevice{
			VirtualName: textValue(entry["virtual_name"]), VolumeID: textValue(entry["volume_id"]),
			SnapshotID: textValue(entry["snapshot_id"]), DeviceName: textValue(entry["device_name"]),
			DeleteOnTermination: boolFromString(fmt.Sprint(entry["delete_on_termination"])),
			NoDevice:            truthy(entry["no_device"]),
		}
		if !device.NoDevice {
			if err := checkImageDeviceName(entry); err != nil {
				return nil, err
			}
		}
		if value := entry["volume_size"]; truthy(value) {
			size, ok := integerValue(value)
			if !ok || size < 0 {
				return nil, invalidImageBlockDevice("Invalid volume_size.")
			}
			device.VolumeSize = size
		}
		devices = append(devices, device)
	}
	return devices, nil
}
