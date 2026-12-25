package compute

import (
	"cmp"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	defaultDiskBus    = "virtio"
	imageDiskBusField = "hw_disk_bus"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/blockinfo.py#L126-L157
var diskBusPrefixes = map[string]string{
	"virtio": "vd", "scsi": "sd", "usb": "sd", "sata": "sd", "ide": "hd", "fdc": "fd",
}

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

type deviceNames struct {
	defaultBus string
	held       []string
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
// root keeps the image's name, and the other disks follow their bus.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L2145-L2213
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/blockinfo.py#L567-L706
func assignDeviceNames(
	imageMeta *domain.ImageMeta, imageRootName string, devices []BlockDevice,
	mappings *volumeMappings, local []domain.LocalDisk,
) (string, deviceNames) {
	names := deviceNames{defaultBus: serverDiskBus(imageMeta), used: map[string]bool{}}
	var boot BlockDevice
	for _, device := range devices {
		if device.boots() {
			boot = device
		}
	}
	rootBus := effectiveDiskBus(boot.Hints.DiskBus, names.defaultBus)
	root := cmp.Or(prependDev(imageRootName), devicePrefix(rootBus)+"a")
	names.used[root] = true
	names.held = []string{root}

	for i := range local {
		bus := effectiveDiskBus(local[i].Hints.DiskBus, names.defaultBus)
		local[i].Hints.DiskBus, local[i].DeviceName = bus, names.next(bus)
		names.held = append(names.held, local[i].DeviceName)
	}
	if mappings.root != nil {
		mappings.root.Hints.DiskBus, mappings.root.Device = rootBus, root
	}
	for i := range mappings.attached {
		attached := &mappings.attached[i]
		bus := effectiveDiskBus(attached.Hints.DiskBus, names.defaultBus)
		attached.Hints.DiskBus, attached.Device = bus, names.next(bus)
	}
	for i := range mappings.pending {
		pending := &mappings.pending[i]
		bus := effectiveDiskBus(pending.Hints.DiskBus, names.defaultBus)
		pending.Hints.DiskBus, pending.Device = bus, names.next(bus)
	}
	return root, names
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
