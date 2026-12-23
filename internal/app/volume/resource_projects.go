package volume

func (s *Service) VolumeProject(volumeID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.volumes[volumeID]
	return volume.ProjectID, ok
}

func (s *Service) SnapshotProject(snapshotID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snapshot, ok := s.snapshots[snapshotID]
	return snapshot.ProjectID, ok
}

func (s *Service) TransferProject(transferID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	transfer, ok := s.transfers[transferID]
	return transfer.ProjectID, ok
}

func (s *Service) AttachmentProject(attachmentID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.volumes[s.attachmentVolumes[attachmentID]]
	return volume.ProjectID, ok
}

func (s *Service) BackupProject(backupID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	backup, ok := s.backups[backupID]
	return backup.ProjectID, ok
}

func (s *Service) AttachmentOwner(projectID, attachmentID string) string {
	if owner, found := s.AttachmentProject(attachmentID); found {
		return owner
	}
	return projectID
}
