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
func (s *Service) CheckStage(caller Caller, imageID string) error {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, err := s.checkStage(access, imageID)
	return err
}

// Stage keeps the payload for a later glance-direct import.
func (s *Service) Stage(caller Caller, imageID, data string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()
	image, err := s.checkStage(access, imageID)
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
func (s *Service) Import(caller Caller, imageID string, task ImportCaller) error {
	access := authorize(caller)
	projectID := access.projectID
	s.mu.Lock()
	defer s.mu.Unlock()
	image, err := s.checkImport(access, imageID)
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
		s.recordImportTask(projectID, imageID, task, ImportTaskFailureMessage)
		return nil
	}
	setPayload(&image, data)
	s.images[imageID] = image
	s.payloads[imageID] = data
	s.recordImportTask(projectID, imageID, task, "")
	return nil
}

// CheckImport applies the import state and policy checks without importing.
func (s *Service) CheckImport(caller Caller, imageID string) error {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, err := s.checkImport(access, imageID)
	return err
}

// checkImport runs with the lock held.
func (s *Service) checkImport(access access, imageID string) (domain.Image, error) {
	image, err := s.viewableImage(access.viewer(), imageID)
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
	}
	if err := access.enforceImage("modify_image", image); err != nil {
		return domain.Image{}, err
	}
	return image, nil
}

// checkStage runs with the lock held.
func (s *Service) checkStage(access access, imageID string) (domain.Image, error) {
	image, err := s.authorizedImage(access, "modify_image", imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if !image.Queued || image.Staged || image.Deactivated {
		return domain.Image{}, &StatusTransitionError{From: image.Status(), To: "uploading"}
	}
	return image, nil
}
