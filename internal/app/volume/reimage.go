package volume

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrReimageImageMappingMalformed = errors.New("the image block device mapping cannot be decoded")

type ReimageImageNotFoundError struct {
	ImageID string
}

func (e ReimageImageNotFoundError) Error() string {
	return "Image " + e.ImageID + " could not be found."
}

type ReimageSnapshotSizeError struct {
	ImageSize  string
	VolumeSize int
}

func (e ReimageSnapshotSizeError) Error() string {
	return fmt.Sprintf("Volume size must be greater than the image size. (Image: %s, Volume: %d).",
		e.ImageSize, e.VolumeSize)
}

type ReimageStateError struct {
	VolumeID      string
	State         domain.State
	AllowReserved bool
}

func (e ReimageStateError) Error() string {
	statuses := "available or error"
	if e.AllowReserved {
		statuses = "available or error or reserved"
	}
	return fmt.Sprintf("Invalid volume: Volume %s status must be %s, but current status is %s.",
		e.VolumeID, statuses, e.State)
}

type ReimageImageError struct {
	Message string
}

func (e ReimageImageError) Error() string {
	return e.Message
}

var ErrReimageMultipleAttachments = errors.New("Cannot re-image a volume which is attached to more than " +
	"one server.")

type ReimageRequest struct {
	ImageID       string
	AllowReserved bool
	Authorize     func(reserved bool) error
	Admin         bool
}

// StartReimage moves a volume to downloading until FinishReimage applies the
// image.
func (s *Service) StartReimage(projectID, volumeID string, request ReimageRequest) error {
	s.mu.RLock()
	_, ok := s.ownedVolume(projectID, volumeID)
	s.mu.RUnlock()
	if !ok {
		return ErrVolumeNotFound
	}
	image, err := s.reimageImage(projectID, request.Admin, request.ImageID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if err := s.checkReimageSnapshot(projectID, request.Admin, image, volume.Size); err != nil {
		return err
	}
	if request.Authorize != nil {
		if err := request.Authorize(volume.State == domain.StateReserved); err != nil {
			return err
		}
	}
	if len(volume.Attachments) > 1 {
		return ErrReimageMultipleAttachments
	}
	allowed := volume.State == domain.StateAvailable || volume.State == domain.StateError ||
		(request.AllowReserved && volume.State == domain.StateReserved)
	if !allowed {
		return ReimageStateError{VolumeID: volumeID, State: volume.State, AllowReserved: request.AllowReserved}
	}
	if err := checkReimageImage(image, volume.Size); err != nil {
		volume.PreviousState = ""
		s.updateState(volume, volume.State)
		return err
	}
	volume.PreviousState = volume.State
	s.updateState(volume, domain.StateDownloading)
	s.reimages[volumeID] = pendingReimage{source: imageSourceOf(image), previous: volume.PreviousState}
	if s.completesOperations {
		return s.finishReimageLocked(volumeID, false)
	}
	return nil
}

// FinishReimage applies one outcome to a pending re-image.
func (s *Service) FinishReimage(volumeID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishReimageLocked(volumeID, failed)
}

// finishReimageLocked overwrites a status that an administrator set meanwhile.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L5459-L5479
func (s *Service) finishReimageLocked(volumeID string, failed bool) error {
	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	reimage, pending := s.reimages[volumeID]
	if !pending {
		return ErrVolumeStateConflict
	}
	delete(s.reimages, volumeID)
	if failed {
		volume.PreviousState = domain.StateDownloading
		s.updateState(volume, domain.StateError)
		return nil
	}
	volume.Bootable = true
	volume.ImageMetadata = reimage.source.Metadata()
	s.updateState(volume, reimage.previous)
	return nil
}

// ReimageRoot applies an image to a server's root volume, which the rebuild has
// reserved. Cinder refuses a volume that another server also uses.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2726-L2775
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3733-L3803
func (s *Service) ReimageRoot(projectID, volumeID, imageID string, admin bool) error {
	image, err := s.reimageImage(projectID, admin, imageID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if err := s.checkReimageSnapshot(projectID, admin, image, volume.Size); err != nil {
		return err
	}
	if len(volume.Attachments) > 1 || volume.State != domain.StateReserved {
		return ErrVolumeStateConflict
	}
	if err := checkReimageImage(image, volume.Size); err != nil {
		return err
	}
	volume.Bootable = true
	volume.ImageMetadata = imageSourceOf(image).Metadata()
	s.updateState(volume, volume.State)
	return nil
}

func (s *Service) reimageImage(projectID string, admin bool, imageID string) (imagedomain.Image, error) {
	if s.images == nil {
		return imagedomain.Image{}, ReimageImageNotFoundError{ImageID: imageID}
	}
	image, err := s.sourceImage(projectID, admin, imageID)
	if err != nil || image.ID != imageID {
		return imagedomain.Image{}, ReimageImageNotFoundError{ImageID: imageID}
	}
	return image, nil
}

func (s *Service) checkReimageSnapshot(projectID string, admin bool, image imagedomain.Image, volumeSize int) error {
	encoded, ok := image.Properties["block_device_mapping"]
	if !ok {
		return nil
	}
	var mappings []map[string]any
	if err := json.Unmarshal([]byte(encoded), &mappings); err != nil {
		return ErrReimageImageMappingMalformed
	}
	for _, mapping := range mappings {
		if mapping["source_type"] != "snapshot" || !bootIndexZero(mapping["boot_index"]) {
			continue
		}
		size, sized := mapping["volume_size"].(float64)
		if !sized {
			return ErrReimageImageMappingMalformed
		}
		if size > float64(volumeSize) {
			return ReimageSnapshotSizeError{ImageSize: string(mustJSON(mapping["volume_size"])), VolumeSize: volumeSize}
		}
		snapshotID, named := mapping["snapshot_id"].(string)
		if _, found := s.readableSnapshot(projectID, admin, snapshotID); !found || !named {
			if !named {
				snapshotID = "None"
			}
			return ImageSnapshotNotFoundError{SnapshotID: snapshotID}
		}
		return nil
	}
	return nil
}

func checkReimageImage(image imagedomain.Image, volumeSize int) error {
	if image.Status() != "active" {
		return ReimageImageError{Message: "Invalid input received: Image " + image.ID + " is not active."}
	}
	if sizeGiB := ceilGiB(image.Size); sizeGiB > int64(volumeSize) {
		return ReimageImageError{Message: fmt.Sprintf(
			"Invalid input received: Size of specified image %dGB is larger than volume size %dGB.",
			sizeGiB, volumeSize)}
	}
	if volumeSize < image.MinDiskGiB {
		return ReimageImageError{Message: fmt.Sprintf(
			"Invalid input received: Volume size %dGB cannot be smaller than the image minDisk size %dGB.",
			volumeSize, image.MinDiskGiB)}
	}
	return checkImageVirtualSize(image, volumeSize)
}

func checkImageVirtualSize(image imagedomain.Image, volumeSize int) error {
	if virtualGiB := ceilGiB(image.VirtualSize); image.VirtualSize > 0 && virtualGiB > int64(volumeSize) {
		return ReimageImageError{Message: fmt.Sprintf(
			"Image %s is unacceptable: Image virtual size is %dGB and doesn't fit in a volume of size %dGB.",
			image.ID, virtualGiB, volumeSize)}
	}
	return nil
}

func ceilGiB(size int64) int64 {
	return (size + bytesPerGiB - 1) / bytesPerGiB
}

func imageSourceOf(image imagedomain.Image) domain.ImageSource {
	return domain.ImageSource{
		ID:              image.ID,
		Name:            image.Name,
		Checksum:        image.Checksum,
		ContainerFormat: image.ContainerFormat,
		DiskFormat:      image.DiskFormat,
		Size:            image.Size,
		MinDiskGiB:      image.MinDiskGiB,
		MinRAMMiB:       image.MinRAMMiB,
		Properties:      maps.Clone(image.Properties),
	}
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}
