package image

import (
	"crypto/md5"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const hashAlgo = "sha512"

var (
	ErrImageUploadState   = errors.New("image must be queued for upload")
	ErrImageUploadFormats = errors.New("image container and disk formats are required for upload")
)

type MissingFormatsError struct{ Properties []string }

func (e *MissingFormatsError) Error() string {
	noun := "Property "
	if len(e.Properties) > 1 {
		noun = "Properties "
	}
	return noun + strings.Join(e.Properties, ", ") + " must be set prior to saving data."
}

func (e *MissingFormatsError) Unwrap() error { return ErrImageUploadFormats }

// InvalidImageDataError reports uploaded data that Glance's format inspection rejects.
type InvalidImageDataError struct {
	Reason error
}

func (e *InvalidImageDataError) Error() string {
	return e.Reason.Error()
}

func (e *InvalidImageDataError) Unwrap() error {
	return e.Reason
}

// CheckUpload checks upload eligibility before reading the payload.
func (s *Service) CheckUpload(caller Caller, imageID string) error {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.authorizedImage(access, "upload_image", imageID)
	if err != nil {
		return err
	}
	return checkUploadState(image)
}

// Upload activates a queued image and publishes its bytes, checksum, and hash together.
func (s *Service) Upload(projectID, imageID, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.ownedImage(projectID, imageID)
	if err != nil {
		return err
	}
	return s.upload(image, data)
}

func (s *Service) UploadImage(caller Caller, imageID, data string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.authorizedImage(access, "upload_image", imageID)
	if err != nil {
		return err
	}
	return s.upload(image, data)
}

func (s *Service) upload(image domain.Image, data string) error {
	if err := checkUploadState(image); err != nil {
		return err
	}
	imageID := image.ID
	if _, err := domain.InspectData(image.ContainerFormat, image.DiskFormat, data); err != nil {
		setHashes(&image, data)
		image.UpdatedAt = s.now().UTC()
		s.images[imageID] = image
		return &InvalidImageDataError{Reason: err}
	}
	image.Queued = false
	setPayload(&image, data)
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	s.payloads[imageID] = data
	return nil
}

// RestoreQueued records that a queued image received data that was refused before it was kept.
func (s *Service) RestoreQueued(imageID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, found := s.images[imageID]
	if !found || !image.Queued {
		return
	}
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
}

func checkUploadState(image domain.Image) error {
	if !image.Queued || image.Deactivated {
		return fmt.Errorf("%w: %w", ErrImageUploadState,
			&StatusTransitionError{From: image.Status(), To: "saving"})
	}
	var missing []string
	if image.DiskFormat == "" {
		missing = append(missing, "disk_format")
	}
	if image.ContainerFormat == "" {
		missing = append(missing, "container_format")
	}
	if len(missing) != 0 {
		return &MissingFormatsError{Properties: missing}
	}
	return nil
}

func setPayload(image *domain.Image, data string) {
	image.Size = int64(len(data))
	image.VirtualSize = domain.VirtualSize(image.ContainerFormat, image.DiskFormat, data)
	setHashes(image, data)
}

func setHashes(image *domain.Image, data string) {
	checksum := md5.Sum([]byte(data))
	hash := sha512.Sum512([]byte(data))
	image.Checksum = hex.EncodeToString(checksum[:])
	image.HashAlgo = hashAlgo
	image.HashValue = hex.EncodeToString(hash[:])
}
