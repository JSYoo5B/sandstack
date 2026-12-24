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
	ImportTaskProperty       = "os_glance_import_task"
	ImportTaskFailureMessage = "Task failed due to Internal Error"
)

var (
	ErrImportActive          = errors.New("image with status active cannot be target for import")
	ErrImportNotStaged       = errors.New("image needs to be staged before glance-direct import")
	ErrImportContainerFormat = errors.New("container format needs to be set before import")
	ErrImportDiskFormat      = errors.New("disk format needs to be set before import")
	ErrImportNotPending      = errors.New("image has no pending import")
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

// Import starts the import task of a staged image and finishes it at once unless imports are held.
func (s *Service) Import(caller Caller, imageID string, task ImportCaller) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()
	image, err := s.checkImport(access, imageID)
	if err != nil {
		return err
	}
	image.Staged = false
	image.Importing = true
	image.Properties = maps.Clone(image.Properties)
	if image.Properties == nil {
		image.Properties = map[string]string{}
	}
	image.Properties[ImportTaskProperty] = s.startImportTask(access.projectID, imageID, task)
	image.Properties[ImportingStoresProperty] = ""
	image.Properties[FailedImportProperty] = ""
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	if !s.holdImports {
		s.finishImport(image, false)
	}
	return nil
}

// SetHoldImports keeps later imports processing until FinishImport.
func (s *Service) SetHoldImports(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.holdImports = enabled
}

// FinishImport completes or fails the held import of an image.
func (s *Service) FinishImport(imageID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, exists := s.images[imageID]
	if !exists {
		return ErrImageNotFound
	}
	if _, pending := image.Properties[ImportTaskProperty]; !image.Importing || !pending {
		return ErrImportNotPending
	}
	s.finishImport(image, failed)
	return nil
}

// finishImport runs with the lock held. A failed import leaves the image
// importing, because the flow reverts only the steps it reached.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/async_/flows/api_image_import.py#L501-L745
func (s *Service) finishImport(image domain.Image, failed bool) {
	data := s.staged[image.ID]
	delete(s.staged, image.ID)
	taskID := image.Properties[ImportTaskProperty]
	image.Properties = maps.Clone(image.Properties)
	delete(image.Properties, ImportTaskProperty)
	image.UpdatedAt = s.now().UTC()
	if !failed {
		_, err := domain.InspectData(image.ContainerFormat, image.DiskFormat, data)
		failed = err != nil
	}
	if !failed {
		image.Importing = false
		setPayload(&image, data)
		s.payloads[image.ID] = data
	}
	s.images[image.ID] = image
	s.finishImportTask(taskID, failed)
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
