package image

import (
	"errors"
	"fmt"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	ImportMethodGlanceDirect = "glance-direct"
	ImportingStoresProperty  = "os_glance_importing_to_stores"
	FailedImportProperty     = "os_glance_failed_import"
	ImportTaskFailureMessage = "Task failed due to Internal Error"
)

var (
	ErrImportActive          = errors.New("image with status active cannot be target for import")
	ErrImportNotStaged       = errors.New("image needs to be staged before glance-direct import")
	ErrImportContainerFormat = errors.New("container format needs to be set before import")
	ErrImportDiskFormat      = errors.New("disk format needs to be set before import")
)

type StatusTransitionError struct {
	From string
	To   string
}

func (e *StatusTransitionError) Error() string {
	return fmt.Sprintf("Image status transition from %s to %s is not allowed", e.From, e.To)
}

// ImportMethods lists the enabled interoperable import methods.
func ImportMethods() []string {
	return []string{ImportMethodGlanceDirect}
}

// CheckStage checks stage eligibility before reading the payload.
func (s *Service) CheckStage(projectID, imageID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, err := s.checkStage(projectID, imageID)
	return err
}

// Stage keeps the payload for a later glance-direct import.
func (s *Service) Stage(projectID, imageID, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	image, err := s.checkStage(projectID, imageID)
	if err != nil {
		return err
	}
	image.Queued = false
	image.Staged = true
	image.Size = int64(len(data))
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	s.staged[imageID] = data
	return nil
}

// Import activates a staged image with its staged payload and records the finished task.
func (s *Service) Import(projectID, imageID string, caller ImportCaller) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	image, err := s.checkImport(projectID, imageID)
	if err != nil {
		return err
	}
	data := s.staged[imageID]
	image.Staged = false
	image.Properties = maps.Clone(image.Properties)
	if image.Properties == nil {
		image.Properties = map[string]string{}
	}
	image.Properties[ImportingStoresProperty] = ""
	image.Properties[FailedImportProperty] = ""
	image.UpdatedAt = s.now().UTC()
	delete(s.staged, imageID)
	if _, err := domain.InspectData(image.ContainerFormat, image.DiskFormat, data); err != nil {
		image.Importing = true
		s.images[imageID] = image
		s.recordImportTask(projectID, imageID, caller, ImportTaskFailureMessage)
		return nil
	}
	setPayload(&image, data)
	s.images[imageID] = image
	s.payloads[imageID] = data
	s.recordImportTask(projectID, imageID, caller, "")
	return nil
}

// CheckImport applies the import state and ownership checks without importing.
func (s *Service) CheckImport(projectID, imageID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, err := s.checkImport(projectID, imageID)
	return err
}

// checkImport runs with the lock held.
func (s *Service) checkImport(projectID, imageID string) (domain.Image, error) {
	image, err := s.visibleImage(projectID, imageID)
	if err != nil {
		return domain.Image{}, err
	}
	switch {
	case image.Status() == "active":
		return domain.Image{}, ErrImportActive
	case !image.Staged:
		return domain.Image{}, ErrImportNotStaged
	case image.ContainerFormat == "":
		return domain.Image{}, ErrImportContainerFormat
	case image.DiskFormat == "":
		return domain.Image{}, ErrImportDiskFormat
	case projectID != image.ProjectID:
		return domain.Image{}, ErrImageForbidden
	}
	return image, nil
}

// checkStage runs with the lock held.
func (s *Service) checkStage(projectID, imageID string) (domain.Image, error) {
	image, err := s.ownedImage(projectID, imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if !image.Queued || image.Staged || image.Deactivated {
		return domain.Image{}, &StatusTransitionError{From: image.Status(), To: "uploading"}
	}
	return image, nil
}
