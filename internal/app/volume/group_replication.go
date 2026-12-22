package volume

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var groupReplicationSpecs = []string{"group_replication_enabled", "consistent_group_replication_enabled"}

// CheckGroupReplication returns why a replication action on a group is refused.
// Replication itself is not served, so every group is refused.
func (s *Service) CheckGroupReplication(id string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	group := s.groups[index]
	if !s.replicatedGroupTypeLocked(group.GroupTypeID) {
		return GroupRefusalError{Message: "Invalid group type: Group " + id + " is not a replication group type."}
	}
	for _, typeID := range group.VolumeTypeIDs {
		volumeType, _ := s.findVolumeType(typeID)
		if !isEnabledSpec(volumeType.ExtraSpecs["replication_enabled"]) {
			return GroupRefusalError{Message: "Invalid volume type: Volume type " + typeID +
				" does not have 'replication_enabled' spec key set to '<is> True'."}
		}
	}
	return GroupRefusalError{Message: "SandStack does not support replication groups."}
}

func (s *Service) replicatedGroupTypeLocked(typeID string) bool {
	index := s.groupTypeIndexLocked(typeID)
	return index >= 0 && slices.ContainsFunc(groupReplicationSpecs, func(key string) bool {
		return s.groupTypes[index].Specs[key] == domain.NullableText{Value: "<is> True", Valid: true}
	})
}

// isEnabledSpec follows Cinder's reading of a "<is> True" extra spec.
func isEnabledSpec(spec domain.NullableText) bool {
	fields := strings.Fields(spec.Value)
	return len(fields) == 2 && fields[0] == "<is>" &&
		slices.Contains([]string{"1", "t", "true", "on", "y", "yes"}, strings.ToLower(fields[1]))
}
