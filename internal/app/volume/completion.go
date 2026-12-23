package volume

import domain "github.com/JSYoo5B/sandstack/internal/domain/volume"

func (s *Service) WithCompletedOperations() *Service {
	s.completesOperations = true
	return s
}

func (s *Service) acceptCreationLocked(accepted domain.Volume, err error) (domain.Volume, error) {
	if err != nil || !s.completesOperations || s.volumes[accepted.ID].State != domain.StateCreating {
		return accepted, err
	}
	return accepted, s.completeCreationLocked(accepted.ID)
}
