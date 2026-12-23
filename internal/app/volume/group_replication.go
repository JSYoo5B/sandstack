package volume

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const replicationStatusDisabled = "disabled"

var groupReplicationSpecs = []string{"group_replication_enabled", "consistent_group_replication_enabled"}

// CheckGroupReplication returns why a replication action on a group is refused.
// Replication itself is not served, so every group is refused.
func (s *Service) CheckGroupReplication(id, action string) error {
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
	if err := s.checkReplicationStateLocked(group, action); err != nil {
		return err
	}
	return GroupRefusalError{Message: "SandStack does not support replication groups."}
}

// checkReplicationStateLocked applies Cinder's status checks. No group or
// volume is ever replicating: groups stay disabled and volumes have no status.
func (s *Service) checkReplicationStateLocked(group domain.Group, action string) error {
	verb, _, _ := strings.Cut(action, "_")
	refuse := func(prefix, subject, valid, current string) error {
		return GroupRefusalError{Message: prefix + subject + " must be " + valid + ", but current status is: " +
			current + ". Cannot " + verb + " replication."}
	}
	states, valid := []domain.State{domain.StateAvailable}, "['available']"
	switch action {
	case "enable_replication", "failover_replication":
	case "disable_replication":
		states, valid = append(states, domain.StateError), "['available', 'error']"
	default:
		return nil
	}
	if !slices.Contains(states, group.State) {
		return refuse("Invalid Group: Group ", group.ID+" status", valid, string(group.State))
	}
	switch action {
	case "disable_replication":
		return refuse("Invalid Group: Group ", group.ID+" replication status", "['enabled', 'error']",
			replicationStatusDisabled)
	case "failover_replication":
		return refuse("Invalid Group: Group ", group.ID+" replication status", "['enabled', 'failed-over']",
			replicationStatusDisabled)
	}
	for _, volume := range s.groupVolumesLocked(group.ID) {
		subject := volume.ID + " status"
		if volume.State != domain.StateAvailable && volume.State != domain.StateInUse {
			return refuse("Invalid volume: Volume ", subject, "['available', 'in-use']", string(volume.State))
		}
		return refuse("Invalid volume: Volume ", volume.ID+" replication status", "['disabled', 'enabled']", "None")
	}
	return nil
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
