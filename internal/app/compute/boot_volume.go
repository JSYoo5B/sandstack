package compute

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	BlockDeviceSourceVolume   = "volume"
	BlockDeviceSourceImage    = "image"
	BlockDeviceSourceSnapshot = "snapshot"
	BlockDeviceSourceBlank    = "blank"

	bytesPerGiB               int64 = 1 << 30
	blockDevicePrepareFailure       = "Failure prepping block device."
)

var (
	ErrBlockDeviceImage          = errors.New("block device image could not be read")
	ErrBlockDeviceVolume         = errors.New("block device volume could not be read")
	ErrBlockDeviceVolumeNotFound = errors.New("block device volume not found")
	ErrBlockDeviceSnapshot       = errors.New("block device snapshot could not be read")
	ErrVolumeNotBootable         = errors.New("block device volume is not bootable")
	ErrBlockDeviceDiskBus        = errors.New("block device disk bus is invalid")
	ErrBlockDeviceName           = errors.New("block device name is taken by the root device")
	ErrBlockDeviceLocalDisk      = errors.New("local block device exceeds the flavor or the limit")
	ErrBootSequence              = errors.New("block device boot sequence is invalid")
	ErrBlockDeviceSizeRequired   = errors.New("image block device requires a volume size")
	ErrVolumeSmallerThanMinDisk  = errors.New("volume is smaller than the image minimum disk")
	ErrImageUnacceptable         = errors.New("image is unacceptable")
	ErrImageConfigDrive          = errors.New("image config drive option is invalid")
	ErrFlavorTooSmall            = errors.New("flavor is too small for the image")
	ErrVolumeNotReservable       = errors.New("volume cannot be reserved")
	ErrRootVolumeDetach          = errors.New("Cannot detach a root device volume")
	ErrVolumeTypeNotFound        = errors.New("block device volume type not found")
)

type BlockDevice struct {
	SourceType          string
	UUID                string
	BootIndex           *int
	VolumeSize          int
	DeleteOnTermination bool
	VolumeType          string
	Tag                 *string
	// Local marks a disk on the host: the imageRef root, swap, or ephemeral.
	Local bool
	// NoDevice marks an entry that suppresses a mapping and attaches nothing.
	NoDevice   bool
	Unmapped   bool
	DeviceName string
	Hints      domain.DeviceHints
	ImageID    string
	SnapshotID string
	VolumeID   string
}

func (d BlockDevice) imageID() string {
	if d.SourceType == BlockDeviceSourceImage {
		return d.UUID
	}
	return d.ImageID
}

func (d BlockDevice) snapshotID() string {
	if d.SourceType == BlockDeviceSourceSnapshot {
		return d.UUID
	}
	return d.SnapshotID
}

func (d BlockDevice) volumeID() string {
	if d.SourceType == BlockDeviceSourceVolume {
		return d.UUID
	}
	return d.VolumeID
}

type bootSource struct {
	imageID    string
	label      string
	status     string
	minDiskGiB int
	root       *BlockDevice
	volumeID   string
	// volumeProjectID owns the root volume, which an administrator may boot from
	// another project.
	volumeProjectID string
	// metaImageID is the image of a root device built from one.
	metaImageID string
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L875-L908
func (d BlockDevice) unbuildable() bool {
	switch d.SourceType {
	case BlockDeviceSourceVolume, BlockDeviceSourceSnapshot:
		return d.UUID == ""
	case BlockDeviceSourceImage, BlockDeviceSourceBlank:
		return d.UUID == "" && d.VolumeSize == 0
	}
	return false
}

func (d BlockDevice) boots() bool {
	return d.BootIndex != nil && *d.BootIndex == 0
}

func (d BlockDevice) onVolume() bool {
	return !d.Local && !d.NoDevice && !d.Unmapped
}

func (s *Servers) volumeBootSource(admin bool, projectID string, devices []BlockDevice) (bootSource, error) {
	for i := range devices {
		device := &devices[i]
		if !device.boots() || device.NoDevice {
			continue
		}
		volumeID := device.volumeID()
		if snapshotID := device.snapshotID(); snapshotID != "" {
			snapshot, err := s.volumes.GetSnapshot(snapshotAccess(s.volumes, admin, projectID, snapshotID), snapshotID)
			if err != nil {
				return bootSource{}, createError(ErrBlockDeviceSnapshot, "Snapshot %s could not be found.", snapshotID)
			}
			volumeID = snapshot.VolumeID
		}
		if imageID := device.imageID(); imageID != "" {
			image, err := s.images.Get(projectID, imageID)
			if err != nil {
				return bootSource{}, createError(ErrBlockDeviceImage,
					"Block Device Mapping is Invalid: failed to get image %s.", imageID)
			}
			return bootSource{
				label: "None", status: image.Status(), minDiskGiB: image.MinDiskGiB, root: device,
				metaImageID: imageID,
			}, nil
		}
		if volumeID == "" {
			return bootSource{label: "None", status: "active", root: device}, nil
		}
		volumeProjectID := volumeAccess(s.volumes, admin, projectID, volumeID)
		volume, err := s.volumes.Lookup(volumeProjectID, volumeID)
		if err != nil {
			return bootSource{}, createError(ErrBlockDeviceVolume,
				"Block Device Mapping is Invalid: failed to get volume %s.", volumeID)
		}
		if !volume.Bootable {
			return bootSource{}, createError(ErrVolumeNotBootable, "Block Device %s is not bootable.", volumeID)
		}
		source := bootSource{
			label: "None", status: "active", root: device, volumeID: volumeID, volumeProjectID: volumeProjectID,
		}
		source.minDiskGiB = imageMetadataNumber(volume, "min_disk")
		return source, nil
	}
	return bootSource{}, nil
}

func imageMetadataNumber(volume volumedomain.Volume, key string) int {
	number, err := strconv.Atoi(volume.ImageMetadata[key])
	if err != nil {
		return 0
	}
	return number
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L749-L776
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L786-L929
func (s *Servers) checkBootImage(
	request ActionRequest, imageID string, source bootSource, meta *domain.ImageMeta,
	flavor domain.InstanceFlavor, volumeBacked bool,
) error {
	guestSource := s.bootGuestImage(request.ProjectID, imageID, source)
	constraints := newGuestConstraints(flavor, meta).of(guestSource)
	var image imagedomain.Image
	if imageID != "" {
		found, err := s.images.Get(request.ProjectID, imageID)
		if err != nil {
			return createError(ErrImageNotFound, "Can not find requested image")
		}
		image = found
		if image.Properties["cinder_encryption_key_id"] != "" {
			return createError(ErrImageUnacceptable, "Image %s is unacceptable: Direct booting of an image "+
				"uploaded from an encrypted volume is unsupported.", image.ID)
		}
	}
	if source.status != "" && source.status != "active" {
		return createError(ErrImageNotActive, "Image %s is not active.", source.label)
	}
	if meta != nil {
		if flavor.RAMMiB < meta.MinRAMMiB {
			return createError(ErrFlavorTooSmall, "Flavor's memory is too small for requested image.")
		}
		if err := constraints.checkPackedRing(); err != nil {
			return err
		}
	}
	if err := checkBootDisk(request, image, source, flavor.Flavor, volumeBacked); err != nil {
		return err
	}
	if meta == nil {
		return constraints.checkSoundModel(nil)
	}
	if err := constraints.checkGuestDevices(guestSource.name); err != nil {
		return err
	}
	return constraints.checkSoundModel(guestSource.name)
}

// bootGuestImage names the image a new server boots from, directly or through a
// root device built from it.
func (s *Servers) bootGuestImage(projectID, imageID string, source bootSource) guestImage {
	if imageID = cmp.Or(imageID, source.metaImageID); imageID == "" {
		return guestImage{}
	}
	image, err := s.images.Get(projectID, imageID)
	if err != nil {
		return guestImage{}
	}
	return guestImage{id: image.ID, name: &image.Name}
}

func checkBootDisk(
	request ActionRequest, image imagedomain.Image, source bootSource, flavor domain.Flavor, volumeBacked bool,
) error {
	if volumeBacked {
		return checkVolumeMinDisk(source)
	}
	size := int64(flavor.DiskGiB) * bytesPerGiB
	if size == 0 {
		if !request.Admin {
			return createError(ErrZeroDiskFlavor, zeroDiskFlavorMessage)
		}
		return nil
	}
	if image.Size > size {
		return createError(ErrFlavorTooSmall, "Flavor's disk is too small for requested image. "+
			"Flavor disk is %d bytes, image is %d bytes.", size, image.Size)
	}
	if minDisk := int64(image.MinDiskGiB) * bytesPerGiB; minDisk > size {
		return createError(ErrFlavorTooSmall, "Flavor's disk is smaller than the minimum size specified in "+
			"image metadata. Flavor disk is %d bytes, minimum size is %d bytes.", size, minDisk)
	}
	return nil
}

func checkVolumeMinDisk(source bootSource) error {
	if source.root == nil || source.root.VolumeSize == 0 {
		return nil
	}
	size := int64(source.root.VolumeSize) * bytesPerGiB
	minDisk := int64(source.minDiskGiB) * bytesPerGiB
	if minDisk > size {
		return createError(ErrVolumeSmallerThanMinDisk,
			"Volume is smaller than the minimum size specified in image metadata. Volume size is %d bytes, "+
				"minimum size is %d bytes.", size, minDisk)
	}
	return nil
}

func (s *Servers) validateBlockDevices(
	request ActionRequest, imageID string, flavor domain.Flavor, devices []BlockDevice,
) error {
	projectID := request.ProjectID
	volumes := map[string]volumedomain.Volume{}
	for _, device := range devices {
		volumeID := device.volumeID()
		if volumeID == "" {
			continue
		}
		volume, err := s.volumes.Lookup(volumeAccess(s.volumes, request.Admin, projectID, volumeID), volumeID)
		if err != nil {
			return createError(ErrBlockDeviceVolumeNotFound, "Volume %s could not be found.", volumeID)
		}
		volumes[volumeID] = volume
	}

	var indexes []int
	for _, device := range devices {
		if device.BootIndex != nil && *device.BootIndex >= 0 {
			indexes = append(indexes, *device.BootIndex)
		}
	}
	slices.Sort(indexes)
	for i, index := range indexes {
		if i != index {
			indexes = nil
			break
		}
	}
	if len(indexes) == 0 {
		return createError(ErrBootSequence, "Block Device Mapping is Invalid: Boot sequence for the instance "+
			"and image/block device mapping combination is not valid.")
	}
	for i := range devices {
		if devices[i].NoDevice {
			continue
		}
		if err := s.validateBlockDevice(request, imageID, &devices[i], volumes); err != nil {
			return err
		}
		if bus := devices[i].Hints.DiskBus; bus != "" && !slices.Contains(diskBuses, bus) {
			// Nova's InvalidBDMDiskBus falls back to the generic message.
			return createError(ErrBlockDeviceDiskBus, "Block Device Mapping is Invalid.")
		}
	}
	return checkLocalDisks(flavor, devices)
}

// maxLocalBlockDevices is Nova's max_local_block_devices default.
const maxLocalBlockDevices = 3

func (d BlockDevice) swap() bool {
	return d.Local && !d.NoDevice && d.SourceType == BlockDeviceSourceBlank && d.Hints.GuestFormat == "swap"
}

func (d BlockDevice) ephemeral() bool {
	return d.Local && !d.NoDevice && d.SourceType == BlockDeviceSourceBlank && d.Hints.GuestFormat != "swap"
}

// countLocalDisks counts the ephemeral and swap disks, including those the
// flavor adds when the request names none.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L977-L992
func countLocalDisks(flavor domain.Flavor, devices []BlockDevice) int {
	ephemerals, swaps := 0, 0
	for _, device := range devices {
		switch {
		case device.ephemeral():
			ephemerals++
		case device.swap():
			swaps++
		}
	}
	if ephemerals == 0 && flavor.EphemeralGiB > 0 {
		ephemerals = 1
	}
	if swaps == 0 && flavor.SwapMiB > 0 {
		swaps = 1
	}
	return ephemerals + swaps
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2089-L2117
func checkLocalDisks(flavor domain.Flavor, devices []BlockDevice) error {
	ephemeralGiB, swaps, swapMiB, images := 0, 0, 0, 0
	for _, device := range devices {
		switch {
		case device.ephemeral():
			ephemeralGiB += cmp.Or(device.VolumeSize, flavor.EphemeralGiB)
		case device.swap():
			swaps++
			swapMiB = device.VolumeSize
		case device.Local:
			images++
		}
	}
	switch {
	case ephemeralGiB > flavor.EphemeralGiB:
		return createError(ErrBlockDeviceLocalDisk, "Ephemeral disks requested are larger than the instance "+
			"type allows. If no size is given in one block device mapping, flavor ephemeral size will be used.")
	case swaps > 1:
		return createError(ErrBlockDeviceLocalDisk,
			"Block Device Mapping is Invalid: More than one swap drive requested.")
	case swapMiB > flavor.SwapMiB:
		return createError(ErrBlockDeviceLocalDisk, "Swap drive requested is larger than instance type allows.")
	case images+countLocalDisks(flavor, devices) > maxLocalBlockDevices:
		return createError(ErrBlockDeviceLocalDisk,
			"Block Device Mapping is Invalid: You specified more local devices than the limit allows")
	}
	return nil
}

func (s *Servers) validateBlockDevice(
	request ActionRequest, imageID string, device *BlockDevice, volumes map[string]volumedomain.Volume,
) error {
	projectID := request.ProjectID
	if device.VolumeType != "" {
		name, ok := s.volumes.VisibleVolumeTypeName(request.actorProject(), request.Admin, device.VolumeType)
		if !ok {
			return createError(ErrVolumeTypeNotFound, "Volume type %s could not be found.", device.VolumeType)
		}
		device.VolumeType = name
	}
	switch sourceImageID, volumeID, snapshotID := device.imageID(), device.volumeID(), device.snapshotID(); {
	case sourceImageID != "":
		if sourceImageID != imageID {
			if _, err := s.images.Get(projectID, sourceImageID); err != nil {
				return createError(ErrBlockDeviceImage,
					"Block Device Mapping is Invalid: failed to get image %s.", sourceImageID)
			}
		}
		if device.SourceType == BlockDeviceSourceImage && device.onVolume() && device.VolumeSize == 0 {
			return createError(ErrBlockDeviceSizeRequired,
				"Images with destination_type 'volume' need to have a non-zero size specified")
		}
	case volumeID != "":
		volume := volumes[volumeID]
		if volume.State != volumedomain.StateAvailable &&
			!(volume.Multiattach && volume.State == volumedomain.StateInUse) {
			return reservationError(volumeID, volume)
		}
		if volume.Multiattach && !request.SupportsMultiattach {
			return createError(ErrVolumeNotReservable, "%s", ErrMultiattachMicroversion.Error())
		}
		volume.State = volumedomain.StateReserved
		volumes[volumeID] = volume
	case snapshotID != "":
		snapshot, err := s.volumes.GetSnapshot(
			snapshotAccess(s.volumes, request.Admin, projectID, snapshotID), snapshotID)
		if err != nil {
			return createError(ErrBlockDeviceSnapshot,
				"Block Device Mapping is Invalid: failed to get snapshot %s.", snapshotID)
		}
		if device.VolumeSize == 0 {
			device.VolumeSize = snapshot.Size
		}
	case device.SourceType == BlockDeviceSourceBlank && device.onVolume() && device.VolumeSize == 0:
		return createError(ErrBlockDeviceSizeRequired,
			"Blank volumes (source: 'blank', dest: 'volume') need to have non-zero size")
	}
	return nil
}

func reservationError(volumeID string, volume volumedomain.Volume) error {
	statuses := "available or downloading"
	if volume.Multiattach {
		statuses = "available or in-use or downloading"
	}
	return createError(ErrVolumeNotReservable,
		"Invalid volume: Invalid input received: Invalid volume: Volume %s status must be %s "+
			"to reserve, but the current status is %s. (HTTP 400)", volumeID, statuses, volume.State)
}

// volumeMappings are a server's boot-time volumes. Existing data volumes are
// attached from the start and the others wait in pending until the build.
type volumeMappings struct {
	root     *domain.VolumeMapping
	attached []domain.AttachedVolume
	pending  []domain.VolumeMapping
	reserved []string
	claims   []string
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/fields.py#L346-L362
var diskBuses = []string{"fdc", "ide", "sata", "scsi", "usb", "virtio", "xen", "lxc", "uml"}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1018-L1028
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1163-L1165
func (s *Servers) checkRootDeviceName(projectID string, spec ServerCreate) error {
	if spec.ImageID == "" {
		return nil
	}
	image, err := s.images.Get(projectID, spec.ImageID)
	if err != nil || imageRootDeviceName(image) != "" {
		return nil
	}
	for _, device := range spec.BlockDevices {
		if device.onVolume() && strings.TrimPrefix(device.DeviceName, "/dev/") == "vda" {
			return createError(ErrBlockDeviceName,
				"The volume cannot be assigned the same device name as the root device vda")
		}
	}
	return nil
}

// Nova attaches volumes by source type, then in request order. The root has no
// place of its own.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L963-L971
var volumeOrder = []string{
	BlockDeviceSourceVolume, BlockDeviceSourceSnapshot, BlockDeviceSourceImage, BlockDeviceSourceBlank,
}

func newVolumeMappings(devices []BlockDevice) volumeMappings {
	var mappings volumeMappings
	var order int
	ordered := slices.Clone(devices)
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L911-L926
	for i := range ordered {
		if device := &ordered[i]; device.VolumeID != "" && device.onVolume() &&
			device.SourceType != BlockDeviceSourceVolume {
			device.SourceType, device.UUID = BlockDeviceSourceVolume, device.VolumeID
		}
	}
	slices.SortStableFunc(ordered, func(a, b BlockDevice) int {
		return slices.Index(volumeOrder, a.SourceType) - slices.Index(volumeOrder, b.SourceType)
	})
	for _, device := range ordered {
		if device.Unmapped && device.SourceType == BlockDeviceSourceVolume && device.UUID != "" {
			mappings.reserved = append(mappings.reserved, device.UUID)
		}
		if !device.onVolume() {
			continue
		}
		mapping := domain.VolumeMapping{
			Order: order, Size: device.VolumeSize, VolumeType: device.VolumeType,
			DeleteOnTermination: device.DeleteOnTermination,
			Tag:                 device.Tag, BootIndex: device.BootIndex, Hints: device.Hints,
			Unbuildable: device.unbuildable(),
		}
		order++
		switch device.SourceType {
		case BlockDeviceSourceVolume:
			mapping.VolumeID = device.UUID
		case BlockDeviceSourceSnapshot:
			mapping.SnapshotID = device.UUID
		case BlockDeviceSourceImage:
			mapping.ImageID = device.UUID
		}
		switch {
		case device.boots():
			mappings.root = &mapping
		case device.SourceType == BlockDeviceSourceVolume && !mapping.Unbuildable:
			mappings.attached = append(mappings.attached, attachedVolume(mapping))
		default:
			mappings.pending = append(mappings.pending, mapping)
		}
	}
	return mappings
}

// snapshot keeps the current volumes while a build adds the ones it creates.
func (m volumeMappings) snapshot() volumeMappings {
	if m.root != nil {
		root := *m.root
		m.root = &root
	}
	m.attached = slices.Clone(m.attached)
	return m
}

func (m *volumeMappings) readAnyImage() {
	if m.root != nil {
		m.root.AnyImage = true
	}
	for i := range m.pending {
		m.pending[i].AnyImage = true
	}
}

func serverVolumeMappings(server domain.Server) volumeMappings {
	return volumeMappings{root: server.BootVolume, attached: server.AttachedVolumes, pending: server.PendingVolumes}
}

func attachedVolume(mapping domain.VolumeMapping) domain.AttachedVolume {
	return domain.AttachedVolume{
		VolumeID: mapping.VolumeID, Tag: mapping.Tag, DeleteOnTermination: mapping.DeleteOnTermination,
		Device:    mapping.Device,
		BootIndex: mapping.BootIndex, Hints: mapping.Hints,
	}
}

type deviceReservation func(projectID, serverID, volumeID, device string) (volumedomain.Attachment, error)

func (s *Servers) reserveVolumes(
	admin bool, projectID, serverID string, mappings *volumeMappings,
) error {
	access := func(volumeID string) string { return volumeAccess(s.volumes, admin, projectID, volumeID) }
	reserve := func(volumeID, device string, reservation deviceReservation) error {
		if _, err := reservation(access(volumeID), serverID, volumeID, device); err != nil {
			volume, lookupErr := s.volumes.Lookup(access(volumeID), volumeID)
			s.unreserveVolumes(projectID, serverID, *mappings)
			if lookupErr != nil {
				return createError(ErrBlockDeviceVolumeNotFound, "Volume %s could not be found.", volumeID)
			}
			return reservationError(volumeID, volume)
		}
		return nil
	}
	if root := mappings.root; root != nil && root.VolumeID != "" {
		if err := reserve(root.VolumeID, root.Device, s.volumes.ReserveRoot); err != nil {
			return err
		}
	}
	for _, attached := range mappings.attached {
		if err := reserve(attached.VolumeID, attached.Device, s.volumes.ReserveData); err != nil {
			return err
		}
	}
	for _, volumeID := range mappings.reserved {
		attachment, err := s.volumes.CreateAttachment(access(volumeID),
			appvolume.AttachmentCreateRequest{VolumeID: volumeID, InstanceUUID: serverID})
		if err != nil {
			volume, lookupErr := s.volumes.Lookup(access(volumeID), volumeID)
			s.unreserveVolumes(projectID, serverID, *mappings)
			if lookupErr != nil {
				return createError(ErrBlockDeviceVolumeNotFound, "Volume %s could not be found.", volumeID)
			}
			return reservationError(volumeID, volume)
		}
		mappings.claims = append(mappings.claims, attachment.ID)
	}
	return nil
}

func (s *Servers) unreserveVolumes(projectID, serverID string, mappings volumeMappings) {
	if root := mappings.root; root != nil && root.VolumeID != "" {
		_ = s.volumes.Detach(serverID, root.VolumeID)
	}
	for _, attached := range mappings.attached {
		_ = s.volumes.Detach(serverID, attached.VolumeID)
	}
	for _, attachmentID := range mappings.claims {
		_, _ = s.volumes.DeleteAttachment(s.volumes.AttachmentOwner(projectID, attachmentID), attachmentID)
	}
}

// prepareVolumes creates and connects the volumes in Nova's order and stops at
// the first failure. The volumes after it are neither created nor connected.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L963-L1011
func (s *Servers) prepareVolumes(projectID, userID, serverID string, mappings *volumeMappings) string {
	existing, created := slices.Clone(mappings.attached), mappings.pending
	root := mappings.root
	for order := 0; root != nil || len(existing)+len(created) > 0; order++ {
		var failure string
		switch {
		case root != nil && (root.Order <= order || len(existing)+len(created) == 0):
			failure = s.prepareVolume(projectID, userID, serverID, root, s.volumes.ReserveRoot)
			root = nil
		case len(created) > 0 && (created[0].Order <= order || len(existing) == 0):
			mapping := created[0]
			created = created[1:]
			failure = s.prepareVolume(projectID, userID, serverID, &mapping, s.volumes.ReserveData)
			if mapping.VolumeID != "" {
				mappings.attached = append(mappings.attached, attachedVolume(mapping))
			}
		default:
			failure = s.connectBuildVolume(serverID, existing[0].VolumeID)
			existing = existing[1:]
		}
		if failure != "" {
			return failure
		}
	}
	mappings.pending = nil
	return ""
}

func (s *Servers) prepareVolume(
	projectID, userID, serverID string, mapping *domain.VolumeMapping, reservation deviceReservation,
) string {
	if mapping.Unbuildable {
		return blockDevicePrepareFailure
	}
	if mapping.VolumeID == "" {
		volumeID, failure := s.createMappedVolume(projectID, userID, serverID, *mapping, reservation)
		if failure != "" {
			return failure
		}
		mapping.VolumeID = volumeID
	}
	return s.connectBuildVolume(serverID, mapping.VolumeID)
}

// connectBuildVolume updates the attachment that the build reserved, also when
// Cinder no longer has it. The failure is the reason to abort the build.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2215-L2240
func (s *Servers) connectBuildVolume(serverID, volumeID string) string {
	reserved := volumedomain.Attachment{VolumeID: volumeID}
	for _, attachment := range s.buildAttachments(serverID) {
		if attachment.VolumeID == volumeID {
			reserved = attachment
			break
		}
	}
	if err := s.volumes.ConnectAttachments([]volumedomain.Attachment{reserved}); err != nil {
		return connectionFault(err).Message
	}
	return ""
}

func (s *Servers) buildAttachments(serverID string) []volumedomain.Attachment {
	return append(s.volumes.ListAttachments(serverID), s.volumes.OrphanedAttachments(serverID)...)
}

func (s *Servers) createMappedVolume(
	projectID, userID, serverID string,
	mapping domain.VolumeMapping,
	reservation deviceReservation,
) (volumeID, failure string) {
	source := volumedomain.ServerVolumeSource{
		ImageID: mapping.ImageID, SnapshotID: mapping.SnapshotID, Size: mapping.Size, VolumeType: mapping.VolumeType,
		Admin: mapping.AnyImage,
	}
	if mapping.ImageID == "" && mapping.SnapshotID == "" {
		source.Name = serverID + "-blank-vol"
	}
	volume, err := s.volumes.CreateServerVolume(projectID, userID, source)
	if err != nil {
		return "", volumeCreationFailure(mapping.SnapshotID, err)
	}
	err = s.volumes.CompleteCreation(volume.ID)
	if err == nil {
		_, err = reservation(projectID, serverID, volume.ID, mapping.Device)
	}
	if err != nil {
		if mapping.DeleteOnTermination {
			_ = s.volumes.Delete(projectID, volume.ID)
		}
		return "", blockDevicePrepareFailure
	}
	return volume.ID, ""
}

// volumeCreationFailure is the reason Nova gives for aborting a build when
// Cinder refuses a volume.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2215-L2240
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L254-L289
func volumeCreationFailure(snapshotID string, err error) string {
	var quota appvolume.QuotaExceededError
	var image appvolume.VolumeSourceImageError
	var refusal string
	switch {
	case errors.As(err, &quota):
		return quota.Error()
	case errors.Is(err, appvolume.ErrSnapshotNotFound):
		return fmt.Sprintf("Snapshot %s could not be found.", snapshotID)
	case errors.Is(err, appvolume.ErrSnapshotStateConflict):
		refusal = "Invalid snapshot: Originating snapshot status must be one of 'available' values"
	case errors.As(err, &image), errors.Is(err, appvolume.ErrVolumeSmallerThanSnapshot):
		refusal = err.Error()
	case errors.Is(err, appvolume.ErrVolumeSourceImageUnavailable):
		refusal = "Invalid image identifier or unable to access requested image."
	default:
		return blockDevicePrepareFailure
	}
	return "Invalid input received: " + refusal + " (HTTP 400)"
}

// releaseVolumes detaches what a failed build holds and deletes the volumes
// marked delete_on_termination, unless the build was rescheduled. It returns
// the attachments whose mappings Nova keeps after the failure. It ignores that
// Cinder lost an attachment, but keeps the mapping of a volume that is gone.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2535-L2609
func (s *Servers) releaseVolumes(
	projectID, serverID string, mappings *volumeMappings, rescheduled bool,
) []volumedomain.Attachment {
	mapped := s.buildAttachments(serverID)
	var retained []volumedomain.Attachment
	release := func(volumeID string, deleteOnTermination bool) {
		err := s.volumes.Detach(serverID, volumeID)
		if errors.Is(err, appvolume.ErrAttachmentNotFound) {
			_ = s.volumes.ReleaseAttachment(serverID, volumeID)
			err = nil
		}
		gone := errors.Is(err, appvolume.ErrVolumeNotFound)
		if err != nil && !gone {
			return
		}
		if deleteOnTermination && !rescheduled && !gone {
			_ = s.volumes.Delete(volumeAccess(s.volumes, true, projectID, volumeID), volumeID)
			return
		}
		for _, attachment := range mapped {
			if attachment.VolumeID == volumeID {
				retained = append(retained, attachment)
			}
		}
	}
	if root := mappings.root; root != nil && root.VolumeID != "" {
		release(root.VolumeID, root.DeleteOnTermination)
	}
	for _, attached := range mappings.attached {
		release(attached.VolumeID, attached.DeleteOnTermination)
	}
	mappings.pending = nil
	if !rescheduled {
		mappings.attached = nil
	}
	return retained
}

func (s *Servers) releaseBootVolume(admin bool, projectID, serverID string, bootVolume *domain.VolumeMapping) {
	if bootVolume == nil || bootVolume.VolumeID == "" {
		return
	}
	err := s.volumes.ReleaseAttachment(serverID, bootVolume.VolumeID)
	if err != nil && !errors.Is(err, appvolume.ErrAttachmentNotFound) {
		return
	}
	if bootVolume.DeleteOnTermination {
		_ = s.volumes.Delete(volumeAccess(s.volumes, admin, projectID, bootVolume.VolumeID), bootVolume.VolumeID)
	}
}
