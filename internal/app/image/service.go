package image

import (
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

var (
	ErrImageNotFound            = errors.New("image not found")
	ErrImageDeactivated         = errors.New("image is deactivated")
	ErrImageProtected           = errors.New("image is protected")
	ErrDownloadUnavailable      = errors.New("image download temporarily unavailable")
	ErrDetailUnavailable        = errors.New("image detail temporarily unavailable")
	ErrListUnavailable          = errors.New("image list temporarily unavailable")
	ErrContainerFormatImmutable = errors.New("image container format cannot be changed in its current state")
	ErrDiskFormatImmutable      = errors.New("image disk format cannot be changed in its current state")
	ErrImageMarkerForbidden     = errors.New("image list marker is not accessible")
)

type Service struct {
	mu                  sync.RWMutex
	seed                domain.Image
	images              map[string]domain.Image
	deletedIDs          map[string]struct{}
	payloads            map[string]string
	staged              map[string]string
	members             map[string]map[string]domain.Member
	tasks               map[string]domain.ImportTask
	namespaces          map[string]domain.MetadefNamespace
	metadefSequence     int
	resourceTypes       []domain.MetadefResourceType
	now                 func() time.Time
	seedData            string
	newID               func() string
	downloadUnavailable bool
	unavailableDetails  map[string]struct{}
	unavailableLists    map[string]struct{}
}

// New starts a service with one seed image and a non-nil clock.
// The generator supplies lowercase UUIDs for created images.
func New(seed domain.Image, now func() time.Time, data string, newID func() string) *Service {
	seed.Tags = normalizeTags(seed.Tags)
	seed.Size = int64(len(data))
	seed.Checksum = ""
	seed.VirtualSize = 0
	seed.HashAlgo = ""
	seed.HashValue = ""
	if data != "" {
		setPayload(&seed, data)
	}
	service := &Service{seed: seed, now: now, seedData: data, newID: newID}
	service.Reset()
	return service
}

func (s *Service) Get(projectID, imageID string) (domain.Image, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.visibleImage(projectID, imageID)
	if err != nil {
		return domain.Image{}, err
	}
	return snapshot(image), nil
}

type ImageUpdate struct {
	Name            *string
	NameNull        bool
	Tags            []string
	Protected       *bool
	Hidden          *bool
	Visibility      *string
	MinDiskGiB      *int
	MinRAMMiB       *int
	ContainerFormat *string
	DiskFormat      *string
	Owner           *Owner
	Property        *PropertyChange
	// Added marks an add operation, which skips the checks Glance applies only
	// to replace.
	Added bool
	// Refusal is returned once RefusalRule, if any, allows the caller.
	Refusal     error
	RefusalRule string
}

type EncryptedImageError struct {
	Attribute string
}

func (e *EncryptedImageError) Error() string {
	return "Cannot modify " + e.Attribute + " of encrypted images."
}

// Update applies the changes in order and stores all of them or none.
func (s *Service) Update(caller Caller, imageID string, changes ...ImageUpdate) (domain.Image, error) {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.viewableImage(access.viewer(), imageID)
	if err != nil {
		return domain.Image{}, err
	}
	image := current
	for _, change := range changes {
		if image, err = applyImageUpdate(access, image, change); err != nil {
			return domain.Image{}, err
		}
	}
	if err := checkAddedProperties(current.Properties, image.Properties); err != nil {
		return domain.Image{}, err
	}
	if image.Name != current.Name || image.NameNull != current.NameNull ||
		!maps.Equal(image.NullProperties, current.NullProperties) || !slices.Equal(image.Tags, current.Tags) ||
		image.Protected != current.Protected || image.Hidden != current.Hidden ||
		image.Visibility != current.Visibility || image.MinDiskGiB != current.MinDiskGiB ||
		image.MinRAMMiB != current.MinRAMMiB || image.ContainerFormat != current.ContainerFormat ||
		image.DiskFormat != current.DiskFormat || image.ProjectID != current.ProjectID ||
		!maps.Equal(image.Properties, current.Properties) {
		image.UpdatedAt = s.now().UTC()
		s.images[imageID] = image
		return snapshot(image), nil
	}
	return snapshot(current), nil
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L833-L901
func applyImageUpdate(access access, image domain.Image, changes ImageUpdate) (domain.Image, error) {
	if changes.Refusal != nil {
		if changes.RefusalRule != "" {
			if changes.Visibility != nil {
				if err := access.enforceVisibility(*changes.Visibility, access.imageTarget(image)); err != nil {
					return domain.Image{}, err
				}
			}
			if err := access.enforceImage(changes.RefusalRule, image); err != nil {
				return domain.Image{}, err
			}
		}
		return domain.Image{}, changes.Refusal
	}
	if !changes.Added {
		if err := checkEncryptedUpdate(image, changes); err != nil {
			return domain.Image{}, err
		}
		if changes.Owner != nil && !access.admin {
			return domain.Image{}, ErrOwnerUpdateForbidden
		}
	}
	if changes.Visibility != nil {
		if err := access.enforceVisibility(*changes.Visibility, access.imageTarget(image)); err != nil {
			return domain.Image{}, err
		}
	}
	if err := access.enforceImage("modify_image", image); err != nil {
		return domain.Image{}, err
	}
	if status := image.Status(); status != "queued" && status != "importing" {
		if changes.ContainerFormat != nil {
			return domain.Image{}, ErrContainerFormatImmutable
		}
		if changes.DiskFormat != nil {
			return domain.Image{}, ErrDiskFormatImmutable
		}
	}
	if len(changes.Tags) > MaxImageTags {
		return domain.Image{}, &TagLimitError{Attempted: len(changes.Tags), Maximum: MaxImageTags}
	}
	if changes.Property != nil {
		properties, err := applyPropertyChange(image.Properties, *changes.Property)
		if err != nil {
			return domain.Image{}, err
		}
		image.Properties = properties
		image.NullProperties = markNull(image.NullProperties, *changes.Property)
	}
	if changes.ContainerFormat != nil {
		image.ContainerFormat = *changes.ContainerFormat
	}
	if changes.DiskFormat != nil {
		image.DiskFormat = *changes.DiskFormat
	}
	if changes.Name != nil {
		image.Name, image.NameNull = *changes.Name, changes.NameNull
	}
	if changes.Tags != nil {
		image.Tags = normalizeTags(changes.Tags)
	}
	if changes.Hidden != nil {
		image.Hidden = *changes.Hidden
	}
	if changes.Protected != nil {
		image.Protected = *changes.Protected
	}
	if changes.MinDiskGiB != nil {
		image.MinDiskGiB = *changes.MinDiskGiB
	}
	if changes.MinRAMMiB != nil {
		image.MinRAMMiB = *changes.MinRAMMiB
	}
	if changes.Owner != nil {
		image.ProjectID = changes.Owner.projectID()
	}
	if changes.Visibility != nil {
		if err := checkVisibility(*changes.Visibility); err != nil {
			return domain.Image{}, err
		}
		image.Visibility = *changes.Visibility
	}
	return image, nil
}

func checkEncryptedUpdate(image domain.Image, changes ImageUpdate) error {
	if image.Properties["os_encrypt_key_id"] == "" && image.Properties["cinder_encryption_key_id"] == "" {
		return nil
	}
	switch {
	case changes.Visibility != nil:
		return &EncryptedImageError{Attribute: "visibility"}
	case changes.DiskFormat != nil:
		return &EncryptedImageError{Attribute: "disk_format"}
	case changes.ContainerFormat != nil:
		return &EncryptedImageError{Attribute: "container_format"}
	}
	return nil
}

// Delete removes an owned image and keeps its ID reserved until reset.
func (s *Service) Delete(projectID, imageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.ownedImage(projectID, imageID)
	if err != nil {
		return err
	}
	return s.remove(image)
}

func (s *Service) DeleteImage(caller Caller, imageID string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.authorizedImage(access, "delete_image", imageID)
	if err != nil {
		return err
	}
	return s.remove(image)
}

func (s *Service) remove(image domain.Image) error {
	imageID := image.ID
	if image.Protected {
		return ErrImageProtected
	}
	delete(s.images, imageID)
	delete(s.payloads, imageID)
	delete(s.staged, imageID)
	delete(s.members, imageID)
	delete(s.unavailableDetails, imageID)
	if imageID == s.seed.ID {
		s.downloadUnavailable = false
	} else {
		s.deletedIDs[imageID] = struct{}{}
	}
	return nil
}

// DownloadState describes an image whose data was requested.
type DownloadState struct {
	Size  int
	Sized bool
}

// CheckDownload returns the resource length without consuming a download fault.
func (s *Service) CheckDownload(caller Caller, imageID string) (DownloadState, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.checkDownload(access, imageID)
	if err != nil {
		return DownloadState{}, err
	}
	return DownloadState{Size: int(image.Size), Sized: !image.Queued}, nil
}

// CheckStoreSelection authorizes a download that names preferred stores.
func (s *Service) CheckStoreSelection(caller Caller, imageID string) error {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.checkDownload(access, imageID)
	if err != nil {
		return err
	}
	return access.enforceImage("download_from_store", image)
}

func (s *Service) Download(projectID, imageID string) (data string, checksum string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.visibleImage(projectID, imageID)
	if err != nil {
		return "", "", err
	}
	if image.Deactivated {
		return "", "", ErrImageDeactivated
	}
	return s.download(image)
}

// DownloadImage returns the image data, reporting stored as false for an image
// that has none.
func (s *Service) DownloadImage(caller Caller, imageID string) (data, checksum string, stored bool, err error) {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.checkDownload(access, imageID)
	if err != nil {
		return "", "", false, err
	}
	data, checksum, err = s.download(image)
	_, stored = s.payloads[imageID]
	return data, checksum, stored, err
}

func (s *Service) download(image domain.Image) (data string, checksum string, err error) {
	imageID := image.ID
	if image.ID == s.seed.ID && s.downloadUnavailable {
		s.downloadUnavailable = false
		return "", "", ErrDownloadUnavailable
	}
	return s.payloads[imageID], image.Checksum, nil
}

// checkDownload validates the current image with the lock held.
func (s *Service) checkDownload(access access, imageID string) (domain.Image, error) {
	image, err := s.viewableImage(access.viewer(), imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if image.Deactivated && !access.admin {
		return domain.Image{}, ErrImageDeactivated
	}
	if err := access.enforceImage("download_image", image); err != nil {
		return domain.Image{}, err
	}
	return image, nil
}

// SetUnavailableDownload arms or cancels one failure for the next matching Download.
func (s *Service) SetUnavailableDownload(imageID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.images[imageID]; imageID != s.seed.ID || !ok {
		return ErrImageNotFound
	}
	s.downloadUnavailable = enabled
	return nil
}

// SetDeactivated changes the timestamp only when the state changes.
func (s *Service) SetDeactivated(imageID string, deactivated bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, ok := s.images[imageID]
	if imageID != s.seed.ID || !ok {
		return ErrImageNotFound
	}
	if image.Deactivated == deactivated {
		return nil
	}
	updatedAt := s.now().UTC()
	image.Deactivated = deactivated
	image.UpdatedAt = updatedAt
	s.images[imageID] = image
	return nil
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.images = map[string]domain.Image{s.seed.ID: s.seed}
	s.payloads = map[string]string{s.seed.ID: s.seedData}
	s.staged = make(map[string]string)
	s.deletedIDs = make(map[string]struct{})
	s.members = make(map[string]map[string]domain.Member)
	s.tasks = make(map[string]domain.ImportTask)
	s.namespaces = make(map[string]domain.MetadefNamespace)
	s.metadefSequence = 0
	s.resourceTypes = nil
	s.downloadUnavailable = false
	s.unavailableDetails = make(map[string]struct{})
	s.unavailableLists = make(map[string]struct{})
}

func normalizeTags(tags []string) []string {
	normalized := slices.Clone(tags)
	slices.Sort(normalized)
	return slices.Compact(normalized)
}

func snapshot(image domain.Image) domain.Image {
	image.Tags = slices.Clone(image.Tags)
	image.Properties = maps.Clone(image.Properties)
	image.NullProperties = maps.Clone(image.NullProperties)
	return image
}
