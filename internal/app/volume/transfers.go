package volume

import (
	"cmp"
	"crypto/subtle"
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrTransferNotFound      = errors.New("transfer not found")
	ErrTransferVolumeState   = errors.New("status must be available")
	ErrTransferAuthKey       = errors.New("invalid auth key")
	ErrTransferKeyGeneration = errors.New("transfer auth key generation failed")
)

type TransferSnapshotStateError struct {
	SnapshotID string
}

func (e TransferSnapshotStateError) Error() string {
	return "snapshot: " + e.SnapshotID + " status must be available"
}

type TransferAcceptSnapshotStateError struct {
	TransferID string
	SnapshotID string
}

func (e TransferAcceptSnapshotStateError) Error() string {
	return "Transfer " + e.TransferID + ": Snapshot " + e.SnapshotID + " is not in the expected available state."
}

// TransferAcceptVolumeStateError reports a volume that left awaiting-transfer
// while its transfer was pending.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L936-L954
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L7002-L7019
type TransferAcceptVolumeStateError struct {
	TransferID string
	VolumeID   string
	State      domain.State
}

func (e TransferAcceptVolumeStateError) Error() string {
	if e.State == domain.StateMaintenance {
		return "The volume cannot accept transfer in maintenance mode."
	}
	return "Transfer " + e.TransferID + ": Volume id " + e.VolumeID + " expected in awaiting-transfer state."
}

func (TransferAcceptVolumeStateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

type CreatedTransfer struct {
	Transfer domain.Transfer
	AuthKey  string
}

func (s *Service) WithTransferKeys(newAuthKey func() string) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newAuthKey = newAuthKey
	return s
}

func (s *Service) CreateTransfer(
	projectID, volumeID string, name *string, noSnapshots, allowEncrypted bool,
) (CreatedTransfer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return CreatedTransfer{}, ErrVolumeNotFound
	}
	if volume.State != domain.StateAvailable {
		return CreatedTransfer{}, ErrTransferVolumeState
	}
	switch encrypted := volume.EncryptionKeyID != ""; {
	case encrypted && !allowEncrypted:
		return CreatedTransfer{}, ErrTransferEncrypted
	case encrypted && noSnapshots:
		return CreatedTransfer{}, ErrTransferEncryptedSnapshots
	}
	if snapshotID := s.unavailableSnapshot(volumeID); snapshotID != "" && !noSnapshots {
		return CreatedTransfer{}, TransferSnapshotStateError{SnapshotID: snapshotID}
	}
	var authKey string
	if s.newAuthKey != nil {
		authKey = s.newAuthKey()
	}
	if authKey == "" {
		return CreatedTransfer{}, ErrTransferKeyGeneration
	}
	id, err := s.allocateID()
	if err != nil {
		return CreatedTransfer{}, err
	}
	transfer := domain.Transfer{
		ID:        id,
		ProjectID: projectID,
		VolumeID:  volumeID,
		Name:      optionalText(name),
		AuthKey:   authKey,
		CreatedAt: s.now().UTC(),

		NoSnapshots: noSnapshots,
	}
	s.transfers[id] = transfer
	s.updateState(volume, domain.StateAwaitingTransfer)
	return CreatedTransfer{Transfer: withoutAuthKey(transfer), AuthKey: authKey}, nil
}

func (s *Service) unavailableSnapshot(volumeID string) string {
	var pending []string
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volumeID && snapshot.State != domain.StateAvailable {
			pending = append(pending, snapshot.ID)
		}
	}
	if len(pending) == 0 {
		return ""
	}
	return slices.Min(pending)
}

func (s *Service) GetTransfer(projectID, transferID string) (domain.Transfer, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	transfer, ok := s.transfers[transferID]
	if !ok || projectID != "" && transfer.ProjectID != projectID {
		return domain.Transfer{}, ErrTransferNotFound
	}
	return withoutAuthKey(transfer), nil
}

func (s *Service) ListTransfers(projectID string) []domain.Transfer {
	return s.listTransfers(projectID, false)
}

func (s *Service) listTransfers(projectID string, allProjects bool) []domain.Transfer {
	s.mu.RLock()
	defer s.mu.RUnlock()

	transfers := []domain.Transfer{}
	for _, transfer := range s.transfers {
		if allProjects || transfer.ProjectID == projectID {
			transfers = append(transfers, withoutAuthKey(transfer))
		}
	}
	slices.SortFunc(transfers, func(a, b domain.Transfer) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return transfers
}

func (s *Service) DeleteTransfer(projectID, transferID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	transfer, ok := s.transfers[transferID]
	if !ok || projectID != "" && transfer.ProjectID != projectID {
		return ErrTransferNotFound
	}
	delete(s.transfers, transferID)
	if volume, found := s.volumes[transfer.VolumeID]; found && volume.State == domain.StateAwaitingTransfer {
		s.updateState(volume, domain.StateAvailable)
	}
	return nil
}

func (s *Service) AcceptTransfer(
	projectID, userID, transferID, authKey string, admin bool,
) (domain.Transfer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	transfer, ok := s.transfers[transferID]
	if !ok {
		return domain.Transfer{}, ErrTransferNotFound
	}
	if subtle.ConstantTimeCompare([]byte(authKey), []byte(transfer.AuthKey)) != 1 {
		return domain.Transfer{}, ErrTransferAuthKey
	}
	volume, found := s.volumes[transfer.VolumeID]
	if found {
		if err := s.checkTransferQuotaLocked(TypeViewer{ProjectID: projectID, Admin: admin}, volume, transfer.NoSnapshots); err != nil {
			return domain.Transfer{}, err
		}
	}
	if !found || volume.State != domain.StateAwaitingTransfer {
		return domain.Transfer{}, TransferAcceptVolumeStateError{
			TransferID: transferID, VolumeID: transfer.VolumeID, State: volume.State,
		}
	}
	if snapshotID := s.unavailableSnapshot(volume.ID); snapshotID != "" && !transfer.NoSnapshots {
		s.updateState(volume, domain.StateAwaitingTransfer)
		return domain.Transfer{}, TransferAcceptSnapshotStateError{TransferID: transferID, SnapshotID: snapshotID}
	}
	now := s.now().UTC()
	for id, snapshot := range s.snapshots {
		if snapshot.VolumeID == volume.ID && !transfer.NoSnapshots {
			snapshot.ProjectID = projectID
			snapshot.UserID = userID
			snapshot.UpdatedAt = now
			s.snapshots[id] = snapshot
		}
	}
	volume.ProjectID = projectID
	volume.UserID = userID
	s.updateState(volume, domain.StateAvailable)
	delete(s.staleDetails, volume.ID)
	delete(s.transfers, transferID)
	return withoutAuthKey(transfer), nil
}

func withoutAuthKey(transfer domain.Transfer) domain.Transfer {
	transfer.AuthKey = ""
	return transfer
}
