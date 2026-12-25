package volume

import (
	"cmp"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	AttachModeUnset      = "null"
	FakeDriverVolumeType = "sandstack"
	novaComputeHost      = "sandstack"
)

var (
	ErrInvalidSortKey       = errors.New("Invalid sort key")
	ErrInvalidSortDirection = errors.New("Unknown sort direction, must be 'desc' or 'asc'.")
)

var attachmentColumns = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "id", "volume_id", "instance_uuid", "attached_host",
	"mountpoint", "attach_time", "detach_time", "attach_status", "attach_mode", "connection_info", "connector",
}

var attachmentTimeColumns = []string{"created_at", "updated_at", "deleted_at", "attach_time", "detach_time"}

var defaultSortKeys = []string{"created_at", "id"}

type AttachmentNotFoundError struct {
	ID string
}

func (e AttachmentNotFoundError) Error() string {
	return "Volume attachment could not be found with filter: attachment_id = " + e.ID + "."
}

type AttachmentErrorStateError struct {
	Operation string
	VolumeID  string
	State     domain.State
}

func (e AttachmentErrorStateError) Error() string {
	return "Volume attachments can not be " + e.Operation + " if the volume is in an error state. The Volume " +
		e.VolumeID + " currently has a status of: " + string(e.State) + " "
}

type AttachmentReserveError struct {
	VolumeID    string
	State       domain.State
	Multiattach bool
}

func (e AttachmentReserveError) Error() string {
	statuses := "available or downloading"
	if e.Multiattach {
		statuses = "available or in-use or downloading"
	}
	return "Volume " + e.VolumeID + " status must be " + statuses + " to reserve, but the current status is " +
		string(e.State) + "."
}

type AttachmentConnector struct {
	Host *string
	// HasHost reports whether the request named a host, even a null one. Cinder
	// cannot lock an update without it.
	HasHost          bool
	MountPoint       *string
	Mode             *string
	EnforceMultipath any
	// ProjectID and RequestID identify the request in the user message that a
	// failed connection leaves.
	ProjectID string
	RequestID string
}

type AttachmentCreateRequest struct {
	VolumeID          string
	InstanceUUID      string
	Connector         *AttachmentConnector
	Mode              string
	AuthorizeBootable func() error
}

type AttachmentListOptions struct {
	Filters map[string]string
	// AllProjects lists every project's attachments for an administrator,
	// narrowed to ProjectID when it is set.
	AllProjects bool
	ProjectID   *string
	SortKeys    []string
	SortDirs    []string
	Marker      *string
	Admin       bool
	Limit       int
	Offset      int
}

func (s *Service) CreateAttachment(projectID string, request AttachmentCreateRequest) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, request.VolumeID)
	if !ok {
		return domain.Attachment{}, ErrVolumeNotFound
	}
	if strings.Contains(string(volume.State), "error") {
		return domain.Attachment{}, AttachmentErrorStateError{Operation: "created", VolumeID: volume.ID, State: volume.State}
	}
	if volume.Multiattach && volume.State == domain.StateInUse && volume.Bootable && request.AuthorizeBootable != nil {
		if err := request.AuthorizeBootable(); err != nil {
			return domain.Attachment{}, err
		}
	}
	if err := reservationRefusal(volume, request.InstanceUUID); err != nil {
		return domain.Attachment{}, err
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Attachment{}, err
	}
	now := s.now().UTC()
	attachment := domain.Attachment{
		ID:             id,
		VolumeID:       volume.ID,
		ServerID:       request.InstanceUUID,
		Mode:           reservedAttachMode(volume),
		Managed:        true,
		Status:         domain.AttachStatusReserved,
		ConnectionInfo: map[string]any{},
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	response := attachment
	volume.State = reservedState(volume)
	if request.Connector != nil {
		connected, err := s.connectAttachment(volume, attachment, *request.Connector, attachment.Mode, now)
		if err != nil {
			attachment.Status = domain.AttachStatusErrorAttaching
			volume.PutAttachment(attachment)
			volume.UpdatedAt = now
			s.volumes[volume.ID] = volume
			s.attachmentVolumes[id] = volume.ID
			s.recordConnectionFailureLocked(*request.Connector, volume.ID)
			return domain.Attachment{}, err
		}
		attachment = connected
		response.ConnectionInfo = attachment.ConnectionInfo
		volume.State = domain.StateAttaching
	}
	if request.Mode != "" && reservedAttachMode(volume) == AttachModeUnset {
		attachment.Mode = request.Mode
		response.Mode = request.Mode
	}
	volume.PutAttachment(attachment)
	volume.UpdatedAt = now
	s.volumes[volume.ID] = volume
	s.attachmentVolumes[id] = volume.ID
	return response, nil
}

func (s *Service) UpdateAttachment(
	projectID, attachmentID string, connector AttachmentConnector,
) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.attachmentVolume(projectID, attachmentID)
	if !ok {
		return domain.Attachment{}, AttachmentNotFoundError{ID: attachmentID}
	}
	attachment, _ := volume.FindAttachment(attachmentID)
	if strings.Contains(string(volume.State), "error") {
		return domain.Attachment{}, AttachmentErrorStateError{Operation: "updated", VolumeID: volume.ID, State: volume.State}
	}
	if duplicateConnectors(volume) && !s.multiattachVolume(volume) {
		return domain.Attachment{}, DuplicateConnectorsError{VolumeID: volume.ID}
	}
	if !attachment.Managed {
		if pendingCompletion(volume.State) {
			return domain.Attachment{}, ActionStateError{Action: "update", Expected: "in-use or attaching", State: volume.State}
		}
		attachment = s.takeOverRecord(volume, attachment)
	}
	mode := attachment.Mode
	if mode == AttachModeUnset {
		mode = optional(connector.Mode)
	}
	now := s.now().UTC()
	response := attachment
	connected, err := s.connectAttachment(volume, attachment, connector, mode, now)
	if err != nil {
		attachment.Status = domain.AttachStatusErrorAttaching
		attachment.UpdatedAt = now
		volume.PutAttachment(attachment)
		s.volumes[volume.ID] = volume
		s.recordConnectionFailureLocked(connector, volume.ID)
		return domain.Attachment{}, err
	}
	attachment = connected
	response.ConnectionInfo = attachment.ConnectionInfo
	volume.PutAttachment(attachment)
	volume.State = domain.StateAttaching
	volume.UpdatedAt = now
	s.volumes[volume.ID] = volume
	return response, nil
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4983-L4997
func (s *Service) recordConnectionFailureLocked(connector AttachmentConnector, volumeID string) {
	s.recordMessageLocked(messageOrigin{connector.ProjectID, connector.RequestID}, messageVolumeResource, volumeID,
		messageAttachAction, messageUnknownError)
}

func (s *Service) CompleteAttachment(projectID, attachmentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.attachmentVolume(projectID, attachmentID)
	if !ok {
		return AttachmentNotFoundError{ID: attachmentID}
	}
	now := s.now().UTC()
	attachment, _ := volume.FindAttachment(attachmentID)
	attachment.Unconnected = attachment.Compute() && !attachment.Rewritten &&
		(attachment.Unconnected || attachment.Status == domain.AttachStatusReserved)
	attachment.Status = domain.AttachStatusAttached
	if attachment.Stored() {
		attachment.UpdatedAt = now
	}
	volume.PutAttachment(attachment)
	volume.State = domain.StateInUse
	volume.UpdatedAt = now
	s.volumes[volume.ID] = volume
	return nil
}

func (s *Service) DeleteAttachment(projectID, attachmentID string) ([]domain.Attachment, error) {
	return s.DeleteAttachmentFrom(UserRequest, projectID, attachmentID)
}

func (s *Service) DeleteAttachmentFrom(
	source RequestSource, projectID, attachmentID string,
) ([]domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.attachmentVolume(projectID, attachmentID)
	if !ok {
		return nil, AttachmentNotFoundError{ID: attachmentID}
	}
	if attachment, _ := volume.FindAttachment(attachmentID); connectedToServer(attachment) &&
		source != ServiceRequest {
		return nil, ComputeAttachmentError{ServerID: attachment.ServerID}
	}
	s.removeUsedAttachmentLocked(volume, attachmentID)
	remaining := []domain.Attachment{}
	for _, attachment := range s.volumes[volume.ID].Attachments {
		remaining = append(remaining, s.attachmentRecord(s.volumes[volume.ID], attachment))
	}
	return remaining, nil
}

func (s *Service) ShowAttachment(projectID, attachmentID string) (domain.Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	volume, ok := s.attachmentVolume(projectID, attachmentID)
	if !ok {
		return domain.Attachment{}, AttachmentNotFoundError{ID: attachmentID}
	}
	attachment, _ := volume.FindAttachment(attachmentID)
	return s.attachmentRecord(volume, attachment), nil
}

func (s *Service) ListProjectAttachments(projectID string, options AttachmentListOptions) ([]domain.Attachment, error) {
	for key := range options.Filters {
		if !slices.Contains(attachmentColumns, strings.TrimRight(key, "~")) {
			return []domain.Attachment{}, nil
		}
	}
	keys, dirs, err := cinderSortOrder(options.SortKeys, options.SortDirs)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	records := make([]domain.Attachment, 0, len(s.attachmentVolumes))
	var marker *domain.Attachment
	for attachmentID, volumeID := range s.attachmentVolumes {
		volume := s.volumes[volumeID]
		attachment, ok := volume.FindAttachment(attachmentID)
		if !ok {
			continue
		}
		record := s.attachmentRecord(volume, attachment)
		visible := options.AllProjects || volume.ProjectID == projectID
		if options.Marker != nil && *options.Marker == attachmentID && (visible || options.Admin) {
			marker = &record
		}
		if visible && (options.ProjectID == nil || volume.ProjectID == *options.ProjectID) &&
			attachmentMatches(record, options.Filters) {
			records = append(records, record)
		}
	}
	s.mu.RUnlock()
	if options.Marker != nil && marker == nil {
		return nil, AttachmentNotFoundError{ID: *options.Marker}
	}
	for _, key := range keys {
		if !slices.Contains(attachmentColumns, key) {
			return nil, ErrInvalidSortKey
		}
	}
	order := func(a, b domain.Attachment) int {
		for i, key := range keys {
			result := compareAttachmentColumn(a, b, key)
			if dirs[i] == "desc" {
				result = -result
			}
			if result != 0 {
				return result
			}
		}
		return 0
	}
	slices.SortFunc(records, order)
	if marker != nil {
		records = slices.DeleteFunc(records, func(record domain.Attachment) bool {
			return order(record, *marker) <= 0
		})
	}
	records = records[min(max(options.Offset, 0), len(records)):]
	return records[:min(max(options.Limit, 0), len(records))], nil
}

func (s *Service) attachmentVolume(projectID, attachmentID string) (domain.Volume, bool) {
	volume, ok := s.volumes[s.attachmentVolumes[attachmentID]]
	_, attached := volume.FindAttachment(attachmentID)
	return volume, ok && volume.ProjectID == projectID && attached
}

func reservationRefusal(volume domain.Volume, serverID string) error {
	if strings.Contains(string(volume.State), "error") {
		return AttachmentErrorStateError{Operation: "created", VolumeID: volume.ID, State: volume.State}
	}
	if !reservable(volume, serverID) {
		return AttachmentReserveError{VolumeID: volume.ID, State: volume.State, Multiattach: volume.Multiattach}
	}
	return nil
}

// reservedState is the volume status after a reservation. A volume that is
// reserved again for the same server keeps its status.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2446-L2470
func reservedState(volume domain.Volume) domain.State {
	if volume.State == domain.StateInUse && !volume.Multiattach {
		return domain.StateInUse
	}
	return domain.StateReserved
}

func reservable(volume domain.Volume, serverID string) bool {
	switch volume.State {
	case domain.StateAvailable, domain.StateDownloading:
		return true
	case domain.StateInUse, domain.StateReserved:
		if volume.Multiattach && volume.State == domain.StateInUse {
			return true
		}
		return serverID != "" && slices.ContainsFunc(volume.Attachments, func(a domain.Attachment) bool {
			return a.ServerID == serverID
		})
	}
	return false
}

func connectedToServer(attachment domain.Attachment) bool {
	return attachment.Compute() && attachment.Status != domain.AttachStatusReserved && !attachment.Unconnected
}

// AttachedHost is the connector host Cinder keeps on an attachment. Nova sends
// its compute host when it connects a volume to a server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L707-L709
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L1976-L1985
func AttachedHost(attachment domain.Attachment) string {
	if attachment.HostName == "" && !attachment.Stored() && connectedToServer(attachment) {
		return novaComputeHost
	}
	return attachment.HostName
}

func (s *Service) takeOverRecord(volume domain.Volume, attachment domain.Attachment) domain.Attachment {
	record := s.attachmentRecord(volume, attachment)
	if record.Compute() {
		record.GuestDevice = cmp.Or(record.GuestDevice, record.Device)
	}
	record.AttachedAt = attachment.AttachedAt
	record.Rewritten, record.Unconnected = true, false
	return record
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2560-L2580
func duplicateConnectors(volume domain.Volume) bool {
	return len(volume.Attachments) > 1 && slices.ContainsFunc(volume.Attachments, func(a domain.Attachment) bool {
		return len(a.ConnectionInfo) > 0 || !a.Stored() && connectedToServer(a)
	})
}

func (s *Service) multiattachVolume(volume domain.Volume) bool {
	return volume.Multiattach || s.multiattachType(volume.TypeID)
}

type DuplicateConnectorsError struct {
	VolumeID string
}

func (e DuplicateConnectorsError) Error() string {
	return "duplicate connectors detected on volume " + e.VolumeID
}

func reservedAttachMode(volume domain.Volume) string {
	if volume.AdminMetadata[ReadOnlyAdminMetadataKey] != "" {
		return AttachModeReadOnly
	}
	return AttachModeUnset
}

func (s *Service) connectAttachment(
	volume domain.Volume, attachment domain.Attachment, connector AttachmentConnector, mode string, now time.Time,
) (domain.Attachment, error) {
	attachment.Status = domain.AttachStatusAttaching
	attachment.HostName = optional(connector.Host)
	attachment.Device = optional(connector.MountPoint)
	attachment.Mode = mode
	attachment.AttachedAt = now
	attachment.UpdatedAt = now
	info, err := s.fakeConnectionInfo(volume, attachment.ID, connector.EnforceMultipath)
	attachment.ConnectionInfo = info
	return attachment, err
}

func (s *Service) fakeConnectionInfo(
	volume domain.Volume, attachmentID string, enforceMultipath any,
) (map[string]any, error) {
	qosSpecs, err := s.connectionQoSSpecs(volume)
	accessMode := volume.AdminMetadata[AttachedModeAdminMetadataKey]
	if accessMode == "" {
		accessMode = AttachModeReadWrite
		if volume.AdminMetadata[ReadOnlyAdminMetadataKey] == "True" {
			accessMode = AttachModeReadOnly
		}
	}
	return map[string]any{
		"driver_volume_type": FakeDriverVolumeType,
		"volume_id":          volume.ID,
		"qos_specs":          qosSpecs,
		"access_mode":        accessMode,
		"encrypted":          volume.EncryptionKeyID != "",
		"cacheable":          s.cacheableVolume(volume),
		"attachment_id":      attachmentID,
		"enforce_multipath":  enforceMultipath,
	}, err
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1917-L1927
func (s *Service) cacheableVolume(volume domain.Volume) bool {
	volumeType, _ := s.findVolumeType(EffectiveVolumeTypeID(volume.TypeID))
	spec := volumeType.ExtraSpecs["cacheable"]
	return spec.Valid && spec.Value == "<is> True"
}

func (s *Service) attachmentRecord(volume domain.Volume, record domain.Attachment) domain.Attachment {
	if record.Stored() {
		return record
	}
	record.CreatedAt = record.AttachedAt
	if record.Legacy {
		return record
	}
	if record.Status == domain.AttachStatusReserved || record.Unconnected {
		record.Mode = reservedAttachMode(volume)
		record.ConnectionInfo = map[string]any{}
		record.AttachedAt = time.Time{}
		return record
	}
	record.HostName = AttachedHost(record)
	record.Mode = AttachModeReadWrite
	if reservedAttachMode(volume) == AttachModeReadOnly {
		record.Mode = AttachModeReadOnly
	}
	record.ConnectionInfo, _ = s.fakeConnectionInfo(volume, record.ID, false)
	return record
}

func cinderSortOrder(keys, dirs []string) ([]string, []string, error) {
	for _, dir := range dirs {
		if dir != "asc" && dir != "desc" {
			return nil, nil, ErrInvalidSortDirection
		}
	}
	defaultDir := "asc"
	if len(dirs) > 0 {
		defaultDir = dirs[0]
	}
	keys, dirs = slices.Clone(keys), slices.Clone(dirs)
	for len(dirs) < len(keys) {
		dirs = append(dirs, defaultDir)
	}
	for _, key := range defaultSortKeys {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
			dirs = append(dirs, defaultDir)
		}
	}
	return keys, dirs, nil
}

func attachmentMatches(record domain.Attachment, filters map[string]string) bool {
	for key, value := range filters {
		column, like := strings.CutSuffix(key, "~")
		text, null := attachmentColumnText(record, column)
		if null || like && !strings.Contains(text, value) || !like && text != value {
			return false
		}
	}
	return true
}

func compareAttachmentColumn(a, b domain.Attachment, key string) int {
	if slices.Contains(attachmentTimeColumns, key) {
		return attachmentColumnTime(a, key).Compare(attachmentColumnTime(b, key))
	}
	left, _ := attachmentColumnText(a, key)
	right, _ := attachmentColumnText(b, key)
	return strings.Compare(left, right)
}

func attachmentColumnTime(record domain.Attachment, key string) time.Time {
	switch key {
	case "created_at":
		return record.CreatedAt
	case "updated_at":
		if record.Stored() {
			return record.UpdatedAt
		}
		// Nova saves the connection and completes the attachment after creating it.
		if record.Compute() {
			return record.AttachedAt
		}
	case "attach_time":
		return record.AttachedAt
	}
	return time.Time{}
}

func attachmentColumnText(record domain.Attachment, key string) (string, bool) {
	switch key {
	case "id":
		return record.ID, false
	case "volume_id":
		return record.VolumeID, false
	case "attach_status":
		return string(record.Status), false
	case "deleted":
		return "0", false
	case "instance_uuid":
		return record.ServerID, record.ServerID == ""
	case "attached_host":
		return record.HostName, record.HostName == ""
	case "mountpoint":
		return record.Device, record.Device == ""
	case "attach_mode":
		return record.Mode, record.Mode == ""
	case "connection_info":
		if record.ConnectionInfo == nil {
			return "", true
		}
		data, _ := json.Marshal(record.ConnectionInfo)
		return string(data), false
	}
	return "", true
}

func optional(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

var qosPerGBOptions = []string{
	"read_iops_sec", "read_bytes_sec", "write_iops_sec", "write_bytes_sec", "total_iops_sec", "total_bytes_sec",
}

func (s *Service) connectionQoSSpecs(volume domain.Volume) (any, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, _ := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(volume.TypeID))
	index := s.qosSpecsIndexLocked(volumeType.QoSSpecsID)
	if volumeType.QoSSpecsID == "" || index < 0 {
		return nil, nil
	}
	qos := s.qosSpecs[index]
	if qos.Consumer != domain.QoSConsumerFrontEnd && qos.Consumer != domain.QoSConsumerBoth {
		return nil, nil
	}
	specs := map[string]any{}
	for key, value := range qos.Specs {
		if value.Valid {
			specs[key] = value.Value
		} else {
			specs[key] = nil
		}
	}
	size := big.NewInt(int64(volume.Size))
	for _, option := range qosPerGBOptions {
		if _, present := specs[option+"_per_gb"]; !present {
			continue
		}
		minimum, err := qosInteger(specs, option+"_per_gb_min", big.NewInt(0))
		if err != nil {
			return nil, err
		}
		perGB, err := qosInteger(specs, option+"_per_gb", nil)
		if err != nil {
			return nil, err
		}
		value := new(big.Int).Mul(perGB, size)
		if value.Cmp(minimum) < 0 {
			value = minimum
		}
		limit, err := qosInteger(specs, option+"_max", value)
		if err != nil {
			return nil, err
		}
		if limit.Cmp(value) < 0 {
			value = limit
		}
		delete(specs, option+"_per_gb_min")
		delete(specs, option+"_max")
		delete(specs, option+"_per_gb")
		specs[option] = qosNumber(value)
	}
	return specs, nil
}

func qosInteger(specs map[string]any, key string, fallback *big.Int) (*big.Int, error) {
	raw, present := specs[key]
	if !present {
		return fallback, nil
	}
	text, isText := raw.(string)
	if !isText {
		return nil, ErrConnectionOptions
	}
	value, ok := integers.ParseASCII(text)
	if !ok {
		return nil, ErrConnectionOptions
	}
	return value, nil
}

func qosNumber(value *big.Int) any {
	if value.IsInt64() {
		return int(value.Int64())
	}
	return value
}

func (s *Service) hasAttachedStatus(volume domain.Volume) bool {
	return slices.ContainsFunc(volume.Attachments, func(attachment domain.Attachment) bool {
		return s.attachmentRecord(volume, attachment).Status == domain.AttachStatusAttached
	})
}
