package volume

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrVolumeSmallerThanSnapshot = errors.New("volume size is smaller than the source snapshot")

type VolumeSmallerThanSnapshotError struct {
	Size         int
	SnapshotSize int
}

func (e VolumeSmallerThanSnapshotError) Error() string {
	return fmt.Sprintf("Invalid input received: Volume size '%d'GB cannot be smaller than the snapshot size %dGB. "+
		"They must be >= original snapshot size.", e.Size, e.SnapshotSize)
}

func (e VolumeSmallerThanSnapshotError) Is(target error) bool {
	return target == ErrVolumeSmallerThanSnapshot
}

func (s *Service) Create(projectID, userID, name, description string, size int) (domain.Volume, error) {
	return s.CreateWithMetadata(projectID, userID, name, description, size, nil)
}

func (s *Service) CreateWithMetadata(
	projectID, userID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	return s.createBlank(owner{projectID: projectID, userID: userID}, "", name, description, size, metadata)
}

func (s *Service) createBlank(
	creator owner, typeID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	if size <= 0 {
		return domain.Volume{}, ErrInvalidVolumeSize
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptCreationLocked(s.createVolume(creator, name, description, size, metadata, volumeSource{typeID: typeID}))
}

// CreateFromSnapshot uses the snapshot's size when size is omitted (zero).
func (s *Service) CreateFromSnapshot(
	projectID, userID, snapshotID, name, description string,
	size int,
) (domain.Volume, error) {
	return s.CreateFromSnapshotWithMetadata(projectID, userID, snapshotID, name, description, size, nil)
}

// CreateFromSnapshotWithMetadata assigns the requested metadata to the new volume.
func (s *Service) CreateFromSnapshotWithMetadata(
	projectID, userID, snapshotID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	return s.createFromSnapshot(owner{projectID: projectID, userID: userID}, "", snapshotID, name, description, size, metadata)
}

func (s *Service) createFromSnapshot(
	creator owner, typeID, snapshotID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.readableSnapshot(creator.projectID, creator.admin, snapshotID)
	if !ok {
		return domain.Volume{}, ErrSnapshotNotFound
	}
	if err := s.checkSourceTypeLocked(typeID, s.volumes[snapshot.VolumeID].TypeID, false); err != nil {
		return domain.Volume{}, err
	}
	if snapshot.State != domain.StateAvailable {
		return domain.Volume{}, ErrSnapshotStateConflict
	}
	if size == 0 {
		size = snapshot.Size
	}
	if size <= 0 {
		return domain.Volume{}, ErrInvalidVolumeSize
	}
	if size < snapshot.Size {
		return domain.Volume{}, VolumeSmallerThanSnapshotError{Size: size, SnapshotSize: snapshot.Size}
	}
	if typeID == "" {
		typeID = s.volumes[snapshot.VolumeID].TypeID
	}
	source := volumeSource{
		snapshotID: snapshotID, typeID: typeID, bootable: s.volumes[snapshot.VolumeID].Bootable,
	}
	return s.acceptCreationLocked(s.createVolume(creator, name, description, size, metadata, source))
}

type owner struct {
	projectID         string
	userID            string
	requestID         string
	groupID           string
	sizeTypeID        string
	zone              string
	fromGroupSnapshot bool
	admin             bool
	// groupRefusal is raised once the other sources and the size are accepted.
	groupRefusal error

	emptyName        bool
	emptyDescription bool
}

type volumeSource struct {
	snapshotID    string
	volumeID      string
	imageMetadata map[string]string
	bootable      bool
	typeID        string
}

// createVolume runs with the service's write lock held.
func (s *Service) createVolume(
	creator owner,
	name, description string,
	size int,
	metadata map[string]string,
	source volumeSource,
) (domain.Volume, error) {
	if creator.groupRefusal != nil {
		return domain.Volume{}, creator.groupRefusal
	}
	if err := s.checkTypeSizeLocked(creator.sizeTypeID, size); err != nil {
		return domain.Volume{}, err
	}
	if zones, limited := s.typeAvailabilityZones(source.typeID); limited &&
		!slices.Contains(zones, StandardAvailabilityZone) {
		return domain.Volume{}, TypeAvailabilityZonesError{Zones: zones}
	}
	if err := s.checkCreateZoneLocked(creator, source); err != nil {
		return domain.Volume{}, err
	}
	keyID, err := s.newVolumeEncryptionKeyID(source.typeID)
	if err != nil {
		return domain.Volume{}, err
	}
	checkQuota := s.checkVolumeQuotaLocked
	if creator.fromGroupSnapshot {
		checkQuota = s.checkGroupSnapshotMemberQuotaLocked
	}
	if err := checkQuota(creator.projectID, source.typeID, size); err != nil {
		return domain.Volume{}, err
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Volume{}, err
	}
	volume := domain.Volume{
		ID:                   id,
		Name:                 domain.NullableText{Value: name, Valid: name != "" || creator.emptyName},
		Description:          domain.NullableText{Value: description, Valid: description != "" || creator.emptyDescription},
		ProjectID:            creator.projectID,
		UserID:               creator.userID,
		SnapshotID:           source.snapshotID,
		SourceVolumeID:       source.volumeID,
		GroupID:              creator.groupID,
		Size:                 size,
		TypeID:               source.typeID,
		Multiattach:          s.multiattachType(source.typeID),
		EncryptionKeyID:      keyID,
		CreatedAt:            s.now().UTC(),
		State:                domain.StateCreating,
		Metadata:             maps.Clone(metadata),
		PendingImageMetadata: source.imageMetadata,
		Bootable:             source.bootable,
		BootableOnProvision:  source.volumeID != "" && source.bootable || len(source.imageMetadata) > 0,
	}
	if index := s.groupIndexLocked(creator.groupID); index >= 0 && !s.groups[index].Scheduled {
		return domain.Volume{}, s.abandonVolumeLocked(volume)
	}
	detail := s.scheduleFailureLocked(source.typeID, size)
	s.volumes[id] = volume
	if creator.fromGroupSnapshot {
		s.offsetQuotaUsageLocked(creator.projectID, map[string]int{
			"gigabytes": -size, "gigabytes_" + s.VolumeTypeName(source.typeID): -size,
		})
	}
	accepted := cloneVolume(volume)
	if detail != "" {
		volume.State, volume.Unscheduled = domain.StateError, true
		volume.UpdatedAt = volume.CreatedAt
		s.volumes[id] = volume
		s.recordMessageLocked(messageOrigin{creator.projectID, creator.requestID}, messageVolumeResource, id,
			messageScheduleAction, detail)
	} else {
		s.creations[id] = pendingCreation{work: domain.StateCreating}
	}
	return accepted, nil
}

// abandonVolumeLocked keeps a volume whose group has no host. Cinder finds that
// out after committing the quota, so it returns the quota but leaves the volume
// in creating.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L629-L642
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L759-L782
func (s *Service) abandonVolumeLocked(volume domain.Volume) error {
	volume.Unscheduled = true
	s.volumes[volume.ID] = volume
	typeName := s.VolumeTypeName(volume.TypeID)
	s.offsetQuotaUsageLocked(volume.ProjectID, map[string]int{
		"volumes": -1, "volumes_" + typeName: -1,
		"gigabytes": -volume.Size, "gigabytes_" + typeName: -volume.Size,
	})
	return errGroupWithoutHost
}

type CreateRequest struct {
	VolumeType string
	// ImageID holds an image ID, a URL that ends in one, or an image name.
	ImageID string
	// EmptyImageID marks an empty image reference, which matches no image.
	EmptyImageID     bool
	SnapshotID       string
	SourceVolumeID   string
	Name             string
	Description      string
	EmptyName        bool
	EmptyDescription bool
	Size             int
	Metadata         map[string]string
	BackupID         string
	RequestID        string
	GroupID          *string
	// ConsistencyID names a group too. It is looked up first, and GroupID wins over it.
	ConsistencyID *string
	// GroupIDList and BackupIDList mark a list of IDs, which no database compares with an ID.
	GroupIDList          bool
	BackupIDList         bool
	Admin                bool
	ImageSnapshots       bool
	AvailabilityZone     string
	Multiattach          bool
	Authorize            func(fromImage bool) error
	AuthorizeMultiattach func() error
}

var (
	ErrResourceIDList     = errors.New("a list is not a resource ID")
	ErrVolumeSizeRequired = errors.New("volume size is required")
	ErrMultiattachRemoved = errors.New("multiattach parameter has been removed. The default behavior is to use " +
		"multiattach enabled volume types. Contact your administrator to create a multiattach enabled volume " +
		"type and use it to create multiattach volumes.")
)

// MissingGroupError names the group that a create request does not find.
type MissingGroupError struct {
	ID string
}

func (e MissingGroupError) Error() string { return "Group " + e.ID + " could not be found." }

func (e MissingGroupError) Unwrap() error { return ErrGroupNotFound }

type UnknownVolumeZoneError struct {
	Zone string
}

func (e UnknownVolumeZoneError) Error() string {
	return "Availability zone '" + e.Zone + "' is invalid."
}

// A group sets the zone itself, and a source gives its zone when the request names none.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L255-L353
func (s *Service) checkCreateZoneLocked(creator owner, source volumeSource) error {
	parentID, kind := source.volumeID, "source volume"
	if source.snapshotID != "" {
		parentID, kind = s.snapshots[source.snapshotID].VolumeID, "snapshot"
	}
	parentZone := VolumeAvailabilityZone(s.volumes[parentID])
	zone := StandardAvailabilityZone
	if creator.groupID == "" {
		zone = cmp.Or(creator.zone, parentZone, StandardAvailabilityZone)
	}
	if zone != StandardAvailabilityZone {
		return UnknownVolumeZoneError{Zone: zone}
	}
	if parentZone != "" && parentZone != zone {
		return GroupRefusalError{
			Message: "Invalid input received: Volume must be in the same availability zone as the " + kind}
	}
	return nil
}

// CreateVolume resolves the requested type before selecting the volume source.
// An omitted type inherits the source volume or snapshot type, or defaults to the
// project's default type or standard.
func (s *Service) CreateVolume(projectID, userID string, request CreateRequest) (domain.Volume, error) {
	typeID, err := s.resolveCreateVolumeType(TypeViewer{ProjectID: projectID, Admin: request.Admin}, request.VolumeType)
	if err != nil {
		return domain.Volume{}, err
	}
	creator := owner{
		projectID: projectID, userID: userID, requestID: request.RequestID, sizeTypeID: typeID, admin: request.Admin,
		emptyName: request.EmptyName, emptyDescription: request.EmptyDescription, zone: request.AvailabilityZone,
	}
	request, err = s.resolveSources(projectID, request)
	if err != nil {
		return domain.Volume{}, err
	}
	if request.Multiattach {
		return domain.Volume{}, ErrMultiattachRemoved
	}
	if request.Authorize != nil {
		if err := request.Authorize(request.ImageID != ""); err != nil {
			return domain.Volume{}, err
		}
	}
	if request.Size == 0 && request.SnapshotID == "" && request.SourceVolumeID == "" && request.BackupID == "" {
		return domain.Volume{}, ErrVolumeSizeRequired
	}
	if err := s.checkRequestedTypeSize(typeID, projectID, request); err != nil {
		return domain.Volume{}, err
	}
	if request.GroupID != nil {
		creator.groupID = *request.GroupID
		if creator.groupRefusal, err = s.checkGroupVolumeType(creator.groupID, typeID); err != nil {
			return domain.Volume{}, err
		}
	}
	if err := checkExclusiveSources(request); err != nil {
		return domain.Volume{}, err
	}
	defaultTypeID := typeID
	if defaultTypeID == "" {
		defaultTypeID = s.projectDefaultTypeID(projectID)
	}
	if request.VolumeType == "" && request.ImageID != "" {
		imageTypeID, err := s.imageVolumeTypeID(projectID, request.Admin, request.ImageID)
		if err != nil {
			return domain.Volume{}, err
		}
		if imageTypeID != "" {
			defaultTypeID = imageTypeID
		}
	}
	createdTypeID := s.createdTypeID(projectID, defaultTypeID, request)
	viewer := TypeViewer{ProjectID: projectID, Admin: request.Admin}
	if err := s.checkCreatedTypeAccess(viewer, createdTypeID); err != nil {
		return domain.Volume{}, err
	}
	if request.AuthorizeMultiattach != nil && s.multiattachType(createdTypeID) {
		if err := request.AuthorizeMultiattach(); err != nil {
			return domain.Volume{}, err
		}
	}
	switch {
	case request.ImageID != "":
		return s.createFromImage(creator, defaultTypeID, request.ImageID,
			request.Name, request.Description, request.Size, request.Metadata)
	case request.BackupID != "":
		return s.createFromBackup(creator, defaultTypeID, request.BackupID,
			request.Name, request.Description, request.Size, request.Metadata)
	case request.SnapshotID != "":
		return s.createFromSnapshot(creator, typeID, request.SnapshotID,
			request.Name, request.Description, request.Size, request.Metadata)
	case request.SourceVolumeID != "":
		return s.createFromVolume(creator, typeID, request.SourceVolumeID,
			request.Name, request.Description, request.Size, request.Metadata)
	default:
		return s.createBlank(creator, defaultTypeID, request.Name, request.Description, request.Size, request.Metadata)
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L271-L272
func (s *Service) checkRequestedTypeSize(typeID, projectID string, request CreateRequest) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	size := request.Size
	if snapshot, ok := s.readableSnapshot(projectID, request.Admin, request.SnapshotID); size == 0 && ok {
		size = snapshot.Size
	}
	if source, ok := s.readableVolume(projectID, request.Admin, request.SourceVolumeID); size == 0 && ok {
		size = source.Size
	}
	if backup, ok := s.readableBackup(projectID, request.Admin, request.BackupID); size == 0 && ok {
		size = backup.Size
	}
	if size <= 0 {
		return nil
	}
	return s.checkTypeSizeLocked(typeID, size)
}

// ErrMultipleVolumeSources reports a create that names more than one source
// after each named source has been found.
var ErrMultipleVolumeSources = errors.New("volume creation accepts only one source")

// resolveSources looks up each named source in Cinder's order and replaces an
// image reference with the image's ID, or with its boot snapshot.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L403-L446
func (s *Service) resolveSources(projectID string, request CreateRequest) (CreateRequest, error) {
	s.mu.RLock()
	_, snapshotFound := s.readableSnapshot(projectID, request.Admin, request.SnapshotID)
	_, volumeFound := s.readableVolume(projectID, request.Admin, request.SourceVolumeID)
	_, backupFound := s.readableBackup(projectID, request.Admin, request.BackupID)
	missingGroup := func(id *string) bool {
		return id != nil && !s.groupReadableLocked(projectID, request.Admin, *id)
	}
	consistencyMissing, groupMissing := missingGroup(request.ConsistencyID), missingGroup(request.GroupID)
	s.mu.RUnlock()
	switch {
	case request.SnapshotID != "" && !snapshotFound:
		return CreateRequest{}, ErrSnapshotNotFound
	case request.SourceVolumeID != "" && !volumeFound:
		return CreateRequest{}, ErrVolumeSourceNotFound
	case consistencyMissing:
		return CreateRequest{}, MissingGroupError{ID: *request.ConsistencyID}
	case groupMissing:
		return CreateRequest{}, MissingGroupError{ID: *request.GroupID}
	case request.GroupIDList:
		return CreateRequest{}, ErrResourceIDList
	}
	if request.GroupID == nil {
		request.GroupID = request.ConsistencyID
	}
	if request.EmptyImageID {
		return CreateRequest{}, ErrVolumeSourceImageUnavailable
	}
	if request.ImageID != "" {
		imageID, err := s.resolveImageReference(projectID, request.Admin, request.ImageID)
		if err != nil {
			return CreateRequest{}, err
		}
		request.ImageID = imageID
		snapshotID, found, err := s.imageBootSnapshot(projectID, request.Admin, imageID)
		if err != nil {
			return CreateRequest{}, err
		}
		if found && request.ImageSnapshots {
			request.SnapshotID, request.ImageID = snapshotID, ""
		}
	}
	if request.BackupIDList {
		return CreateRequest{}, ErrResourceIDList
	}
	if request.BackupID != "" && !backupFound {
		return CreateRequest{}, ErrBackupNotFound
	}
	return request, nil
}

func checkExclusiveSources(request CreateRequest) error {
	named := 0
	for _, id := range []string{request.SnapshotID, request.SourceVolumeID, request.ImageID, request.BackupID} {
		if id != "" {
			named++
		}
	}
	if named > 1 {
		return ErrMultipleVolumeSources
	}
	return nil
}

func (s *Service) groupReadableLocked(projectID string, admin bool, groupID string) bool {
	index := s.groupIndexLocked(groupID)
	return index >= 0 && (admin || s.groups[index].ProjectID == projectID)
}

// checkGroupVolumeType refuses a type the group does not support. The refusal
// of the group's status comes back separately, because Cinder checks the status
// only after the sources and the size.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L285-L296
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L454-L466
func (s *Service) checkGroupVolumeType(groupID, typeID string) (refusal, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupIndexLocked(groupID)
	if index < 0 {
		return nil, MissingGroupError{ID: groupID}
	}
	group := s.groups[index]
	switch {
	case typeID == "":
		return nil, GroupRefusalError{Message: "Invalid input received: volume_type must be provided when " +
			"creating a volume in a group."}
	case !slices.Contains(group.VolumeTypeIDs, typeID):
		return nil, GroupRefusalError{Message: "Invalid input received: Invalid volume_type provided: " +
			s.volumeTypeText(typeID) +
			" (requested type must be supported by this group)."}
	}
	if group.State != domain.StateAvailable && group.State != stateCreating {
		refusal = ErrGroupNotProceedable
	}
	return refusal, nil
}

func (s *Service) multiattachType(typeID string) bool {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, _ := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(typeID))
	return isMultiattachSpecs(volumeType.ExtraSpecs)
}

func isMultiattachSpecs(specs map[string]domain.NullableText) bool {
	value := specs["multiattach"]
	return value.Valid && value.Value == "<is> True"
}

func (s *Service) createdTypeID(projectID, defaultTypeID string, request CreateRequest) string {
	if request.VolumeType != "" {
		return defaultTypeID
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if snapshot, ok := s.readableSnapshot(projectID, request.Admin, request.SnapshotID); ok {
		return s.volumes[snapshot.VolumeID].TypeID
	}
	if source, ok := s.readableVolume(projectID, request.Admin, request.SourceVolumeID); ok {
		return source.TypeID
	}
	return defaultTypeID
}
