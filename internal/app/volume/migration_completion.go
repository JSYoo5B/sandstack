package volume

const (
	errSourceNotMigrating      = stateError("Source volume not mid-migration.")
	errDestinationNotMigrating = stateError("Destination volume not mid-migration.")
	errAttachInMaintenance     = stateError("The volume cannot be attached in maintenance mode.")
)

// CompleteMigration moves the source attachment to the destination of a volume
// swap and returns the ID of the volume to keep. No migration here creates a
// destination volume, so a volume with a migration status is refused.
func (s *Service) CompleteMigration(
	projectID, volumeID, newProjectID, newVolumeID string, failed bool,
) (string, error) {
	source, err := s.Lookup(projectID, volumeID)
	if err != nil {
		return "", err
	}
	destination, err := s.Lookup(newProjectID, newVolumeID)
	if err != nil {
		return "", err
	}
	switch {
	case source.MigrationStatus == "" && destination.MigrationStatus == "":
	case source.MigrationStatus == "":
		return "", errSourceNotMigrating
	case destination.MigrationStatus == "":
		return "", errDestinationNotMigrating
	default:
		return "", stateError("Destination has migration_status " + destination.MigrationStatus +
			", expected target:" + source.ID + ".")
	}
	attachment := source.Attachment
	if failed || attachment.ID == "" {
		return destination.ID, nil
	}
	if !attachment.Legacy && !attachment.Managed {
		return "", ComputeAttachmentError{ServerID: attachment.ServerID}
	}
	if source.State == stateMaintenance {
		return "", ErrDetachInMaintenance
	}
	if err := s.LegacyDetach(projectID, volumeID, attachment.ID); err != nil {
		return "", err
	}
	if destination.State == stateMaintenance {
		return "", errAttachInMaintenance
	}
	_, err = s.LegacyAttach(newProjectID, newVolumeID, AttachRequest{
		InstanceUUID: attachment.ServerID,
		HostName:     attachment.HostName,
		MountPoint:   attachment.Device,
		Mode:         AttachModeReadWrite,
	})
	if err != nil {
		return "", err
	}
	return destination.ID, nil
}
