package volume

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	DefaultQuotaGroups             = 10
	DefaultQuotaPerVolumeGigabytes = -1
	unlimitedQuota                 = -1
	perVolumeGigabytesQuota        = "per_volume_gigabytes"
)

var typedQuotaParts = []string{"volumes", "gigabytes", "snapshots"}

// ErrQuotaValueNotComparable reports a string limit, which Cinder cannot
// compare with the current usage.
var ErrQuotaValueNotComparable = errors.New("the quota limit cannot be compared with the usage")

// QuotaBelowUsageError reports a stored limit lowered below the current usage.
type QuotaBelowUsageError struct {
	Resource string
	Usage    int
	Limit    int
}

func (e QuotaBelowUsageError) Error() string {
	return "Quota " + e.Resource + " limit must be equal or greater than existing resources. Current usage is " +
		strconv.Itoa(e.Usage) + " and the requested limit is " + strconv.Itoa(e.Limit) + "."
}

// QuotaItem is one Cinder quota resource with its limit and usage.
type QuotaItem struct {
	Resource string
	Limit    int
	InUse    int
	Reserved int
}

// QuotaChange is one requested limit. Text marks a limit sent as a JSON string.
type QuotaChange struct {
	Resource string
	Limit    int
	Text     bool
}

// QuotaResourceNames lists the global, per-volume-type, and group quota
// resources in Cinder's registration order, with types newest first.
func (s *Service) QuotaResourceNames() []string {
	names := []string{
		"volumes", perVolumeGigabytesQuota, "snapshots", "gigabytes", "backups", "backup_gigabytes",
	}
	s.typesMu.RLock()
	for _, volumeType := range s.volumeTypes {
		for _, part := range typedQuotaParts {
			names = append(names, part+"_"+volumeType.Name)
		}
	}
	s.typesMu.RUnlock()
	return append(names, "groups")
}

// QuotaDefaults returns Cinder's default quota for every resource.
func (s *Service) QuotaDefaults() []QuotaItem {
	names := s.QuotaResourceNames()
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]QuotaItem, len(names))
	for i, name := range names {
		items[i] = QuotaItem{Resource: name, Limit: s.defaultQuotaLocked(name)}
	}
	return items
}

func defaultQuota(resource string) int {
	switch resource {
	case "volumes":
		return DefaultQuotaVolumes
	case perVolumeGigabytesQuota:
		return DefaultQuotaPerVolumeGigabytes
	case "snapshots":
		return DefaultQuotaSnapshots
	case "gigabytes":
		return DefaultQuotaGigabytes
	case "backups":
		return DefaultQuotaBackups
	case "backup_gigabytes":
		return DefaultQuotaBackupGigabytes
	case "groups":
		return DefaultQuotaGroups
	}
	return unlimitedQuota
}

// Quotas returns the project's limits with its usage, counted as Limits
// counts it and split by volume type for the per-type resources.
func (s *Service) Quotas(projectID string) []QuotaItem {
	names := s.QuotaResourceNames()
	s.mu.RLock()
	defer s.mu.RUnlock()
	usage, reserved := s.quotaUsageLocked(projectID), s.quotaReservedLocked(projectID)
	items := make([]QuotaItem, len(names))
	for i, name := range names {
		items[i] = QuotaItem{Resource: name, Limit: s.quotaLimitLocked(projectID, name),
			InUse: usage[name], Reserved: reserved[name]}
	}
	return items
}

// UpdateQuotas checks every change before it stores any. A stored limit
// may not drop below usage; a resource without a stored limit is not
// checked, as Cinder compares only against existing project quotas.
func (s *Service) UpdateQuotas(projectID string, changes []QuotaChange) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	usage := s.quotaConsumedLocked(projectID)
	stored := s.quotaLimits[projectID]
	for _, change := range changes {
		if change.Resource == perVolumeGigabytesQuota {
			continue
		}
		if change.Text {
			return ErrQuotaValueNotComparable
		}
		if change.Limit == unlimitedQuota {
			continue
		}
		if _, exists := stored[change.Resource]; exists && change.Limit < usage[change.Resource] {
			return QuotaBelowUsageError{Resource: change.Resource, Usage: usage[change.Resource], Limit: change.Limit}
		}
	}
	limits := make(map[string]int, len(stored)+len(changes))
	for resource, limit := range stored {
		limits[resource] = limit
	}
	for _, change := range changes {
		limits[change.Resource] = change.Limit
	}
	s.quotaLimits[projectID] = limits
	return nil
}

// DeleteQuotas restores the defaults for every resource of the project.
func (s *Service) DeleteQuotas(projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.quotaLimits, projectID)
}

func (s *Service) quotaLimitLocked(projectID, resource string) int {
	if limit, ok := s.quotaLimits[projectID][resource]; ok {
		return limit
	}
	return s.defaultQuotaLocked(resource)
}

func (s *Service) renameTypeQuotasLocked(oldName, newName string) {
	for _, offsets := range s.quotaOffsets {
		for _, part := range typedQuotaParts {
			delete(offsets, part+"_"+oldName)
		}
	}
	for _, stored := range []map[string]map[string]int{s.quotaLimits, s.quotaClasses} {
		for owner, limits := range stored {
			renamed := make(map[string]int, len(limits))
			for resource, limit := range limits {
				for _, part := range typedQuotaParts {
					if resource == part+"_"+oldName {
						resource = part + "_" + newName
						break
					}
				}
				renamed[resource] = limit
			}
			stored[owner] = renamed
		}
	}
}

// quotaUsageLocked is the project's recorded usage with the service lock held.
func (s *Service) quotaUsageLocked(projectID string) map[string]int {
	usage := s.quotaCountedLocked(projectID)
	for name, offset := range s.quotaOffsets[projectID] {
		usage[name] = max(0, usage[name]+offset)
	}
	return usage
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L1837-L1865
func (s *Service) floorQuotaOffsetsLocked(projectID string, deltas map[string]int) {
	offsets := s.quotaOffsets[projectID]
	if len(offsets) == 0 {
		return
	}
	counted := s.quotaCountedLocked(projectID)
	for name := range deltas {
		if offset, ok := offsets[name]; ok {
			offsets[name] = max(offset, -counted[name])
		}
	}
}

func (s *Service) offsetQuotaUsageLocked(projectID string, offsets map[string]int) {
	if s.quotaOffsets[projectID] == nil {
		s.quotaOffsets[projectID] = map[string]int{}
	}
	for name, offset := range offsets {
		s.quotaOffsets[projectID][name] += offset
	}
}

func (s *Service) quotaCountedLocked(projectID string) map[string]int {
	usage := map[string]int{}
	for _, volume := range s.volumes {
		if volume.ProjectID != projectID {
			continue
		}
		typeName := s.VolumeTypeName(volume.TypeID)
		usage["volumes"]++
		usage["gigabytes"] += volume.Size
		usage["volumes_"+typeName]++
		usage["gigabytes_"+typeName] += volume.Size
	}
	for _, snapshot := range s.snapshots {
		if snapshot.ProjectID != projectID {
			continue
		}
		typeName := s.VolumeTypeName(s.volumes[snapshot.VolumeID].TypeID)
		usage["snapshots"]++
		usage["gigabytes"] += snapshot.Size
		usage["snapshots_"+typeName]++
		usage["gigabytes_"+typeName] += snapshot.Size
	}
	for _, backup := range s.backups {
		if backup.ProjectID == projectID {
			usage["backups"]++
			usage["backup_gigabytes"] += backup.Size
		}
	}
	for _, group := range s.groups {
		if group.ProjectID == projectID {
			usage["groups"]++
		}
	}
	return usage
}

// quotaReservedLocked counts what pending extensions hold, which Cinder
// reserves until they finish.
func (s *Service) quotaReservedLocked(projectID string) map[string]int {
	reserved := map[string]int{}
	for volumeID, pending := range s.extensions {
		volume, ok := s.volumes[volumeID]
		if !ok || volume.ProjectID != projectID {
			continue
		}
		for _, extension := range pending {
			reserved["gigabytes"] += extension.increase
			reserved["gigabytes_"+s.VolumeTypeName(volume.TypeID)] += extension.increase
		}
	}
	return reserved
}

// quotaConsumedLocked is what Cinder compares with a limit.
func (s *Service) quotaConsumedLocked(projectID string) map[string]int {
	consumed := s.quotaUsageLocked(projectID)
	for name, delta := range s.quotaReservedLocked(projectID) {
		consumed[name] += delta
	}
	return consumed
}

const (
	VolumeSizeQuotaKind  = "VolumeSizeExceedsAvailableQuota"
	VolumeLimitQuotaKind = "VolumeLimitExceeded"
	quotaOverflowKind    = "QuotaUsageOverflow"
)

// QuotaExceededError is Cinder's quota fault for a request beyond a limit.
type QuotaExceededError struct {
	Kind    string
	Message string
}

func (e QuotaExceededError) Error() string { return e.Kind + ": " + e.Message }

func (s *Service) SnapshotsWithinQuota(projectID string, count int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	limit := s.quotaLimitLocked(projectID, "snapshots")
	return limit < 0 || s.quotaConsumedLocked(projectID)["snapshots"]+count <= limit
}

// checkCreateQuotaLocked reserves nothing; it reports the first resource,
// in sorted order, whose limit the deltas would exceed.
func (s *Service) checkCreateQuotaLocked(projectID, resource string, size int, deltas map[string]int) error {
	return s.checkReservationLocked(projectID, resource, size, deltas, nil)
}

// checkReservationLocked counts pending deltas as usage, as Cinder counts
// reservations made earlier in the same request.
func (s *Service) checkReservationLocked(
	projectID, resource string, size int, deltas, pending map[string]int,
) error {
	s.floorQuotaOffsetsLocked(projectID, deltas)
	usage := s.quotaConsumedLocked(projectID)
	for name, delta := range pending {
		usage[name] += delta
	}
	if err := quotaOverflow(deltas, usage); err != nil {
		return err
	}
	var overs []string
	for name, delta := range deltas {
		limit := s.quotaLimitLocked(projectID, name)
		if limit >= 0 && delta >= 0 && limit < delta+usage[name] {
			overs = append(overs, name)
		}
	}
	slices.Sort(overs)
	var unexpected []string
	for _, over := range overs {
		limit := s.quotaLimitLocked(projectID, over)
		if strings.Contains(over, "gigabytes") {
			return sizeQuotaError(resource, over, size, limit, usage[over])
		}
		if strings.Contains(over, resource) {
			switch resource {
			case "volumes":
				return QuotaExceededError{Kind: VolumeLimitQuotaKind, Message: "Maximum number of volumes allowed (" +
					strconv.Itoa(limit) + ") exceeded for quota '" + over + "'."}
			case "snapshots":
				return QuotaExceededError{Kind: "SnapshotLimitExceeded",
					Message: "Maximum number of snapshots allowed (" + strconv.Itoa(limit) + ") exceeded"}
			case "backups":
				return QuotaExceededError{Kind: "BackupLimitExceeded",
					Message: "Maximum number of backups allowed (" + strconv.Itoa(limit) + ") exceeded"}
			}
		}
		unexpected = append(unexpected, over)
	}
	if len(unexpected) > 0 {
		return QuotaExceededError{Kind: "UnexpectedOverQuota",
			Message: "Unexpected over quota on " + strings.Join(unexpected, ", ") + "."}
	}
	return nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L1710-L1734
func quotaOverflow(deltas, usage map[string]int) error {
	var overflows []string
	for name, delta := range deltas {
		if delta > 0 && usage[name] > math.MaxInt32-delta {
			overflows = append(overflows, "'"+name+"'")
		}
	}
	if len(overflows) == 0 {
		return nil
	}
	slices.Sort(overflows)
	return QuotaExceededError{Kind: quotaOverflowKind, Message: "Quota usage would overflow for resources: [" +
		strings.Join(overflows, ", ") + "]. The requested operation would exceed the maximum allowed value (" +
		strconv.Itoa(math.MaxInt32) + ") for quota tracking."}
}

func sizeQuotaError(resource, name string, size, limit, consumed int) QuotaExceededError {
	sizeMessage := "Requested " + strconv.Itoa(size) + "G, quota is " + strconv.Itoa(limit) + "G and " +
		strconv.Itoa(consumed) + "G has been consumed."
	if resource == "backups" {
		return QuotaExceededError{Kind: "VolumeBackupSizeExceedsAvailableQuota",
			Message: "Requested backup exceeds allowed Backup gigabytes quota. " + sizeMessage}
	}
	return QuotaExceededError{Kind: VolumeSizeQuotaKind,
		Message: "Requested volume or snapshot exceeds allowed " + name + " quota. " + sizeMessage}
}

func perVolumeSizeError(size, limit int) QuotaExceededError {
	return QuotaExceededError{Kind: "VolumeSizeExceedsLimit",
		Message: "Requested volume size " + strconv.Itoa(size) + "G is larger than maximum allowed limit " +
			strconv.Itoa(limit) + "G."}
}

// checkVolumeQuotaLocked applies the per-volume size limit and then the
// volume, gigabyte, and per-type reservations of a new volume.
func (s *Service) checkVolumeQuotaLocked(projectID, typeID string, size int) error {
	if limit := s.quotaLimitLocked(projectID, perVolumeGigabytesQuota); limit >= 0 && size > limit {
		return perVolumeSizeError(size, limit)
	}
	typeName := s.VolumeTypeName(typeID)
	return s.checkCreateQuotaLocked(projectID, "volumes", size, map[string]int{
		"volumes": 1, "gigabytes": size, "volumes_" + typeName: 1, "gigabytes_" + typeName: size,
	})
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L678-L708
func (s *Service) checkGroupSnapshotMemberQuotaLocked(projectID, typeID string, size int) error {
	if limit := s.quotaLimitLocked(projectID, perVolumeGigabytesQuota); limit >= 0 && size > limit {
		return perVolumeSizeError(size, limit)
	}
	return s.checkCreateQuotaLocked(projectID, "volumes", size, map[string]int{
		"volumes": 1, "volumes_" + s.VolumeTypeName(typeID): 1,
	})
}

func (s *Service) checkSnapshotQuotaLocked(projectID string, volume domain.Volume) error {
	typeName := s.VolumeTypeName(volume.TypeID)
	return s.checkCreateQuotaLocked(projectID, "snapshots", volume.Size, map[string]int{
		"snapshots": 1, "gigabytes": volume.Size, "snapshots_" + typeName: 1, "gigabytes_" + typeName: volume.Size,
	})
}

func (s *Service) checkBackupQuotaLocked(projectID string, size int) error {
	return s.checkCreateQuotaLocked(projectID, "backups", size, map[string]int{
		"backups": 1, "backup_gigabytes": size,
	})
}

// checkExtendQuotaLocked applies the requester's per-volume limit to the new
// size and reserves the increase in the owner's global and per-type
// gigabytes, reporting the global gigabytes usage and limit.
func (s *Service) checkExtendQuotaLocked(requester TypeViewer, volume domain.Volume, newSize int) error {
	requesterProjectID := requester.ProjectID
	if limit := s.quotaLimitLocked(requesterProjectID, perVolumeGigabytesQuota); limit >= 0 && newSize > limit {
		return perVolumeSizeError(newSize, limit)
	}
	if err := s.checkCreatedTypeAccess(requester, volume.TypeID); err != nil {
		return err
	}
	increase := newSize - volume.Size
	typeName := s.VolumeTypeName(volume.TypeID)
	err := s.checkReservationLocked(volume.ProjectID, "volumes", increase, map[string]int{
		"gigabytes": increase, "gigabytes_" + typeName: increase,
	}, nil)
	var exceeded QuotaExceededError
	if err == nil || errors.As(err, &exceeded) && exceeded.Kind == quotaOverflowKind {
		return err
	}
	usage := s.quotaConsumedLocked(volume.ProjectID)
	return sizeQuotaError("volumes", "gigabytes", increase,
		s.quotaLimitLocked(volume.ProjectID, "gigabytes"), usage["gigabytes"])
}

// checkRetypeQuotaLocked reserves the per-type usage of the volume and its
// snapshots under the new type.
func (s *Service) checkRetypeQuotaLocked(volume domain.Volume, typeName string) error {
	gigabytes, snapshots := volume.Size, 0
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volume.ID {
			snapshots++
			gigabytes += snapshot.Size
		}
	}
	deltas := map[string]int{"volumes_" + typeName: 1, "gigabytes_" + typeName: gigabytes}
	if snapshots > 0 {
		deltas["snapshots_"+typeName] = snapshots
	}
	return s.checkReservationLocked(volume.ProjectID, "volumes", volume.Size, deltas, nil)
}

// checkTransferQuotaLocked reserves the volume and then its snapshots in
// the accepting project.
func (s *Service) checkTransferQuotaLocked(recipient TypeViewer, volume domain.Volume, noSnapshots bool) error {
	projectID := recipient.ProjectID
	if limit := s.quotaLimitLocked(projectID, perVolumeGigabytesQuota); limit >= 0 && volume.Size > limit {
		return perVolumeSizeError(volume.Size, limit)
	}
	if err := s.checkCreatedTypeAccess(recipient, volume.TypeID); err != nil {
		return err
	}
	typeName := s.VolumeTypeName(volume.TypeID)
	volumeDeltas := map[string]int{
		"volumes": 1, "gigabytes": volume.Size, "volumes_" + typeName: 1, "gigabytes_" + typeName: volume.Size,
	}
	if err := s.checkReservationLocked(projectID, "volumes", volume.Size, volumeDeltas, nil); err != nil || noSnapshots {
		return err
	}
	count, size := 0, 0
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volume.ID {
			count++
			size += snapshot.Size
		}
	}
	return s.checkReservationLocked(projectID, "snapshots", size, map[string]int{
		"snapshots": count, "gigabytes": size, "snapshots_" + typeName: count, "gigabytes_" + typeName: size,
	}, volumeDeltas)
}
