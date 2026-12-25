package volume

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
)

const (
	// BackupDriverName names the backup driver recorded in exported backups.
	BackupDriverName = "cinder.backup.drivers.sandstack.SandStackBackupDriver"

	importedVolumeID = "00000000-0000-0000-0000-000000000000"
	recordTimeLayout = "2006-01-02T15:04:05Z"
)

var (
	ErrBackupRecordExists = errors.New("Backup already exists in database.")
	ErrNoBackupService    = errors.New("no backup service is available")
)

// BackupRecordStateError reports a backup whose status cannot be exported.
type BackupRecordStateError struct {
	State domain.State
}

func (e BackupRecordStateError) Error() string {
	return "Backup status must be available and not " + string(e.State) + "."
}

// ForeignBackupError reports a backup made by another backup driver.
type ForeignBackupError struct {
	Service string
}

func (e ForeignBackupError) Error() string {
	return "Export record aborted, the backup service currently configured [" + BackupDriverName +
		"] is not the backup service that was used to create this backup [" + e.Service + "]."
}

type backupSourceRecord struct {
	Name            *string           `json:"name"`
	Description     *string           `json:"description"`
	Metadata        map[string]string `json:"metadata"`
	ImageMetadata   map[string]string `json:"image_metadata"`
	VolumeTypeID    string            `json:"volume_type_id"`
	EncryptionKeyID string            `json:"encryption_key_id"`
}

type backupRecord struct {
	DriverInfo          map[string]any    `json:"driver_info"`
	ID                  string            `json:"id"`
	UserID              string            `json:"user_id"`
	ProjectID           string            `json:"project_id"`
	VolumeID            string            `json:"volume_id"`
	Host                string            `json:"host"`
	AvailabilityZone    *string           `json:"availability_zone"`
	Container           *string           `json:"container"`
	ParentID            *string           `json:"parent_id"`
	Status              string            `json:"status"`
	FailReason          *string           `json:"fail_reason"`
	Size                int               `json:"size"`
	DisplayName         *string           `json:"display_name"`
	DisplayDescription  *string           `json:"display_description"`
	ServiceMetadata     *string           `json:"service_metadata"`
	Service             string            `json:"service"`
	ObjectCount         int               `json:"object_count"`
	TempVolumeID        *string           `json:"temp_volume_id"`
	TempSnapshotID      *string           `json:"temp_snapshot_id"`
	NumDependentBackups int               `json:"num_dependent_backups"`
	SnapshotID          *string           `json:"snapshot_id"`
	DataTimestamp       *string           `json:"data_timestamp"`
	RestoreVolumeID     *string           `json:"restore_volume_id"`
	Metadata            map[string]string `json:"metadata"`
	EncryptionKeyID     *string           `json:"encryption_key_id"`
	CreatedAt           *string           `json:"created_at"`
	UpdatedAt           *string           `json:"updated_at"`
	DeletedAt           *string           `json:"deleted_at"`
	Deleted             bool              `json:"deleted"`
}

func (s *Service) backupServiceEnabled(zone string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.backupServiceEnabledLocked(zone)
}

func (s *Service) backupServiceEnabledLocked(zone string) bool {
	return (zone == "" || zone == StandardAvailabilityZone) && !s.serviceStates[backupBinary].disabled
}

// ExportBackupRecord returns the backup driver name and the encoded record.
func (s *Service) ExportBackupRecord(projectID, backupID string) (string, string, error) {
	backup, err := s.GetBackup(projectID, backupID)
	switch {
	case err != nil:
		return "", "", err
	case backup.State != domain.StateAvailable:
		return "", "", BackupRecordStateError{State: backup.State}
	case !s.backupServiceEnabled(backup.AvailabilityZone):
		return "", "", ErrNoBackupService
	case !strings.HasPrefix(BackupDriverName, backup.Service):
		return "", "", ForeignBackupError{Service: backup.Service}
	}

	source, err := json.Marshal(backupSourceRecord{
		Name:            nullableString(backup.Source.Name),
		Description:     nullableString(backup.Source.Description),
		Metadata:        backup.Source.Metadata,
		ImageMetadata:   backup.Source.ImageMetadata,
		VolumeTypeID:    backup.Source.TypeID,
		EncryptionKeyID: backup.Source.EncryptionKeyID,
	})
	if err != nil {
		return "", "", err
	}
	serviceMetadata := string(source)
	zone := backup.AvailabilityZone
	if zone == "" {
		zone = StandardAvailabilityZone
	}
	encoded, err := json.Marshal(backupRecord{
		DriverInfo:          map[string]any{},
		ID:                  backup.ID,
		UserID:              backup.UserID,
		ProjectID:           backup.ProjectID,
		VolumeID:            backup.VolumeID,
		Host:                VolumeNodeHost,
		AvailabilityZone:    &zone,
		Container:           nullableString(backup.Container),
		ParentID:            emptyAsNil(backup.ParentID),
		Status:              string(backup.State),
		FailReason:          emptyAsNil(backup.FailReason),
		Size:                backup.Size,
		DisplayName:         nullableString(backup.Name),
		DisplayDescription:  nullableString(backup.Description),
		ServiceMetadata:     &serviceMetadata,
		Service:             BackupDriverName,
		NumDependentBackups: backup.DependentBackups,
		SnapshotID:          emptyAsNil(backup.SnapshotID),
		DataTimestamp:       recordTime(backup.DataTimestamp),
		RestoreVolumeID:     emptyAsNil(backup.RestoreVolumeID),
		Metadata:            backup.Metadata,
		EncryptionKeyID:     emptyAsNil(backup.Source.EncryptionKeyID),
		CreatedAt:           recordTime(backup.CreatedAt),
		UpdatedAt:           recordTime(backup.UpdatedAt),
	})
	if err != nil {
		return "", "", err
	}
	return BackupDriverName, base64.StdEncoding.EncodeToString(encoded), nil
}

// BackupImport is a decoded record ready to be imported.
type BackupImport struct {
	ID      string
	Size    int
	Service string
	Fields  map[string]json.RawMessage
}

// ImportBackupRecord reserves the backup under the record's ID and applies
// the record as the backup service does. The returned backup is the one
// reserved, before the service fills it in.
func (s *Service) ImportBackupRecord(projectID, userID string, request BackupImport) (domain.Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.backups[request.ID]; exists {
		return domain.Backup{}, ErrBackupRecordExists
	}
	if err := s.checkBackupQuotaLocked(projectID, request.Size); err != nil {
		return domain.Backup{}, err
	}
	now := s.now().UTC()
	reserved := domain.Backup{
		ID:        request.ID,
		ProjectID: projectID,
		UserID:    userID,
		VolumeID:  importedVolumeID,
		Metadata:  map[string]string{},
		Size:      request.Size,
		State:     domain.StateCreating,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.backups[request.ID] = completeImport(reserved, request)
	return cloneBackup(reserved), nil
}

var requiredRecordFields = []string{
	"container", "display_description", "display_name", "id", "object_count", "service_metadata", "size",
}

func failImport(backup domain.Backup, reason string) domain.Backup {
	backup.State = domain.StateError
	backup.FailReason = reason
	return backup
}

func completeImport(backup domain.Backup, request BackupImport) domain.Backup {
	if !strings.HasPrefix(BackupDriverName, request.Service) {
		backup.Service = request.Service
		return failImport(backup, "Import record failed, cannot find backup service to perform the import. "+
			"Request service "+request.Service+".")
	}
	missing := slices.DeleteFunc(slices.Clone(requiredRecordFields), func(name string) bool {
		_, present := request.Fields[name]
		return present
	})
	if len(missing) > 0 {
		return failImport(backup, "Driver successfully decoded imported backup data, but there are missing fields ("+
			strings.Join(missing, ", ")+").")
	}
	encoded, err := json.Marshal(request.Fields)
	if err != nil {
		return backup
	}
	var record backupRecord
	if err := json.Unmarshal(encoded, &record); err != nil {
		return backup
	}

	dataTimestamp, err := parseRecordTime(record.DataTimestamp, backup.DataTimestamp)
	if err != nil {
		return backup
	}
	createdAt, err := parseRecordTime(record.CreatedAt, backup.CreatedAt)
	if err != nil {
		return backup
	}
	// The final status change replaces this time, but it must be readable.
	if _, err := parseRecordTime(record.UpdatedAt, backup.UpdatedAt); err != nil {
		return backup
	}

	imported := backup
	if record.VolumeID != "" {
		imported.VolumeID = record.VolumeID
	}
	imported.SnapshotID = stringValue(record.SnapshotID)
	imported.ParentID = stringValue(record.ParentID)
	imported.Name = optionalText(record.DisplayName)
	imported.Description = optionalText(record.DisplayDescription)
	imported.Container = optionalText(record.Container)
	imported.Metadata = maps.Clone(record.Metadata)
	imported.DependentBackups = record.NumDependentBackups
	imported.DataTimestamp = dataTimestamp
	imported.CreatedAt = createdAt
	imported.RestoreVolumeID = stringValue(record.RestoreVolumeID)
	imported.AvailabilityZone = StandardAvailabilityZone
	imported.Source = importedSource(record.ServiceMetadata)
	imported.State = domain.StateAvailable
	return imported
}

func importedSource(serviceMetadata *string) domain.BackupSource {
	var source backupSourceRecord
	if serviceMetadata == nil || json.Unmarshal([]byte(*serviceMetadata), &source) != nil {
		return domain.BackupSource{}
	}
	return domain.BackupSource{
		Name:            optionalText(source.Name),
		Description:     optionalText(source.Description),
		Metadata:        source.Metadata,
		ImageMetadata:   source.ImageMetadata,
		TypeID:          source.VolumeTypeID,
		EncryptionKeyID: source.EncryptionKeyID,
	}
}

// RequireBackupService reports whether any backup service can import a record.
func (s *Service) RequireBackupService() error {
	if !s.backupServiceEnabled("") {
		return ErrNoBackupService
	}
	return nil
}

func nullableString(text domain.NullableText) *string {
	if !text.Valid {
		return nil
	}
	return &text.Value
}

func emptyAsNil(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func recordTime(value time.Time) *string {
	if value.IsZero() {
		return nil
	}
	text := value.UTC().Format(recordTimeLayout)
	return &text
}

// parseRecordTime reads a time as the backup object's DateTime field does.
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/fields.py#L573-L579
func parseRecordTime(value *string, fallback time.Time) (time.Time, error) {
	if value == nil {
		return fallback, nil
	}
	return isotime.Parse(*value)
}
