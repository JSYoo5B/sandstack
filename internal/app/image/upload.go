package image

import (
	"crypto/md5"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const hashAlgo = "sha512"

var (
	ErrImageUploadState   = errors.New("image must be queued for upload")
	ErrImageUploadFormats = errors.New("image container and disk formats are required for upload")
)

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
func (s *Service) CheckUpload(projectID, imageID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, err := s.checkUpload(projectID, imageID)
	return err
}

// Upload activates a queued image and publishes its bytes, checksum, and hash together.
func (s *Service) Upload(projectID, imageID, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	image, err := s.checkUpload(projectID, imageID)
	if err != nil {
		return err
	}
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

// checkUpload validates the current image with the lock held.
func (s *Service) checkUpload(projectID, imageID string) (domain.Image, error) {
	image, err := s.ownedImage(projectID, imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if !image.Queued || image.Deactivated {
		return domain.Image{}, fmt.Errorf("%w: %w", ErrImageUploadState,
			&StatusTransitionError{From: image.Status(), To: "saving"})
	}
	if image.ContainerFormat == "" || image.DiskFormat == "" {
		return domain.Image{}, ErrImageUploadFormats
	}
	return image, nil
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
