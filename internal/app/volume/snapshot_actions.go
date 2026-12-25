package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var snapshotStatusTransitions = map[domain.State][]domain.State{
	domain.StateCreating: {domain.StateCreating, domain.StateAvailable, domain.StateError},
	stateDeleting:        {stateDeleting, "error_deleting"},
}

type SnapshotStatusError struct {
	Current  domain.State
	Provided string
}

func (e SnapshotStatusError) Error() string {
	if _, ok := snapshotStatusTransitions[e.Current]; !ok {
		return "Snapshot status " + string(e.Current) + " not allowed for update_snapshot_status"
	}
	return "Provided snapshot status " + e.Provided + " not allowed for snapshot with status " +
		string(e.Current) + "."
}

// UpdateSnapshotStatus applies a status reported for a creating or deleting
// snapshot. An empty progress keeps the stored one.
func (s *Service) UpdateSnapshotStatus(projectID, snapshotID, status, progress string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return ErrSnapshotNotFound
	}
	if !slices.Contains(snapshotStatusTransitions[snapshot.State], domain.State(status)) {
		return SnapshotStatusError{Current: snapshot.State, Provided: status}
	}
	switch {
	case progress != "":
		snapshot.Progress = progress
	case snapshot.Progress == "" && domain.State(status) == domain.StateAvailable:
		snapshot.Progress = "0%"
	}
	snapshot.State = domain.State(status)
	if snapshot.State != domain.StateCreating {
		delete(s.creations, snapshotID)
	}
	snapshot.UpdatedAt = s.now().UTC()
	s.snapshots[snapshotID] = snapshot
	return nil
}
