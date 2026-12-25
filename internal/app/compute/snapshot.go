package compute

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	snapshotImageType     = "snapshot"
	snapshotDiskFormat    = imagedomain.DiskFormatQCOW2
	snapshotDeviceType    = "disk"
	baseImageRefProperty  = "base_image_ref"
	nonInheritableImageNS = "os_glance"
)

var (
	ErrImageMetadataQuota = errors.New("Image metadata limit exceeded")
	ErrSnapshotNotPending = errors.New("the server has no pending snapshot")
	ErrSnapshotQuota      = errors.New("Quota exceeded for resources: snapshots")
)

var (
	volumeImageAttributes = []string{
		"image_id", "image_name", "size", "checksum", "container_format", "disk_format", "min_ram", "min_disk",
	}
	skippedImageProperties = []string{
		"mappings", "block_device_mapping", "img_mappings", "img_block_device_mapping",
	}
	nonInheritableImageProperties = []string{
		"cache_in_nova", "bittorrent",
		"cinder_encryption_key_id", "cinder_encryption_key_deletion_policy",
		"img_signature", "img_signature_hash_method", "img_signature_key_type", "img_signature_certificate_uuid",
	}
	snapshotMappingFields = []string{
		"boot_index", "delete_on_termination", "destination_type", "device_name", "device_type", "disk_bus",
		"encrypted", "encryption_format", "encryption_options", "encryption_secret_uuid", "guest_format",
		"image_id", "no_device", "snapshot_id", "source_type", "tag", "volume_id", "volume_size", "volume_type",
	}
)

type InvalidStateError struct {
	Message string
}

func (e *InvalidStateError) Error() string { return e.Message }

type snapshotImages interface {
	CreateSnapshot(projectID string, template imagedomain.Image) (imagedomain.Image, error)
	CreateSharedSnapshot(projectID, memberID string, template imagedomain.Image) (imagedomain.Image, error)
	CompleteSnapshot(
		projectID, imageID, sourceImageID, containerFormat, diskFormat string, properties map[string]string,
	) error
	Upload(projectID, imageID, data string) error
	RotateBackups(projectID string, admin bool, serverID, backupType string, keep int)
	Delete(projectID, imageID string) error
}

func (s *Service) SetHoldImages(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.holdImages = enabled
}

func (s *Servers) CreateImage(
	request ActionRequest, serverID, name string, metadata map[string]string,
) (string, error) {
	return s.createImage(request, serverID, name, metadata, true)
}

// CreateImageUnlimited skips the image metadata quota, as Nova does from
// microversion 2.39.
func (s *Servers) CreateImageUnlimited(
	request ActionRequest, serverID, name string, metadata map[string]string,
) (string, error) {
	return s.createImage(request, serverID, name, metadata, false)
}

func (s *Servers) createImage(
	request ActionRequest, serverID, name string, metadata map[string]string, quota bool,
) (string, error) {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return "", ErrServerNotFound
	}
	if _, ok := s.compute.metadataQuota(request.actorProject(), request.UserID, len(metadata)); quota && !ok {
		return "", ErrImageMetadataQuota
	}
	server := &record.server
	if err := checkSnapshotState(*server); err != nil {
		return "", err
	}
	imageMeta := s.snapshotImageMeta(projectID, *server)
	if server.BootVolume != nil {
		return s.snapshotVolumeBacked(request, record, name, metadata, imageMeta)
	}

	image, err := s.queueSnapshot(request, snapshotTemplate(request, *server, name, imageMeta, metadata))
	if err != nil {
		return "", err
	}
	server.TaskState = domain.TaskImageSnapshotPending
	server.UpdatedAt = s.compute.now().UTC()
	s.compute.recordAction(record, request, domain.ActionCreateImage)
	if s.compute.holdImages {
		server.PendingImageID = image.ID
		record.actions[len(record.actions)-1].Events = nil
		return image.ID, nil
	}
	if record.guestGone {
		s.loseImage(record, image.ID)
		return image.ID, nil
	}
	if s.failUnquiesced(record, image.ID, imageMeta) {
		return image.ID, nil
	}
	s.completeImage(server, image.ID, imageMeta.ContainerFormat)
	return image.ID, nil
}

func snapshotTemplate(
	request ActionRequest, server domain.Server, name string, imageMeta domain.ImageMeta, metadata map[string]string,
) imagedomain.Image {
	properties := inheritedProperties(imageMeta.Properties, server.BootOwner)
	properties["instance_uuid"] = server.ID
	properties["user_id"] = request.UserID
	properties["image_type"] = snapshotImageType
	maps.Copy(properties, metadata)
	return imagedomain.Image{
		Name:       name,
		MinDiskGiB: imageMeta.MinDiskGiB,
		MinRAMMiB:  imageMeta.MinRAMMiB,
		Properties: properties,
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1286-L1336
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/image/glance.py#L532-L543
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_members.py#L75-L79
func (s *Servers) queueSnapshot(request ActionRequest, template imagedomain.Image) (imagedomain.Image, error) {
	template.Properties = maps.Clone(template.Properties)
	member, _ := take(template.Properties, instanceOwnerProperty)
	if err := applyImageFields(request, &template); err != nil {
		return imagedomain.Image{}, err
	}
	if request.actorProject() != request.ProjectID {
		return s.images.CreateSharedSnapshot(template.ProjectID, request.ProjectID, template)
	}
	image, err := s.images.CreateSnapshot(template.ProjectID, template)
	if err == nil && member != "" {
		return imagedomain.Image{}, &ImageRefusedError{
			Message: "Not allowed to create members for image " + image.ID + ".",
		}
	}
	return image, err
}

func (s *Servers) imageOwner(projectID, imageID string) string {
	image, err := s.images.AdminGet(imageID)
	if err != nil {
		return projectID
	}
	return image.ProjectID
}

func (s *Servers) dropImage(projectID, imageID string) {
	_ = s.images.Delete(s.imageOwner(projectID, imageID), imageID)
}

// dropShelvedImage deletes the image with the caller's credentials, so an image
// of another project, which an administrator's shelve leaves, stays.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2543-L2558
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/policies/image.py#L38-L51
func (s *Servers) dropShelvedImage(request ActionRequest, imageID string) {
	owner := request.actorProject()
	if request.Admin {
		owner = s.imageOwner(owner, imageID)
	}
	_ = s.images.Delete(owner, imageID)
}

func (s *Servers) FinishImage(serverID string, failed bool) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.servers[serverID]
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	imageID := server.PendingImageID
	if imageID == "" {
		return ErrSnapshotNotPending
	}
	if failed {
		s.compute.finishImageAction(record, &domain.Fault{
			Code: http.StatusInternalServerError, Message: heldActionFailure, Exception: "NovaException",
		})
		s.discardImage(record, imageID)
		return nil
	}
	imageMeta := s.snapshotImageMeta(server.ProjectID, *server)
	switch {
	case record.guestGone:
		s.compute.finishImageAction(record, nil)
		s.loseImage(record, imageID)
	case s.failUnquiesced(record, imageID, imageMeta):
		return nil
	default:
		s.compute.finishImageAction(record, nil)
		s.completeImage(server, imageID, imageMeta.ContainerFormat)
	}
	s.rotateBackups(record, imageID)
	return nil
}

func (s *Servers) discardImage(record *serverRecord, imageID string) {
	server := &record.server
	s.dropImage(server.ProjectID, imageID)
	endImageTask(server)
	server.PendingImageID = ""
	server.UpdatedAt = s.compute.now().UTC()
}

func (s *Servers) completeImage(server *domain.Server, imageID, containerFormat string) {
	if containerFormat == "" {
		containerFormat = imagedomain.ContainerFormatBare
	}
	owner := s.imageOwner(server.ProjectID, imageID)
	_ = s.images.CompleteSnapshot(owner, imageID, server.ImageID, containerFormat, snapshotDiskFormat,
		map[string]string{
			"image_location": "snapshot",
			"image_state":    "available",
			"owner_id":       server.ProjectID,
		})
	endImageTask(server)
	server.PendingImageID = ""
	server.UpdatedAt = s.compute.now().UTC()
}

func endImageTask(server *domain.Server) {
	if server.TaskState != taskDeleting {
		server.TaskState = ""
	}
}

func (s *Servers) snapshotVolumeBacked(
	request ActionRequest, record *serverRecord, name string, metadata map[string]string, imageMeta domain.ImageMeta,
) (string, error) {
	server := record.server
	projectID := request.ProjectID
	properties := inheritedProperties(imageMeta.Properties, server.BootOwner)
	maps.Copy(properties, metadata)
	for _, key := range []string{"block_device_mapping", "bdm_v2", "root_device_name"} {
		delete(properties, key)
	}
	properties["root_device_name"] = server.RootDevice()

	attachments := s.rootFirstAttachments(record)
	if len(attachments) > 0 && !s.volumes.SnapshotsWithinQuota(request.actorProject(), len(attachments)) {
		return "", ErrSnapshotQuota
	}
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3697-L3713
	if server.Status() == domain.StatusActive && needsMissingAgent(imageMeta) {
		return "", ErrGuestAgentDisabled
	}
	s.compute.recordAction(record, request, domain.ActionCreateImage)
	var mappings []string
	for _, disk := range server.LocalDisks {
		mappings = append(mappings, localDiskMapping(disk))
	}
	for _, attachment := range attachments {
		volume, err := s.volumes.Lookup(
			volumeAccess(s.volumes, request.Admin, projectID, attachment.VolumeID), attachment.VolumeID)
		if err != nil {
			setEvents(record, fmt.Sprintf("Volume %s could not be found.", attachment.VolumeID), eventVolumeSnapshot)
			return "", err
		}
		snapshot, err := s.volumes.CreateServerSnapshot(
			request.actorProject(), request.Admin, request.UserID, volume.ID, "snapshot for "+name)
		if errors.As(err, new(appvolume.QuotaExceededError)) {
			setEvents(record, ErrSnapshotQuota.Error(), eventVolumeSnapshot)
			return "", ErrSnapshotQuota
		}
		if err != nil {
			setEvents(record, err.Error(), eventVolumeSnapshot)
			return "", err
		}
		mappings = append(mappings, snapshotMapping(snapshot.ID, attachment, volume, server))
	}
	if len(mappings) > 0 {
		properties["block_device_mapping"] = "[" + strings.Join(mappings, ", ") + "]"
		properties["bdm_v2"] = "True"
	}
	if format, found := properties["disk_format"]; found && format != imagedomain.DiskFormatRaw {
		return "", &ImageActivationError{DiskFormat: format}
	}
	image, err := s.queueSnapshot(request, imagedomain.Image{
		Name:            name,
		ContainerFormat: imagedomain.ContainerFormatBare,
		DiskFormat:      imagedomain.DiskFormatRaw,
		MinDiskGiB:      imageMeta.MinDiskGiB,
		MinRAMMiB:       imageMeta.MinRAMMiB,
		Properties:      properties,
	})
	if err != nil {
		return "", err
	}
	if err := s.images.Upload(image.ProjectID, image.ID, ""); err != nil {
		return "", err
	}
	return image.ID, nil
}

// rootFirstAttachments also lists the volumes whose attachment Cinder lost,
// which Nova still maps and thus snapshots.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3663-L3745
func (s *Servers) rootFirstAttachments(record *serverRecord) []volumedomain.Attachment {
	server := record.server
	attachments := record.attachments(
		s.volumes.ListAttachments(server.ID), s.volumes.OrphanedAttachments(server.ID)...)
	slices.SortStableFunc(attachments, func(a, b volumedomain.Attachment) int {
		aRoot := a.VolumeID == server.BootVolume.VolumeID
		bRoot := b.VolumeID == server.BootVolume.VolumeID
		switch {
		case aRoot == bRoot:
			return 0
		case aRoot:
			return -1
		default:
			return 1
		}
	})
	return attachments
}

// snapshotMapping leaves out the tag and guest format, which Nova does not copy
// from the volume's block device.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/block_device.py#L302-L313
func snapshotMapping(
	snapshotID string, attachment volumedomain.Attachment, volume volumedomain.Volume, server domain.Server,
) string {
	values := map[string]any{
		"source_type":      "snapshot",
		"destination_type": "volume",
		"snapshot_id":      snapshotID,
		"disk_bus":         serverDiskBus(server.ImageMeta),
		"device_type":      snapshotDeviceType,
		"device_name":      attachment.Device,
		"volume_size":      volume.Size,
	}
	values["delete_on_termination"] = false
	var hints domain.DeviceHints
	if root := server.BootVolume; root != nil && root.VolumeID == volume.ID {
		values["boot_index"] = 0
		values["delete_on_termination"] = root.DeleteOnTermination
		hints = root.Hints
	}
	for _, mapping := range server.AttachedVolumes {
		if mapping.VolumeID == volume.ID {
			values["delete_on_termination"] = mapping.DeleteOnTermination
			values["boot_index"] = mapping.BootIndex
			hints = mapping.Hints
		}
	}
	hints.GuestFormat = ""
	applyDeviceHints(values, hints)
	return encodeMapping(values)
}

func localDiskMapping(disk domain.LocalDisk) string {
	values := map[string]any{
		"source_type":           "blank",
		"destination_type":      "local",
		"device_type":           snapshotDeviceType,
		"device_name":           disk.DeviceName,
		"volume_size":           disk.Size,
		"delete_on_termination": disk.DeleteOnTermination,
		"boot_index":            disk.BootIndex,
		"tag":                   disk.Tag,
	}
	if disk.DeviceName == "" {
		values["device_name"] = nil
	}
	applyDeviceHints(values, disk.Hints)
	return encodeMapping(values)
}

func applyDeviceHints(values map[string]any, hints domain.DeviceHints) {
	if hints.DiskBus != "" {
		values["disk_bus"] = hints.DiskBus
	}
	if hints.DeviceType != "" {
		values["device_type"] = hints.DeviceType
	}
	if hints.GuestFormat != "" {
		values["guest_format"] = hints.GuestFormat
	}
}

func encodeMapping(values map[string]any) string {
	fields := make([]string, len(snapshotMappingFields))
	for i, field := range snapshotMappingFields {
		encoded, _ := json.Marshal(values[field])
		fields[i] = fmt.Sprintf("%q: %s", field, encoded)
	}
	return "{" + strings.Join(fields, ", ") + "}"
}

func checkSnapshotState(server domain.Server) error {
	return checkLaunchedState("createImage", server,
		domain.StatusActive, domain.StatusPaused, domain.StatusSuspended, domain.StatusShutoff)
}

func (s *Servers) snapshotImageMeta(projectID string, server domain.Server) domain.ImageMeta {
	if server.ImageMeta != nil {
		return *server.ImageMeta
	}
	if image, err := s.images.Get(projectID, server.ImageID); err == nil {
		return imageMetaFromImage(image, server.Flavor.DiskGiB, server.ImageID)
	}
	return domain.ImageMeta{
		MinDiskGiB: server.Flavor.DiskGiB,
		Properties: map[string]string{baseImageRefProperty: server.ImageID},
	}
}

func (s *Servers) bootImageMeta(projectID string, spec ServerCreate, source bootSource, flavorDisk int) *domain.ImageMeta {
	if spec.ImageID != "" {
		image, err := s.images.Get(projectID, spec.ImageID)
		if err != nil {
			return nil
		}
		meta := imageMetaFromImage(image, flavorDisk, spec.ImageID)
		return &meta
	}
	if source.metaImageID != "" {
		image, err := s.images.Get(projectID, source.metaImageID)
		if err != nil {
			return nil
		}
		meta := imageMetaFromImage(image, flavorDisk, "")
		return &meta
	}
	if source.root == nil {
		return nil
	}
	meta := domain.ImageMeta{MinDiskGiB: flavorDisk, Properties: map[string]string{baseImageRefProperty: ""}}
	if volume, err := s.volumes.Lookup(source.volumeProjectID, source.volumeID); err == nil {
		for key, value := range volume.ImageMetadata {
			if !slices.Contains(volumeImageAttributes, key) && !slices.Contains(skippedImageProperties, key) {
				meta.Properties[key] = value
			}
		}
		meta.MinRAMMiB = imageMetadataNumber(volume, "min_ram")
		meta.MinDiskGiB = max(imageMetadataNumber(volume, "min_disk"), flavorDisk)
	}
	return &meta
}

func imageMetaFromImage(image imagedomain.Image, flavorDisk int, imageRef string) domain.ImageMeta {
	properties := map[string]string{}
	for key, value := range image.Properties {
		if !slices.Contains(skippedImageProperties, key) {
			properties[key] = value
		}
	}
	if _, ok := properties[baseImageRefProperty]; !ok {
		properties[baseImageRefProperty] = imageRef
	}
	minDisk := max(image.MinDiskGiB, flavorDisk)
	if image.DiskFormat == "vhd" {
		minDisk = flavorDisk
	}
	return domain.ImageMeta{
		Name:            &image.Name,
		MinRAMMiB:       image.MinRAMMiB,
		MinDiskGiB:      minDisk,
		ContainerFormat: image.ContainerFormat,
		DiskFormat:      image.DiskFormat,
		Properties:      properties,
	}
}

// resetBaseImage points the image properties kept for the server at the image
// it runs, as Nova does before it moves or shelves the server.
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4469-L4475
func resetBaseImage(server *domain.Server) {
	if server.ImageMeta != nil {
		server.ImageMeta.Properties[baseImageRefProperty] = server.ImageID
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/utils.py#L550-L576
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1318-L1333
func inheritedProperties(properties map[string]string, owner domain.BootOwner) map[string]string {
	inherited := map[string]string{}
	for key, value := range properties {
		if slices.Contains(nonInheritableImageProperties, key) || strings.HasPrefix(key, nonInheritableImageNS) {
			continue
		}
		inherited[key] = value
	}
	for key, value := range map[string]string{
		"owner_user_name": owner.UserName, "owner_project_name": owner.ProjectName, "boot_roles": owner.Roles,
	} {
		if value != "" {
			inherited[key] = value
		}
	}
	return inherited
}
