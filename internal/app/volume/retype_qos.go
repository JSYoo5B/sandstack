package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// retypeQoSAllowsLocked reports whether an attached volume may move between
// the types: both use the same QoS specs, or neither has front-end ones.
func (s *Service) retypeQoSAllowsLocked(typeID, targetID string) bool {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	current, _ := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(typeID))
	target, _ := s.volumeTypeByIDLocked(targetID)
	if current.QoSSpecsID != "" && current.QoSSpecsID == target.QoSSpecsID {
		return true
	}
	frontEnd := func(id string) bool {
		return slices.ContainsFunc(s.qosSpecs, func(specs domain.QoSSpecs) bool {
			return specs.ID == id && specs.Consumer != domain.QoSConsumerBackEnd
		})
	}
	return !frontEnd(current.QoSSpecsID) && !frontEnd(target.QoSSpecsID)
}
