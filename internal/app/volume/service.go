package volume

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeNotFound      = errors.New("volume not found")
	ErrVolumeStateConflict = errors.New("volume state does not permit the operation")
	ErrInvalidVolumeSize   = errors.New("volume size must be positive")
	ErrVolumeIDGeneration  = errors.New("volume ID generation failed")
	ErrDetailUnavailable   = errors.New("volume detail temporarily unavailable")
	ErrListUnavailable     = errors.New("volume list temporarily unavailable")
)

const volumeIDAttempts = 8

var volumeIDPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type Service struct {
	mu                sync.RWMutex
	seed              domain.Volume
	now               func() time.Time
	newID             func() string
	images            imageLookup
	uploads           imageUploads
	servers           attachedServers
	volumes           map[string]domain.Volume
	snapshots         map[string]domain.Snapshot
	backups           map[string]domain.Backup
	transfers         map[string]domain.Transfer
	newAuthKey        func() string
	attachmentVolumes map[string]string
	orphaned          []domain.Attachment
	// guestDevices are the device names a server's boot disks take.
	guestDevices               map[string]GuestDevices
	extensions                 map[string][]pendingExtension
	origins                    map[string]messageOrigin
	reimages                   map[string]pendingReimage
	creations                  map[string]pendingCreation
	migrations                 map[string]domain.State
	migrationSwaps             sync.Mutex
	unavailableDetails         sync.Map
	unavailableLists           map[string]struct{}
	staleDetails               map[string]domain.Volume
	unavailableSnapshotDetails map[string]struct{}
	unmanaged                  map[string]unmanagedVolume
	quotaLimits                map[string]map[string]int
	quotaOffsets               map[string]map[string]int
	messages                   []domain.Message
	typesMu                    sync.RWMutex
	volumeTypes                []domain.VolumeType
	qosSpecs                   []domain.QoSSpecs
	typeAccess                 map[string][]string
	typeEncryptions            map[string]domain.TypeEncryption
	projectDefaultTypes        map[string]string
	serviceStates              map[string]blockServiceState
	quotaClasses               map[string]map[string]int
	groups                     []domain.Group
	groupSnapshots             []domain.GroupSnapshot
	groupTypes                 []domain.GroupType
	completesOperations        bool
}

// New takes a seeded volume and a non-nil clock. The generator supplies
// lowercase UUIDs for new resources, or an empty string on failure.
func New(seed domain.Volume, now func() time.Time, newID func() string) *Service {
	return NewWithImageLookup(seed, now, newID, nil)
}

// NewWithImageLookup also enables creation from a scoped Glance image.
func NewWithImageLookup(seed domain.Volume, now func() time.Time, newID func() string, images imageLookup) *Service {
	if seed.State == "" {
		seed.State = domain.StateAvailable
	}
	service := &Service{seed: cloneVolume(seed), now: now, newID: newID, images: images}
	service.Reset()
	return service
}

func (s *Service) Get(projectID, volumeID string) (domain.Volume, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return domain.Volume{}, ErrVolumeNotFound
	}
	// Consume one failure while the read lock keeps the volume identity stable.
	if _, unavailable := s.unavailableDetails.LoadAndDelete(volumeID); unavailable {
		return domain.Volume{}, ErrDetailUnavailable
	}
	if frozen, exists := s.staleDetails[volumeID]; exists {
		return cloneVolume(frozen), nil
	}
	return cloneVolume(volume), nil
}

func (s *Service) Lookup(projectID, volumeID string) (domain.Volume, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return domain.Volume{}, ErrVolumeNotFound
	}
	return cloneVolume(volume), nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L338-L371
func (s *Service) readableVolume(projectID string, admin bool, volumeID string) (domain.Volume, bool) {
	volume, ok := s.volumes[volumeID]
	return volume, ok && (admin || volume.ProjectID == projectID)
}

func (s *Service) readableSnapshot(projectID string, admin bool, snapshotID string) (domain.Snapshot, bool) {
	snapshot, ok := s.snapshots[snapshotID]
	return snapshot, ok && (admin || snapshot.ProjectID == projectID)
}

func (s *Service) readableBackup(projectID string, admin bool, backupID string) (domain.Backup, bool) {
	backup, ok := s.backups[backupID]
	return backup, ok && (admin || backup.ProjectID == projectID)
}

func (s *Service) ownedVolume(projectID, volumeID string) (domain.Volume, bool) {
	volume, ok := s.volumes[volumeID]
	return volume, ok && volume.ProjectID == projectID
}

func (s *Service) ownedSnapshot(projectID, snapshotID string) (domain.Snapshot, bool) {
	snapshot, ok := s.snapshots[snapshotID]
	return snapshot, ok && snapshot.ProjectID == projectID
}

func (s *Service) ownedBackup(projectID, backupID string) (domain.Backup, bool) {
	backup, ok := s.backups[backupID]
	return backup, ok && backup.ProjectID == projectID
}

// allocateID runs with the service's write lock held.
func (s *Service) allocateID() (string, error) {
	if s.newID == nil {
		return "", ErrVolumeIDGeneration
	}
	for range volumeIDAttempts {
		id := s.newID()
		if !volumeIDPattern.MatchString(id) {
			return "", ErrVolumeIDGeneration
		}
		if _, exists := s.volumes[id]; exists || id == s.seed.ID {
			continue
		}
		if _, attached := s.attachmentVolumes[id]; attached {
			continue
		}
		if _, exists := s.snapshots[id]; exists {
			continue
		}
		if _, exists := s.backups[id]; exists {
			continue
		}
		if _, exists := s.transfers[id]; exists {
			continue
		}
		return id, nil
	}
	return "", ErrVolumeIDGeneration
}

func (s *Service) Delete(projectID, volumeID string) error {
	return s.deleteVolume(projectID, volumeID, false, false, false)
}

// Unmanage removes a volume without touching its backend, so a frozen backend
// does not refuse it. A refusal's user message belongs to the requester's
// project, which an administrator does not share with the volume.
func (s *Service) Unmanage(requesterProjectID, projectID, volumeID, requestID string) error {
	origin := messageOrigin{requesterProjectID, requestID}
	if err := s.refuseEncryptedUnmanage(origin, projectID, volumeID); err != nil {
		return err
	}
	return s.deleteVolume(projectID, volumeID, false, true, false)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L465-L474
func (s *Service) refuseEncryptedUnmanage(origin messageOrigin, projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok || volume.Unscheduled || volume.EncryptionKeyID == "" {
		return nil
	}
	s.recordMessageLocked(origin, messageVolumeResource, volumeID,
		messageUnmanageAction, messageUnmanageFailed)
	return ErrUnmanageEncrypted
}

// DeleteCascade also deletes the volume's snapshots when each is
// available or in error. Only an administrator may take snapshots that
// belong to another project with it.
func (s *Service) DeleteCascade(projectID, volumeID string, admin bool) error {
	return s.deleteVolume(projectID, volumeID, true, false, admin)
}

func (s *Service) deleteVolume(projectID, volumeID string, cascade, unmanage, admin bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if !unmanage && s.frozenLocked(volume.Unscheduled) {
		return ErrBackendFrozen
	}
	var snapshotIDs []string
	var grouped []domain.Snapshot
	for id, snapshot := range s.snapshots {
		if snapshot.VolumeID != volumeID {
			continue
		}
		inGroup := snapshot.GroupSnapshotID != ""
		settled := snapshot.State == domain.StateAvailable || snapshot.State == domain.StateError
		if !cascade || !settled || (!admin && snapshot.ProjectID != projectID) {
			return ErrVolumeHasSnapshots
		}
		if inGroup {
			grouped = append(grouped, snapshot)
		}
		snapshotIDs = append(snapshotIDs, id)
	}
	if s.dropUnplacedLocked(volume, len(snapshotIDs)) {
		return nil
	}
	deletable := volume.State == domain.StateAvailable || volume.State == domain.StateError ||
		volume.State == domain.StateErrorExtending || volume.State == domain.StateErrorRestoring ||
		volume.State == domain.StateErrorManaging
	if !deletable || s.hasAttachedStatus(volume) || volume.GroupID != "" || !migrationSettled(volume) {
		return ErrVolumeStateConflict
	}
	if len(grouped) > 0 {
		s.startCascadeLocked(snapshotIDs, slices.MinFunc(grouped, compareSnapshotAge))
		s.updateState(volume, domain.StateErrorDeleting)
		return ErrCascadeSnapshotUpdate
	}
	for _, id := range snapshotIDs {
		s.forgetSnapshotLocked(id)
	}
	if unmanage && onBackend(volume) {
		s.unmanaged[backendVolumeName(volumeID)] = unmanagedVolume{size: volume.Size}
	}
	s.orphanAttachmentsLocked(volume)
	s.removeVolumeLocked(volume)
	return nil
}

// dropUnplacedLocked deletes a volume that has no host, whatever its status or
// group, because no backend has to release it. Snapshots and attachments still
// need the volume, so it keeps one that has any.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L429-L460
func (s *Service) dropUnplacedLocked(volume domain.Volume, snapshots int) bool {
	if !volume.Unscheduled || snapshots > 0 || volume.Attached() {
		return false
	}
	s.removeVolumeLocked(volume)
	return true
}

// forgetVolumeLocked drops a volume and what is kept beside it, which a
// deletion in the middle of an operation would otherwise leave.
func (s *Service) forgetVolumeLocked(volumeID string) {
	delete(s.volumes, volumeID)
	delete(s.extensions, volumeID)
	delete(s.origins, volumeID)
	delete(s.reimages, volumeID)
	delete(s.creations, volumeID)
	delete(s.migrations, volumeID)
	s.unavailableDetails.Delete(volumeID)
	delete(s.staleDetails, volumeID)
}

func (s *Service) forgetSnapshotLocked(snapshotID string) {
	delete(s.snapshots, snapshotID)
	delete(s.origins, snapshotID)
	delete(s.creations, snapshotID)
	delete(s.unavailableSnapshotDetails, snapshotID)
}

func (s *Service) forgetBackupLocked(backupID string) {
	delete(s.backups, backupID)
	delete(s.origins, backupID)
	delete(s.creations, backupID)
}

func (s *Service) startCascadeLocked(snapshotIDs []string, refused domain.Snapshot) {
	for _, id := range snapshotIDs {
		snapshot := s.snapshots[id]
		if compareSnapshotAge(snapshot, refused) < 0 {
			snapshot.State = domain.StateDeleting
			snapshot.UpdatedAt = s.now().UTC()
			s.snapshots[id] = snapshot
		}
	}
}

func compareSnapshotAge(a, b domain.Snapshot) int {
	return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
}

func (s *Service) CompleteCreation(volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.completeCreationLocked(volumeID)
}

func (s *Service) completeCreationLocked(volumeID string) error {
	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	work := s.takeCreationLocked(volumeID, volume.State)
	switch work {
	case domain.StateCreating:
		if backup, restoring := s.restoringBackupLocked(volumeID); restoring {
			s.finishRestoreLocked(backup, volume, false)
			return nil
		}
		if err := s.finishProvisioning(&volume); err != nil {
			volume.BootableOnProvision = false
			s.updateState(volume, domain.StateError)
			return err
		}
		s.updateState(volume, domain.StateAvailable)
	case domain.StateManaging:
		return s.completeManageLocked(volume)
	case domain.StateAvailable:
		return nil
	default:
		return ErrVolumeStateConflict
	}
	return nil
}

// finishProvisioning applies bootability and publishes image metadata with the write lock held.
func (s *Service) finishProvisioning(volume *domain.Volume) error {
	if volume.SnapshotID != "" {
		snapshot, found := s.snapshots[volume.SnapshotID]
		if !found {
			return ErrVolumeStateConflict
		}
		if original := s.volumes[snapshot.VolumeID]; original.Bootable {
			volume.Bootable = true
			volume.PendingImageMetadata = snapshot.ImageMetadata
		}
	}
	publishImageMetadata(volume)
	if volume.BootableOnProvision {
		volume.Bootable = true
		volume.BootableOnProvision = false
	}
	return nil
}

func (s *Service) SetFailed(volumeID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	if !failed {
		if failedState(volume.State) {
			s.updateState(volume, settledState(volume))
		}
		return nil
	}
	switch s.takeCreationLocked(volumeID, volume.State) {
	case domain.StateCreating, domain.StateAvailable:
		volume.BootableOnProvision = false
		s.updateState(volume, domain.StateError)
	case domain.StateManaging:
		s.updateState(volume, domain.StateErrorManaging)
	case domain.StateReverting:
	default:
		if !failedState(volume.State) {
			return ErrVolumeStateConflict
		}
	}
	return nil
}

func failedState(state domain.State) bool {
	return strings.HasPrefix(string(state), "error")
}

func (s *Service) updateState(volume domain.Volume, state domain.State) {
	volume.UpdatedAt = s.now().UTC()
	volume.State = state
	s.volumes[volume.ID] = volume
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.volumes = map[string]domain.Volume{s.seed.ID: s.seed}
	s.snapshots = make(map[string]domain.Snapshot)
	s.backups = make(map[string]domain.Backup)
	s.transfers = make(map[string]domain.Transfer)
	s.attachmentVolumes = make(map[string]string)
	s.orphaned = nil
	s.guestDevices = make(map[string]GuestDevices)
	s.extensions = make(map[string][]pendingExtension)
	s.origins = make(map[string]messageOrigin)
	s.reimages = make(map[string]pendingReimage)
	s.creations = make(map[string]pendingCreation)
	s.migrations = make(map[string]domain.State)
	s.unavailableDetails.Clear()
	s.unavailableLists = make(map[string]struct{})
	s.staleDetails = make(map[string]domain.Volume)
	s.unavailableSnapshotDetails = make(map[string]struct{})
	s.unmanaged = make(map[string]unmanagedVolume)
	s.quotaLimits = make(map[string]map[string]int)
	s.quotaOffsets = make(map[string]map[string]int)
	s.serviceStates = make(map[string]blockServiceState)
	s.quotaClasses = make(map[string]map[string]int)
	s.messages = nil
	s.groups = nil
	s.groupSnapshots = nil
	s.resetGroupTypesLocked()
	s.resetVolumeTypes()
	for _, attachment := range s.seed.Attachments {
		s.attachmentVolumes[attachment.ID] = s.seed.ID
	}
}
