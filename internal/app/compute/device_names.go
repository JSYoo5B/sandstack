package compute

import (
	"cmp"
	"slices"
	"strings"

	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	cdromDevice       = "cdrom"
	floppyDevice      = "floppy"
	lunDevice         = "lun"
	defaultDiskBus    = "virtio"
	imageDiskBusField = "hw_disk_bus"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/blockinfo.py#L126-L157
var diskBusPrefixes = map[string]string{
	"virtio": "vd", "scsi": "sd", "usb": "sd", "sata": "sd", "ide": "hd", "fdc": "fd",
}

// guestBus tells whether a QEMU or KVM guest has the bus. An image may also name
// xen, lxc and uml, which only other hypervisors have.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L95-L104
func guestBus(bus string) bool { return diskBusPrefixes[bus] != "" }

func effectiveDiskBus(requested, fallback string) string {
	if _, ok := diskBusPrefixes[requested]; ok {
		return requested
	}
	if _, ok := diskBusPrefixes[fallback]; ok {
		return fallback
	}
	return defaultDiskBus
}

func serverDiskBus(meta *domain.ImageMeta) string {
	if meta == nil {
		return defaultDiskBus
	}
	return effectiveDiskBus(meta.Properties[imageDiskBusField], defaultDiskBus)
}

func devicePrefix(bus string) string {
	return "/dev/" + diskBusPrefixes[bus]
}

// cdromBus is the bus of a CD-ROM drive on the x86_64 host.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L219-L286
func cdromBus(meta *domain.ImageMeta) string {
	const fallback = "ide"
	if meta == nil {
		return fallback
	}
	architecture := strings.ToLower(cmp.Or(meta.Properties["hw_architecture"], meta.Properties["architecture"]))
	switch {
	case diskBusPrefixes[meta.Properties["hw_cdrom_bus"]] != "":
		return meta.Properties["hw_cdrom_bus"]
	case slices.Contains(scsiCDROMArchitectures, architecture):
		return "scsi"
	case strings.Contains(meta.Properties["hw_machine_type"], "q35"):
		return "sata"
	}
	return fallback
}

var scsiCDROMArchitectures = []string{"ppc", "ppc64", "ppcle", "ppc64le", "s390", "s390x", "aarch64"}

// volumeBus is the bus of a data volume. Only a volume that names no bus
// follows its device type. Nova finds no bus for a lun, nor for a floppy whose
// image names one that the hypervisor lacks.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L364-L396
func volumeBus(meta *domain.ImageMeta, hints domain.DeviceHints) string {
	fallback := serverDiskBus(meta)
	switch hints.DeviceType {
	case cdromDevice:
		fallback = cdromBus(meta)
	case floppyDevice:
		fallback = "fdc"
		if meta != nil {
			fallback = cmp.Or(meta.Properties["hw_floppy_bus"], fallback)
		}
		if !guestBus(hints.DiskBus) && !guestBus(fallback) {
			return ""
		}
	case lunDevice:
		if !guestBus(hints.DiskBus) {
			return ""
		}
	}
	return effectiveDiskBus(hints.DiskBus, fallback)
}

// savedDeviceType is the type that Nova records for a volume. It takes an
// unknown type for a disk.
func savedDeviceType(requested string) string {
	switch requested {
	case "", cdromDevice, floppyDevice, lunDevice:
		return requested
	}
	return snapshotDeviceType
}

// nameVolume gives a data volume its bus, type and name. A volume without a bus
// stays unnamed.
func (n *deviceNames) nameVolume(meta *domain.ImageMeta, hints *domain.DeviceHints, device *string) {
	bus := volumeBus(meta, *hints)
	hints.DeviceType = savedDeviceType(hints.DeviceType)
	if bus == "" {
		return
	}
	hints.DiskBus, *device = bus, n.next(bus)
}

// guestDevices describes the disks that volumes attached later share the names
// with. An ISO 9660 config drive, Nova's default, is a CD-ROM.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/configdrive.py#L156-L170
func guestDevices(
	meta *domain.ImageMeta, configDrive bool, root string, local []domain.LocalDisk, ephemeralGiB int,
) appvolume.GuestDevices {
	mapped := slices.ContainsFunc(local, func(disk domain.LocalDisk) bool { return !swapDisk(disk) })
	devices := appvolume.GuestDevices{
		Prefix: devicePrefix(serverDiskBus(meta)), Held: []string{root}, Ephemeral: ephemeralGiB > 0 && !mapped,
	}
	for _, disk := range local {
		devices.Held = append(devices.Held, disk.DeviceName)
	}
	if configDrive || meta != nil && meta.Properties["img_config_drive"] == "mandatory" {
		devices.ConfigDrive = devicePrefix(cdromBus(meta))
	}
	return devices
}

func serverGuestDevices(server domain.Server) appvolume.GuestDevices {
	return guestDevices(server.ImageMeta, server.ConfigDrive, server.RootDevice(), server.LocalDisks,
		server.Flavor.EphemeralGiB)
}

func swapDisk(disk domain.LocalDisk) bool { return disk.Hints.GuestFormat == "swap" }

// resizeLocalDisks gives the server the swap disk of its new flavor. Nova maps
// an added swap disk without a name, and it never maps an added ephemeral disk.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5316-L5358
func (s *Service) resizeLocalDisks(server *domain.Server, old domain.Flavor) {
	swap := server.Flavor.SwapMiB
	switch {
	case swap == old.SwapMiB:
	case old.SwapMiB == 0:
		boot := -1
		server.LocalDisks = append(slices.Clone(server.LocalDisks), domain.LocalDisk{
			Size: swap, DeleteOnTermination: true, BootIndex: &boot,
			Hints: domain.DeviceHints{DeviceType: "disk", GuestFormat: "swap"},
		})
	default:
		server.LocalDisks = slices.DeleteFunc(slices.Clone(server.LocalDisks),
			func(disk domain.LocalDisk) bool { return swap == 0 && swapDisk(disk) })
		for i := range server.LocalDisks {
			if swapDisk(server.LocalDisks[i]) {
				server.LocalDisks[i].Size = swap
			}
		}
	}
	if s.attachments != nil {
		s.attachments.HoldDevices(server.ID, serverGuestDevices(*server))
	}
}

// namingFailure is the reason that aborts a build whose disks Nova cannot name.
// Its lookup of a bus that the guest cannot have fails with an error that the
// build hides. It looks up the CD-ROM bus of the image for every server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L235-L240
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2927-L2966
func namingFailure(meta *domain.ImageMeta, devices appvolume.GuestDevices, mappings volumeMappings) string {
	const unsupported = "Failure prepping block device."
	if meta != nil {
		for _, name := range []string{imageDiskBusField, "hw_cdrom_bus"} {
			if bus := meta.Properties[name]; bus != "" && !guestBus(bus) {
				return unsupported
			}
		}
	}
	withoutBus := func(hints domain.DeviceHints) bool {
		return (hints.DeviceType == lunDevice || hints.DeviceType == floppyDevice) && !guestBus(hints.DiskBus)
	}
	for _, attached := range mappings.attached {
		if withoutBus(attached.Hints) {
			return unsupported
		}
	}
	for _, pending := range mappings.pending {
		if withoutBus(pending.Hints) {
			return unsupported
		}
	}
	return diskLimitFailure(devices, mappings)
}

// nameDevices names the disks that have no name yet, as Nova does before it
// connects the volumes of a guest that it spawns again.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2232
func (s *Servers) nameDevices(server *domain.Server) error {
	names, err := s.volumes.NameDevices(server.ID)
	for i := range server.LocalDisks {
		if i < len(names) {
			server.LocalDisks[i].DeviceName = names[i]
		}
	}
	return err
}

// diskLimitFailure is the reason that aborts a build with more disks than an
// IDE bus takes, counting the config drive. Nova names the disks before it
// attaches or creates any volume.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L160-L210
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2927-L2966
func diskLimitFailure(devices appvolume.GuestDevices, mappings volumeMappings) string {
	named := slices.Clone(devices.Held[1:])
	for _, attached := range mappings.attached {
		named = append(named, attached.Device)
	}
	for _, pending := range mappings.pending {
		named = append(named, pending.Device)
	}
	var slots []string
	ide := devicePrefix("ide")
	for index := range appvolume.IDEDiskLimit {
		slots = append(slots, volumedomain.DeviceName(ide, index))
	}
	beyond := func(name string) bool { return strings.HasPrefix(name, ide) && !slices.Contains(slots, name) }
	taken := func(name string) bool { return name == devices.Held[0] || slices.Contains(named, name) }
	free := slices.ContainsFunc(slots, func(name string) bool { return !taken(name) })
	if slices.ContainsFunc(named, beyond) || devices.ConfigDrive == ide && !free {
		return appvolume.ErrTooManyDiskDevices.Error()
	}
	return ""
}

// forgetDataDevices clears the names that Nova saves only once every disk has
// one. It saves the root's name first.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2145-L2200
func forgetDataDevices(attachments []volumedomain.Attachment, root string) {
	for i := range attachments {
		if attachments[i].Device != root {
			attachments[i].Device = ""
		}
	}
}

type deviceNames struct {
	defaultBus string
	used       map[string]bool
}

func (n *deviceNames) next(bus string) string {
	for index := 0; ; index++ {
		if name := volumedomain.DeviceName(devicePrefix(bus), index); !n.used[name] {
			n.used[name] = true
			return name
		}
	}
}

// assignDeviceNames names the boot devices as Nova's libvirt driver does: the
// root keeps the image's name, and the other disks follow their bus. An ISO
// image boots from a CD-ROM drive.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L427-L460
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L2145-L2213
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/blockinfo.py#L567-L706
func assignDeviceNames(
	imageMeta *domain.ImageMeta, imageRootName string, devices []BlockDevice,
	mappings *volumeMappings, local []domain.LocalDisk,
) string {
	names := deviceNames{defaultBus: serverDiskBus(imageMeta), used: map[string]bool{}}
	var boot BlockDevice
	for _, device := range devices {
		if device.boots() {
			boot = device
		}
	}
	rootBus := effectiveDiskBus(boot.Hints.DiskBus, names.defaultBus)
	optical := imageMeta != nil && imageMeta.DiskFormat == "iso"
	if optical {
		rootBus = cdromBus(imageMeta)
	}
	root := cmp.Or(prependDev(imageRootName), devicePrefix(rootBus)+"a")
	names.used[root] = true

	for i := range local {
		bus := effectiveDiskBus(local[i].Hints.DiskBus, names.defaultBus)
		local[i].Hints.DiskBus, local[i].DeviceName = bus, names.next(bus)
	}
	if mappings.root != nil {
		mappings.root.Hints.DiskBus, mappings.root.Device = rootBus, root
		mappings.root.Hints.DeviceType = savedDeviceType(mappings.root.Hints.DeviceType)
		if optical {
			mappings.root.Hints.DeviceType = cdromDevice
		}
	}
	for i := range mappings.attached {
		attached := &mappings.attached[i]
		names.nameVolume(imageMeta, &attached.Hints, &attached.Device)
	}
	for i := range mappings.pending {
		pending := &mappings.pending[i]
		names.nameVolume(imageMeta, &pending.Hints, &pending.Device)
	}
	return root
}

func (s *Servers) imageRootName(projectID, imageID string) string {
	if imageID == "" {
		return ""
	}
	image, err := s.images.Get(projectID, imageID)
	if err != nil {
		return ""
	}
	return imageRootDeviceName(image)
}
